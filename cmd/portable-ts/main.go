package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/pkg/sftp"
	"golang.org/x/net/proxy"
	_ "tailscale.com/feature/ssh"
	"tailscale.com/ipn"
	"tailscale.com/ssh/tailssh"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
)

var version = "dev"

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

type funnelSpec struct {
	port   string
	target *url.URL
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version", "--version", "-v":
		fmt.Printf("portable-ts %s\n", version)
	case "doctor":
		doctor()
	case "run", "up":
		run(os.Args[2:])
	case "help", "--help", "-h":
		usage()
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Printf(`Portable Tailscale Runtime %s

Usage:
  portable-ts run [flags]
  portable-ts doctor
  portable-ts version

Run flags:
  --hostname NAME          Tailnet device hostname
  --state-dir PATH         Persistent node state directory
  --auth-key KEY           Tailscale auth key (or TS_AUTHKEY env)
  --ephemeral              Register as an ephemeral node
  --ssh-addr ADDR          Enable identity-authenticated SSH listener (default :22; empty disables)
  --ssh-allow LOGIN        Allowed Tailscale login; repeatable, default follows Tailnet TCP ACL
  --funnel PORT=URL        Publish upstream on Funnel; repeat for 443, 8443, 10000
  --exit-node NODE_ID      Route this runtime's non-tailnet dials through an Exit Node
  --socks5                 Start built-in localhost SOCKS5 proxy (default true)
  --http-proxy ADDR        Start localhost HTTP forward proxy (example 127.0.0.1:8080)

Examples:
  portable-ts run --hostname portable-node --ssh-addr :22
  portable-ts run --funnel 443=http://127.0.0.1:3000 --funnel 8443=http://127.0.0.1:8080
`, version)
}

func doctor() {
	fmt.Printf("portable-ts %s\n", version)
	fmt.Printf("OS/Arch: %s/%s\n", runtimeGOOS(), runtimeGOARCH())
	fmt.Printf("UID: %s\n", currentUID())
	fmt.Printf("TUN required: no\nRoot required: no (for userspace node; local ports and shell permissions still apply)\n")
	for _, k := range []string{"TS_AUTHKEY", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"} {
		if os.Getenv(k) != "" {
			fmt.Printf("%s: configured\n", k)
		} else {
			fmt.Printf("%s: not set\n", k)
		}
	}
}

func runtimeGOOS() string   { return runtime.GOOS }
func runtimeGOARCH() string { return runtime.GOARCH }
func currentUID() string {
	u, err := user.Current()
	if err != nil {
		return "unknown"
	}
	return u.Username
}

func run(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	hostname := fs.String("hostname", "", "Tailnet hostname")
	stateDir := fs.String("state-dir", "", "Persistent state directory")
	authKey := fs.String("auth-key", os.Getenv("TS_AUTHKEY"), "Tailscale auth key")
	ephemeral := fs.Bool("ephemeral", false, "Register as ephemeral node")
	sshAddr := fs.String("ssh-addr", ":22", "Tailscale SSH listener address; empty disables")
	sshAllow := fs.String("ssh-allow", "", "Comma-separated allowed Tailscale login names")
	exitNode := fs.String("exit-node", "", "Exit Node stable ID")
	socks := fs.Bool("socks5", true, "Enable built-in SOCKS5 proxy")
	httpProxyAddr := fs.String("http-proxy", "", "HTTP forward proxy listen address")
	var funnels stringList
	fs.Var(&funnels, "funnel", "Funnel mapping PORT=URL; repeat for multiple ports")
	_ = fs.Parse(args)

	if *hostname == "" {
		h, _ := os.Hostname()
		*hostname = "portable-" + strings.ToLower(strings.ReplaceAll(h, " ", "-"))
	}
	if *stateDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			log.Fatal(err)
		}
		*stateDir = filepath.Join(base, "portable-tailscale", *hostname)
	}
	if err := os.MkdirAll(*stateDir, 0700); err != nil {
		log.Fatalf("create state directory: %v", err)
	}
	fSpecs, err := parseFunnels(funnels)
	if err != nil {
		log.Fatal(err)
	}
	allowed := make(map[string]bool)
	for _, v := range strings.Split(*sshAllow, ",") {
		if v = strings.TrimSpace(v); v != "" {
			allowed[strings.ToLower(v)] = true
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := &tsnet.Server{
		Dir: *stateDir, Hostname: *hostname, AuthKey: *authKey, Ephemeral: *ephemeral,
		SystemDial: systemDial,
		UserLogf:   log.Printf, Logf: log.Printf,
	}
	if *sshAddr != "" {
		srv.SSHAuthCallback = func(_ tailcfg.NodeView, profile tailcfg.UserProfile) bool {
			if len(allowed) == 0 {
				return true
			}
			return allowed[strings.ToLower(profile.LoginName)]
		}
	}
	defer srv.Close()

	log.Printf("starting embedded Tailscale node hostname=%s state=%s", *hostname, *stateDir)
	status, err := srv.Up(ctx)
	if err != nil {
		log.Fatalf("connect to tailnet: %v", err)
	}
	ip4, ip6 := srv.TailscaleIPs()
	log.Printf("connected: IPv4=%s IPv6=%s", ip4, ip6)
	if status != nil && status.Self != nil {
		log.Printf("tailnet node: %s", status.Self.DNSName)
	}
	for _, d := range srv.CertDomains() {
		log.Printf("TLS certificate domain: %s", d)
	}

	if *exitNode != "" {
		lc, err := srv.LocalClient()
		if err != nil {
			log.Fatalf("LocalAPI: %v", err)
		}
		_, err = lc.EditPrefs(ctx, &ipn.MaskedPrefs{Prefs: ipn.Prefs{ExitNodeID: tailcfg.StableNodeID(*exitNode)}, ExitNodeIDSet: true})
		if err != nil {
			log.Fatalf("select Exit Node %q: %v", *exitNode, err)
		}
		log.Printf("Exit Node selected for this runtime: %s", *exitNode)
	}

	if *sshAddr != "" {
		ln, err := srv.ListenSSH(*sshAddr)
		if err != nil {
			log.Fatalf("SSH listener: %v", err)
		}
		log.Printf("Tailscale-identity SSH listener active at %s", *sshAddr)
		if len(allowed) == 0 {
			log.Printf("WARNING: TSNet ListenSSH enforces Tailnet TCP ACL only; it does not apply the Tailnet SSHPolicy. Use --ssh-allow to add a login-name allowlist.")
		}
		go acceptSSH(ctx, ln)
	}

	for _, spec := range fSpecs {
		ln, err := srv.ListenFunnel("tcp", ":"+spec.port)
		if err != nil {
			log.Fatalf("Funnel port %s: %v", spec.port, err)
		}
		proxy := httputil.NewSingleHostReverseProxy(spec.target)
		proxy.ErrorLog = log.Default()
		go func(port string, l net.Listener, h http.Handler) {
			log.Printf("Funnel active: https://%s:%s -> %s", firstDomain(srv.CertDomains()), port, spec.target)
			if err := http.Serve(l, h); err != nil && !errors.Is(err, net.ErrClosed) {
				log.Printf("Funnel %s stopped: %v", port, err)
			}
		}(spec.port, ln, proxy)
	}

	if *socks {
		addr, proxyCred, _, err := srv.Loopback()
		if err != nil {
			log.Fatalf("start SOCKS5 proxy: %v", err)
		}
		log.Printf("SOCKS5 proxy: %s (username=tsnet password=%s)", addr, proxyCred)
	}
	if *httpProxyAddr != "" {
		if err := requireLoopback(*httpProxyAddr); err != nil {
			log.Fatalf("HTTP proxy: %v", err)
		}
		ln, err := net.Listen("tcp", *httpProxyAddr)
		if err != nil {
			log.Fatalf("HTTP proxy listen: %v", err)
		}
		go func() {
			log.Printf("HTTP proxy listening on %s", *httpProxyAddr)
			if err := http.Serve(ln, newHTTPProxy(srv)); err != nil && !errors.Is(err, net.ErrClosed) {
				log.Printf("HTTP proxy stopped: %v", err)
			}
		}()
	}

	log.Printf("runtime ready; press Ctrl-C to stop")
	<-ctx.Done()
	log.Printf("shutting down")
}

func parseFunnels(values []string) ([]funnelSpec, error) {
	var out []funnelSpec
	seen := map[string]bool{}
	for _, value := range values {
		p := strings.SplitN(value, "=", 2)
		if len(p) != 2 {
			return nil, fmt.Errorf("invalid --funnel %q; expected PORT=URL", value)
		}
		port := strings.TrimSpace(p[0])
		if port != "443" && port != "8443" && port != "10000" {
			return nil, fmt.Errorf("unsupported Funnel port %s (allowed: 443, 8443, 10000)", port)
		}
		if seen[port] {
			return nil, fmt.Errorf("duplicate Funnel port %s", port)
		}
		seen[port] = true
		u, err := url.Parse(p[1])
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("invalid Funnel upstream URL %q", p[1])
		}
		out = append(out, funnelSpec{port: port, target: u})
	}
	return out, nil
}

func firstDomain(ds []string) string {
	if len(ds) == 0 {
		return "<pending-domain>"
	}
	return ds[0]
}

func acceptSSH(ctx context.Context, ln net.Listener) {
	go func() { <-ctx.Done(); _ = ln.Close() }()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("SSH accept: %v", err)
			continue
		}
		go handleSSH(c)
	}
}

func handleSSH(c net.Conn) {
	s, ok := c.(*tailssh.Session)
	if !ok {
		_ = c.Close()
		return
	}
	defer s.Close()
	local, err := user.Current()
	if err != nil {
		log.Printf("SSH current user: %v", err)
		return
	}
	if s.User() != local.Username {
		fmt.Fprintf(s.Stderr(), "portable-ts: this runtime can only execute sessions as local user %q (requested %q)\n", local.Username, s.User())
		_ = s.Exit(126)
		return
	}
	if s.Subsystem() == "sftp" {
		ss, err := sftp.NewServer(s)
		if err != nil {
			fmt.Fprintf(s.Stderr(), "SFTP init: %v\n", err)
			_ = s.Exit(1)
			return
		}
		err = ss.Serve()
		if err != nil && !errors.Is(err, io.EOF) {
			log.Printf("SFTP session: %v", err)
		}
		_ = ss.Close()
		_ = s.Exit(0)
		return
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	var cmd *exec.Cmd
	if raw := s.RawCommand(); raw != "" {
		cmd = exec.Command(shell, "-lc", raw)
	} else {
		cmd = exec.Command(shell, "-l")
	}
	cmd.Env = append(os.Environ(), s.Environ()...)
	cmd.Env = append(cmd.Env, "USER="+local.Username, "LOGNAME="+local.Username, "HOME="+local.HomeDir)
	if p, wins, hasPTY := s.Pty(); hasPTY {
		cmd.Env = append(cmd.Env, "TERM="+p.Term)
		ws := &pty.Winsize{Rows: uint16(max(1, p.Window.Height)), Cols: uint16(max(1, p.Window.Width)), X: uint16(max(0, p.Window.WidthPixels)), Y: uint16(max(0, p.Window.HeightPixels))}
		f, err := pty.StartWithSize(cmd, ws)
		if err != nil {
			fmt.Fprintf(s.Stderr(), "PTY start: %v\n", err)
			_ = s.Exit(1)
			return
		}
		go func() {
			for w := range wins {
				_ = pty.Setsize(f, &pty.Winsize{Rows: uint16(max(1, w.Height)), Cols: uint16(max(1, w.Width)), X: uint16(max(0, w.WidthPixels)), Y: uint16(max(0, w.HeightPixels))})
			}
		}()
		go func() { _, _ = io.Copy(f, s) }()
		_, _ = io.Copy(s, f)
		err = cmd.Wait()
		_ = f.Close()
	} else {
		stdin, e1 := cmd.StdinPipe()
		stdout, e2 := cmd.StdoutPipe()
		cmd.Stderr = s.Stderr()
		if e1 != nil || e2 != nil {
			fmt.Fprintf(s.Stderr(), "pipe setup failed: %v %v\n", e1, e2)
			_ = s.Exit(1)
			return
		}
		if err = cmd.Start(); err == nil {
			go func() { _, _ = io.Copy(stdin, s); _ = stdin.Close() }()
			_, _ = io.Copy(s, stdout)
			err = cmd.Wait()
		}
	}
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	_ = s.Exit(code)
}

func requireLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("expected host:port: %w", err)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("HTTP proxy must bind to loopback (127.0.0.1 or ::1); got %q", host)
	}
	return nil
}

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

// systemDial routes control-plane and DERP TCP connections through the host's
// proxy environment when configured. UDP is deliberately left direct so the
// Tailscale engine can attempt P2P and otherwise fall back to DERP/TCP.
func systemDial(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}
	if strings.HasPrefix(network, "udp") {
		return d.DialContext(ctx, network, addr)
	}
	target := &url.URL{Scheme: "https", Host: addr}
	proxyURL, err := http.ProxyFromEnvironment(&http.Request{URL: target})
	if err != nil {
		return nil, fmt.Errorf("resolve proxy: %w", err)
	}
	if proxyURL == nil {
		return d.DialContext(ctx, network, addr)
	}
	switch strings.ToLower(proxyURL.Scheme) {
	case "socks5", "socks5h":
		pd, err := proxy.FromURL(proxyURL, d)
		if err != nil {
			return nil, err
		}
		if cpd, ok := pd.(proxy.ContextDialer); ok {
			return cpd.DialContext(ctx, "tcp", addr)
		}
		return pd.Dial("tcp", addr)
	case "http", "https":
		proxyAddr := proxyURL.Host
		if _, _, splitErr := net.SplitHostPort(proxyAddr); splitErr != nil {
			port := "80"
			if proxyURL.Scheme == "https" {
				port = "443"
			}
			proxyAddr = net.JoinHostPort(proxyURL.Hostname(), port)
		}
		pc, err := d.DialContext(ctx, "tcp", proxyAddr)
		if err != nil {
			return nil, fmt.Errorf("dial HTTP proxy: %w", err)
		}
		if proxyURL.Scheme == "https" {
			host := proxyURL.Hostname()
			tc := tls.Client(pc, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
			if err := tc.HandshakeContext(ctx); err != nil {
				pc.Close()
				return nil, fmt.Errorf("TLS to HTTP proxy: %w", err)
			}
			pc = tc
		}
		req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: addr}, Host: addr, Header: make(http.Header)}
		if proxyURL.User != nil {
			pass, _ := proxyURL.User.Password()
			token := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":" + pass))
			req.Header.Set("Proxy-Authorization", "Basic "+token)
		}
		if err := req.Write(pc); err != nil {
			pc.Close()
			return nil, fmt.Errorf("write CONNECT: %w", err)
		}
		br := bufio.NewReader(pc)
		resp, err := http.ReadResponse(br, req)
		if err != nil {
			pc.Close()
			return nil, fmt.Errorf("read CONNECT response: %w", err)
		}
		if resp.StatusCode != http.StatusOK {
			pc.Close()
			return nil, fmt.Errorf("HTTP proxy CONNECT failed: %s", resp.Status)
		}
		return &bufferedConn{Conn: pc, reader: br}, nil
	default:
		return nil, fmt.Errorf("unsupported proxy scheme %q (supported: http, https, socks5)", proxyURL.Scheme)
	}
}

func newHTTPProxy(srv *tsnet.Server) http.Handler {
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) { return srv.Dial(ctx, network, addr) }}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			up, err := srv.Dial(r.Context(), "tcp", r.Host)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				up.Close()
				http.Error(w, "hijacking unsupported", 500)
				return
			}
			client, rw, err := hj.Hijack()
			if err != nil {
				up.Close()
				return
			}
			_, _ = rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
			_ = rw.Flush()
			go func() { _, _ = io.Copy(up, client); _ = up.Close() }()
			_, _ = io.Copy(client, up)
			_ = client.Close()
			return
		}
		out := r.Clone(r.Context())
		out.RequestURI = ""
		if out.URL.Scheme == "" {
			out.URL.Scheme = "http"
		}
		if out.URL.Host == "" {
			out.URL.Host = r.Host
		}
		resp, err := transport.RoundTrip(out)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer resp.Body.Close()
		for k, vv := range resp.Header {
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})
}
