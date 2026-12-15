package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/amin-sh3532/portable-tailscale-runtime/internal/embedded"
	"io"
	"log"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"tailscale.com/net/tsaddr"
)

var version = "dev"
var upstreamVersion = "1.106.5"
var buildProfile = "unbundled"

const (
	runtimeBootstrapEnv     = "PORTABLE_TS_BOOTSTRAPPED"
	runtimeBootstrapFileEnv = "PORTABLE_TS_BOOTSTRAP_FILE"
)

type runtimeConfig struct {
	hostname, stateDir, socketPath, authKey, loginServer, socks5Server, httpProxy string
	operatorUser                                                                  string
	peerAPIDNSResolvers                                                           []netip.Addr
	operatorUserSet                                                               bool
	verbose                                                                       int
	noLogsNoSupport                                                               bool
}
type statusResponse struct {
	BackendState string
	Health       []string
	TUN          bool
	Self         struct {
		HostName     string
		DNSName      string
		TailscaleIPs []string
		Tags         []string
		Online       bool
		Relay        string
	}
}
type binaryPaths struct{ tailscaled, tailscale string }

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "help", "--help", "-h":
		usage()
	case "version", "--version", "-v":
		fmt.Println(formatVersionLine(version, upstreamVersion, buildProfile))
	case "doctor":
		if err := doctor(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "tags":
		if err := showTags(); err != nil {
			log.Fatal(err)
		}
	case "run", "daemon":
		if err := run(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	default:
		if err := runCLI(os.Args[1:]); err != nil {
			log.Fatal(err)
		}
	}
}
func usage() {
	fmt.Printf(`Portable Tailscale Runtime %s
Embedded upstream Tailscale: %s
Build profile: %s

Usage:
  portable-ts run [flags]       Start isolated userspace Tailscale daemon
  portable-ts <tailscale args>  Run any official Tailscale CLI command
  portable-ts doctor [--state-dir PATH] [--socket PATH]
  portable-ts version

Runtime flags:
  --hostname NAME               Initial MagicDNS hostname (default: portable-<host>)
  --state-dir PATH              Persistent state directory
  --socket PATH                 Private LocalAPI socket path
  TS_AUTHKEY env                Optional first-enrollment key (never put it in argv)
  --login-server URL            Optional custom control server
  --operator USERNAME           Peer-credential LocalAPI operator (persist with PORTABLE_TS_OPERATOR)
  --verbose N                   Upstream daemon verbosity (default 0)
  --socks5-server ADDR          Optional SOCKS5 listener (default disabled)
  --http-proxy-listen ADDR      Optional HTTP proxy listener (default disabled)
  --peerapi-dns-resolvers IPs   Optional comma-separated fallback DNS IPs for public PeerAPI queries
  --no-logs-no-support          Disable Tailscale log uploads and support

Examples:
  portable-ts run --hostname portable-altare
  portable-ts status
  portable-ts status --json
  portable-ts tags
  portable-ts ssh boxd@true-vale
  portable-ts set --ssh=true
  portable-ts funnel --help
  portable-ts exit-node list

Uses official Tailscale userspace networking: no TUN and no host-route changes.
Node tags, ACLs and SSH policy are controlled by the tailnet control plane.
This launcher does not assign or hardcode tag names or access rules.
`, version, upstreamVersion, buildProfile)
}
func formatVersionLine(version, upstreamVersion, profile string) string {
	return fmt.Sprintf("portable-ts %s (Tailscale %s; profile=%s)", version, upstreamVersion, profile)
}

func doctor(args []string) error {
	stateDir, socket, err := parseDoctorArgs(args)
	if err != nil {
		return err
	}
	fmt.Printf("portable-ts %s\nEmbedded Tailscale: %s\nBuild profile: %s\nPlatform: %s/%s\nNetworking: userspace (no TUN, no host-route changes)\nState: %s\nSocket: %s\n", version, upstreamVersion, buildProfile, runtime.GOOS, runtime.GOARCH, stateDir, socket)
	for _, k := range []string{"TS_AUTHKEY", "PORTABLE_TS_OPERATOR", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"} {
		if os.Getenv(k) != "" {
			fmt.Printf("%s: configured\n", k)
		} else {
			fmt.Printf("%s: not set\n", k)
		}
	}
	printKernelUDPBufferLimits()

	if st, err := os.Stat(socket); err != nil || st.Mode()&os.ModeSocket == 0 {
		fmt.Println("Daemon: not running (LocalAPI socket unavailable)")
		return nil
	}
	p, err := extractBinaries(stateDir)
	if err != nil {
		fmt.Printf("Live diagnostics: unavailable (extract embedded CLI: %v)\n", err)
		return nil
	}
	out, err := newChildCommand(p.tailscale, "--socket="+socket, "status", "--json").Output()
	if err != nil {
		fmt.Printf("Daemon: LocalAPI query failed (%v)\n", err)
		return nil
	}
	var st statusResponse
	if err := json.Unmarshal(out, &st); err != nil {
		fmt.Printf("Daemon: could not decode LocalAPI status (%v)\n", err)
		return nil
	}
	fmt.Printf("Backend state: %s\n", st.BackendState)
	if st.Self.HostName != "" {
		fmt.Printf("Node: %s\nDNS: %s\n", st.Self.HostName, strings.TrimSuffix(st.Self.DNSName, "."))
		if len(st.Self.TailscaleIPs) > 0 {
			fmt.Printf("Tailscale IPs: %s\n", strings.Join(st.Self.TailscaleIPs, ", "))
		}
		fmt.Printf("Online: %t\n", st.Self.Online)
		if st.Self.Relay != "" {
			fmt.Printf("DERP relay: %s\n", st.Self.Relay)
		}
		if len(st.Self.Tags) == 0 {
			fmt.Println("Tags: none assigned by the control plane")
		} else {
			fmt.Printf("Tags: %s\n", strings.Join(st.Self.Tags, ", "))
		}
	} else {
		fmt.Println("Node: not enrolled")
	}
	if st.TUN {
		fmt.Println("TUN: enabled")
	} else {
		fmt.Println("TUN: disabled (expected in userspace mode)")
	}
	if prefs, err := newChildCommand(p.tailscale, "--socket="+socket, "debug", "prefs").Output(); err == nil {
		var pref struct{ RunSSH bool }
		if json.Unmarshal(prefs, &pref) == nil {
			if pref.RunSSH {
				fmt.Println("Tailscale SSH server: enabled")
			} else {
				fmt.Println("Tailscale SSH server: disabled")
			}
		}
	}
	if len(st.Health) == 0 {
		fmt.Println("Control-plane health: no warnings")
	} else {
		fmt.Println("Control-plane health warnings:")
		for _, warning := range st.Health {
			fmt.Printf("  - %s\n", warning)
		}
	}
	return nil
}

func parseDoctorArgs(args []string) (stateDir, socket string, err error) {
	stateDir = defaultStateDir()
	socket = defaultSocketPath()
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.StringVar(&stateDir, "state-dir", stateDir, "Persistent state directory")
	socketFlag := fs.String("socket", "", "Tailscale LocalAPI Unix socket")
	if err = fs.Parse(args); err != nil {
		return "", "", err
	}
	if fs.NArg() != 0 {
		return "", "", fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if flagWasSet(fs, "socket") {
		socket = *socketFlag
	} else if flagWasSet(fs, "state-dir") && os.Getenv("PORTABLE_TS_SOCKET") == "" {
		socket = filepath.Join(stateDir, "tailscaled.sock")
	}
	return stateDir, socket, nil
}

const requestedUDPSocketBufferBytes = 7 * 1024 * 1024

func udpBufferLimitWarning(rmemMax, wmemMax uint64) string {
	if rmemMax == 0 || wmemMax == 0 || (rmemMax >= requestedUDPSocketBufferBytes && wmemMax >= requestedUDPSocketBufferBytes) {
		return ""
	}
	return fmt.Sprintf("kernel UDP buffer ceilings are below Tailscale's 7 MiB request (rmem_max=%d, wmem_max=%d); fallback socket buffers may reduce throughput. No host sysctl changes were attempted.", rmemMax, wmemMax)
}

func printKernelUDPBufferLimits() {
	var rmemMax, wmemMax uint64
	for _, name := range []string{"rmem_default", "rmem_max", "wmem_default", "wmem_max"} {
		path := filepath.Join("/proc/sys/net/core", name)
		value, err := os.ReadFile(path)
		if err == nil {
			raw := strings.TrimSpace(string(value))
			fmt.Println("Kernel UDP socket buffer " + name + ": " + raw)
			parsed, parseErr := strconv.ParseUint(raw, 10, 64)
			if parseErr == nil {
				switch name {
				case "rmem_max":
					rmemMax = parsed
				case "wmem_max":
					wmemMax = parsed
				}
			}
		}
	}
	if warning := udpBufferLimitWarning(rmemMax, wmemMax); warning != "" {
		fmt.Println("UDP buffer warning: " + warning)
	}
}

func run(args []string) error {
	if !runEnvironmentIsBootstrapped(os.Environ()) {
		return reexecRunWithSanitizedEnv()
	}
	authKey, err := readBootstrapAuthKey()
	if err != nil {
		return err
	}
	operatorUser := os.Getenv("PORTABLE_TS_OPERATOR")
	c := runtimeConfig{
		authKey:         authKey,
		operatorUser:    operatorUser,
		operatorUserSet: operatorUser != "",
	}
	_ = os.Unsetenv(runtimeBootstrapEnv)
	_ = os.Unsetenv("PORTABLE_TS_OPERATOR")
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.StringVar(&c.hostname, "hostname", "", "Initial Tailscale hostname")
	fs.StringVar(&c.stateDir, "state-dir", defaultStateDir(), "Persistent state directory")
	fs.StringVar(&c.socketPath, "socket", "", "Tailscale LocalAPI Unix socket")
	fs.StringVar(&c.loginServer, "login-server", "", "Optional custom control server")
	fs.StringVar(&c.operatorUser, "operator", c.operatorUser, "Peer-credential LocalAPI operator username (persist with PORTABLE_TS_OPERATOR)")
	fs.IntVar(&c.verbose, "verbose", 0, "Upstream daemon verbosity")
	fs.StringVar(&c.socks5Server, "socks5-server", "", "Optional SOCKS5 listener")
	fs.StringVar(&c.httpProxy, "http-proxy-listen", "", "Optional HTTP proxy listener")
	peerAPIDNSResolvers := fs.String("peerapi-dns-resolvers", "", "Comma-separated fallback DNS resolver IPs for public PeerAPI queries")
	fs.BoolVar(&c.noLogsNoSupport, "no-logs-no-support", false, "Disable log uploads and support")
	if err := fs.Parse(args); err != nil {
		return err
	}
	hostnameProvided := flagWasSet(fs, "hostname")
	c.operatorUserSet = c.operatorUserSet || flagWasSet(fs, "operator")
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	c.stateDir, err = filepath.Abs(c.stateDir)
	if err != nil {
		return fmt.Errorf("resolve private state directory: %w", err)
	}
	c.peerAPIDNSResolvers, err = parsePeerAPIDNSResolvers(*peerAPIDNSResolvers)
	if err != nil {
		return fmt.Errorf("invalid --peerapi-dns-resolvers: %w", err)
	}
	if c.hostname == "" {
		h, _ := os.Hostname()
		c.hostname = "portable-" + sanitizeHostname(h)
	}
	if c.socketPath == "" {
		c.socketPath = filepath.Join(c.stateDir, "tailscaled.sock")
	}
	c.socketPath, err = filepath.Abs(c.socketPath)
	if err != nil {
		return fmt.Errorf("resolve LocalAPI socket path: %w", err)
	}
	_ = os.Unsetenv("PORTABLE_TS_STATE_DIR")
	_ = os.Unsetenv("PORTABLE_TS_SOCKET")
	if err := ensurePrivateDir(c.stateDir); err != nil {
		return fmt.Errorf("prepare private state directory: %w", err)
	}
	for _, name := range []string{"config", "data", "cache", "xdg-state", "runtime"} {
		if err := ensurePrivateDir(filepath.Join(c.stateDir, name)); err != nil {
			return fmt.Errorf("prepare private %s directory: %w", name, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(c.socketPath), 0755); err != nil {
		return err
	}
	stateLock, err := acquireRuntimeLock(filepath.Join(c.stateDir, "runtime.lock"))
	if err != nil {
		return fmt.Errorf("state directory is already in use by another portable-ts runtime: %w", err)
	}
	defer stateLock.Close()
	socketLock, err := acquireRuntimeLock(c.socketPath + ".portable-ts.lock")
	if err != nil {
		return fmt.Errorf("LocalAPI socket is already owned by another portable-ts runtime: %w", err)
	}
	defer socketLock.Close()
	p, err := extractBinaries(c.stateDir)
	if err != nil {
		return err
	}
	stateFile := persistentStatePath(c.stateDir)
	initialized := fileExists(stateFile)
	da := []string{"--tun=userspace-networking", "--state=" + stateFile, "--statedir=" + c.stateDir, "--socket=" + c.socketPath, "--port=0", "--verbose=" + strconv.Itoa(c.verbose)}
	if c.socks5Server != "" {
		da = append(da, "--socks5-server="+c.socks5Server)
	}
	if c.httpProxy != "" {
		da = append(da, "--outbound-http-proxy-listen="+c.httpProxy)
	}
	if c.noLogsNoSupport {
		da = append(da, "--no-logs-no-support")
	}
	log.Printf("starting official Tailscale %s in userspace mode; state=%s socket=%s hostname=%s", upstreamVersion, c.stateDir, c.socketPath, c.hostname)
	scrubRuntimeEnvironment()
	d := newChildCommand(p.tailscaled, da...)
	d.Env = setEnv(daemonChildEnv(os.Environ(), c.stateDir), "STATE_DIRECTORY", c.stateDir)
	if len(c.peerAPIDNSResolvers) > 0 {
		values := make([]string, 0, len(c.peerAPIDNSResolvers))
		for _, ip := range c.peerAPIDNSResolvers {
			values = append(values, ip.String())
		}
		d.Env = setEnv(d.Env, "TS_PEERAPI_DNS_RESOLVERS", strings.Join(values, ","))
	}
	d.Stdout = os.Stdout
	d.Stderr = os.Stderr
	d.Stdin = os.Stdin
	if err := d.Start(); err != nil {
		return fmt.Errorf("start tailscaled: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- d.Wait() }()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := waitForSocket(ctx, c.socketPath, done, 25*time.Second); err != nil {
		_ = d.Process.Kill()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		return err
	}
	state := getBackendState(p.tailscale, c.socketPath)
	if !initialized || state == "NeedsLogin" || state == "NeedsMachineAuth" {
		upErr := initialUp(ctx, p.tailscale, c)
		c.authKey = "" // Drop the in-memory reference as soon as the one-shot login attempt completes.
		if upErr != nil {
			if ctx.Err() != nil {
				log.Printf("initial tailscale up canceled: %v", upErr)
			} else {
				log.Printf("initial tailscale up: %v", upErr)
				log.Printf("daemon remains running; use portable-ts up or approve the device in the admin console")
			}
		}
	} else {
		c.authKey = "" // Existing state does not need the supplied one-shot key.
		if hostnameProvided {
			if err := setHostname(p.tailscale, c.socketPath, c.hostname); err != nil {
				return fmt.Errorf("apply configured hostname: %w", err)
			}
		}
		log.Printf("existing node state detected (backend=%s); preserving preferences", state)
	}
	if buildProfile == "peercred" && c.operatorUserSet {
		if err := setOperator(p.tailscale, c.socketPath, c.operatorUser); err != nil {
			log.Printf("[warning] could not apply configured LocalAPI operator: %v", err)
		} else {
			log.Printf("configured peer-credential LocalAPI operator")
		}
	}
	if ctx.Err() == nil {
		log.Printf("runtime ready; use portable-ts status and portable-ts ssh user@host")
	}
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("tailscaled exited: %w", err)
		}
		return nil
	case <-ctx.Done():
		log.Printf("stopping daemon without logging out or deleting node state")
		_ = d.Process.Signal(syscall.SIGTERM)
		select {
		case err := <-done:
			if err != nil {
				var ee *exec.ExitError
				if errors.As(err, &ee) && ee.ExitCode() == 0 {
					return nil
				}
				return err
			}
			return nil
		case <-time.After(10 * time.Second):
			_ = d.Process.Kill()
			<-done
			return errors.New("tailscaled did not stop within 10 seconds")
		}
	}
}

// parsePeerAPIDNSResolvers validates the optional, per-runtime PeerAPI DNS fallback list.
// Only IP literals are accepted; ports are fixed to DNS port 53.
func parsePeerAPIDNSResolvers(raw string) ([]netip.Addr, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 4 {
		return nil, fmt.Errorf("at most four resolver IPs are allowed")
	}
	seen := make(map[netip.Addr]bool, len(parts))
	resolvers := make([]netip.Addr, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		ip, err := netip.ParseAddr(part)
		if err != nil || !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || ip.Zone() != "" || ip == tsaddr.TailscaleServiceIP() || ip == tsaddr.TailscaleServiceIPv6() {
			return nil, fmt.Errorf("%q is not a usable resolver IP literal", part)
		}
		if seen[ip] {
			return nil, fmt.Errorf("duplicate resolver IP %q", part)
		}
		seen[ip] = true
		resolvers = append(resolvers, ip)
	}
	return resolvers, nil
}

// persistentStatePath deliberately does not include the embedded upstream version.
// Upgrades and rollbacks therefore reopen the same node identity when the state
// directory is preserved.
func persistentStatePath(stateDir string) string {
	return filepath.Join(stateDir, "tailscaled.state")
}

func embeddedBinaryDir(stateDir, upstream, arch string) string {
	return filepath.Join(stateDir, "bin", upstream, arch)
}

func extractBinaries(stateDir string) (binaryPaths, error) {
	db, cb, err := embedded.Binaries()
	if err != nil {
		return binaryPaths{}, err
	}
	dir := embeddedBinaryDir(stateDir, upstreamVersion, runtime.GOARCH)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return binaryPaths{}, err
	}
	dp, cp := filepath.Join(dir, "tailscaled"), filepath.Join(dir, "tailscale")
	if err = installEmbedded(dp, db); err != nil {
		return binaryPaths{}, err
	}
	if err = installEmbedded(cp, cb); err != nil {
		return binaryPaths{}, err
	}
	return binaryPaths{dp, cp}, nil
}

// acquireRuntimeLock holds an advisory lock for the lifetime of the wrapper.
// The persistent lock file is harmless; the kernel releases the lock on exit,
// including crashes, so stale files never block recovery.
func acquireRuntimeLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func installEmbedded(path string, data []byte) error {
	sum := sha256.Sum256(data)
	expected := hex.EncodeToString(sum[:])

	// Serialize installers for the same versioned path. The lock is held
	// across both atomic renames so concurrent starts cannot observe a
	// binary/sidecar pair from different generations.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return fmt.Errorf("open embedded binary lock: %w", err)
	}
	defer lock.Close()
	if err := lock.Chmod(0600); err != nil {
		return fmt.Errorf("secure embedded binary lock: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock embedded binary: %w", err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	if embeddedBinaryMatches(path, int64(len(data)), expected) {
		return nil
	}
	if err := atomicWriteFile(path, data, 0700); err != nil {
		return fmt.Errorf("replace embedded binary: %w", err)
	}
	if err := atomicWriteFile(path+".sha256", []byte(expected+"\n"), 0600); err != nil {
		return fmt.Errorf("write embedded binary digest: %w", err)
	}
	return nil
}

// atomicWriteFile writes and syncs a unique temporary file in the destination
// directory, then atomically renames it over the destination and syncs the
// directory entry. A failed/interrupted write leaves the previous file intact.
func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	return atomicWriteFileWith(path, data, mode, func(w io.Writer, b []byte) (int, error) {
		return w.Write(b)
	})
}

func atomicWriteFileWith(path string, data []byte, mode os.FileMode, write func(io.Writer, []byte) (int, error)) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if err := f.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	n, err := write(f, data)
	if err != nil {
		cleanup()
		return err
	}
	if n != len(data) {
		cleanup()
		return io.ErrShortWrite
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// embeddedBinaryMatches verifies the bytes on disk rather than trusting a
// digest sidecar plus file metadata. Lstat and SameFile also reject symlinks.
func embeddedBinaryMatches(path string, expectedSize int64, expectedSHA256 string) bool {
	digest, err := os.ReadFile(path + ".sha256")
	if err != nil || strings.TrimSpace(string(digest)) != expectedSHA256 {
		return false
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() != expectedSize || before.Mode().Perm()&0111 == 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) || !opened.Mode().IsRegular() {
		return false
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil || n != expectedSize {
		return false
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(opened, after) || after.Size() != expectedSize {
		return false
	}
	currentPath, err := os.Lstat(path)
	if err != nil || !currentPath.Mode().IsRegular() || !os.SameFile(opened, currentPath) {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == expectedSHA256
}

func envValue(env []string, name string) (string, bool) {
	prefix := name + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimPrefix(entry, prefix), true
		}
	}
	return "", false
}

func writeBootstrapAuthKeyFile(authKey string) (string, error) {
	tmpDir, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", fmt.Errorf("resolve temporary directory for bootstrap auth key: %w", err)
	}
	f, err := os.CreateTemp(tmpDir, ".portable-ts-bootstrap-authkey-*")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if _, err := io.WriteString(f, authKey); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// defaultStateDirFromEnv resolves the state path before the daemon environment
// is pinned to the private XDG locations.
func defaultStateDirFromEnv(env []string) string {
	if stateDir, _ := envValue(env, "PORTABLE_TS_STATE_DIR"); stateDir != "" {
		return stateDir
	}
	if xdgStateHome, _ := envValue(env, "XDG_STATE_HOME"); xdgStateHome != "" {
		return filepath.Join(xdgStateHome, "portable-ts")
	}
	if home, _ := envValue(env, "HOME"); home != "" {
		return filepath.Join(home, ".local", "state", "portable-ts")
	}
	return filepath.Join(os.TempDir(), "portable-ts")
}

// buildRunBootstrapEnv creates the clean environment used by the re-exec. The
// auth key is moved to a mode-0600 file; it is never copied into the new env.
func buildRunBootstrapEnv(env []string) ([]string, string, error) {
	stateDir, err := filepath.Abs(defaultStateDirFromEnv(env))
	if err != nil {
		return nil, "", fmt.Errorf("resolve private state directory for re-exec: %w", err)
	}
	// This is the supervisor's environment, not the daemon's. Preserve the
	// caller's HOME/XDG values for CLI children (notably SSH config), while
	// pinning the resolved runtime state path across re-exec. The daemon gets
	// its own private HOME/XDG environment later via daemonChildEnv.
	filtered := filteredRuntimeEnv(env, false)
	filtered = setEnv(filtered, "PORTABLE_TS_STATE_DIR", stateDir)
	for _, name := range []string{"PORTABLE_TS_OPERATOR", "PORTABLE_TS_SOCKET"} {
		if value, ok := envValue(env, name); ok {
			filtered = setEnv(filtered, name, value)
		}
	}
	var authKeyPath string
	if authKey, _ := envValue(env, "TS_AUTHKEY"); authKey != "" {
		path, err := writeBootstrapAuthKeyFile(authKey)
		if err != nil {
			return nil, "", fmt.Errorf("prepare one-shot auth key for sanitized re-exec: %w", err)
		}
		authKeyPath = path
		filtered = setEnv(filtered, runtimeBootstrapFileEnv, path)
	}
	filtered = setEnv(filtered, runtimeBootstrapEnv, "1")
	return filtered, authKeyPath, nil
}

func runEnvironmentIsBootstrapped(env []string) bool {
	marker, ok := envValue(env, runtimeBootstrapEnv)
	if !ok || marker != "1" {
		return false
	}
	for _, entry := range env {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || name == "" {
			return false
		}
		if runtimeEnvNameAllowed(name, false) {
			continue
		}
		switch name {
		case runtimeBootstrapEnv, runtimeBootstrapFileEnv,
			"PORTABLE_TS_OPERATOR", "PORTABLE_TS_STATE_DIR", "PORTABLE_TS_SOCKET":
			continue
		default:
			return false
		}
	}
	return true
}

func readBootstrapAuthKey() (string, error) {
	path := os.Getenv(runtimeBootstrapFileEnv)
	if path == "" {
		return "", nil
	}
	_ = os.Unsetenv(runtimeBootstrapFileEnv)
	tmpDir, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", fmt.Errorf("resolve temporary directory for bootstrap auth key: %w", err)
	}
	if !filepath.IsAbs(path) || filepath.Dir(path) != tmpDir || !strings.HasPrefix(filepath.Base(path), ".portable-ts-bootstrap-authkey-") {
		return "", errors.New("invalid bootstrap auth-key file path")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("stat bootstrap auth-key file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 16*1024 {
		return "", errors.New("bootstrap auth-key file has unexpected type, permissions, or size")
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid != uint32(os.Getuid()) {
		return "", errors.New("bootstrap auth-key file is not owned by the runtime user")
	}
	data, readErr := os.ReadFile(path)
	removeErr := os.Remove(path)
	if readErr != nil {
		return "", fmt.Errorf("read one-shot auth key after sanitized re-exec: %w", readErr)
	}
	if removeErr != nil && !os.IsNotExist(removeErr) {
		return "", fmt.Errorf("remove bootstrap auth-key file: %w", removeErr)
	}
	return string(data), nil
}

func reexecRunWithSanitizedEnv() error {
	env, authKeyPath, err := buildRunBootstrapEnv(os.Environ())
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		if authKeyPath != "" {
			_ = os.Remove(authKeyPath)
		}
		return fmt.Errorf("locate portable-ts executable for sanitized re-exec: %w", err)
	}
	argv := append([]string(nil), os.Args...)
	if len(argv) != 0 {
		argv[0] = exe
	}
	if err := syscall.Exec(exe, argv, env); err != nil {
		if authKeyPath != "" {
			_ = os.Remove(authKeyPath)
		}
		return fmt.Errorf("re-exec portable-ts with sanitized environment: %w", err)
	}
	return nil
}

// sensitiveEnvName reports environment names that commonly carry credentials.
func sensitiveEnvName(name string) bool {
	compact := strings.NewReplacer("_", "", "-", "").Replace(strings.ToUpper(name))
	for _, marker := range []string{
		"TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "BEARER",
		"APIKEY", "ACCESSKEY", "AUTHKEY", "PRIVATEKEY", "SIGNINGKEY", "ENCRYPTIONKEY",
	} {
		if strings.Contains(compact, marker) {
			return true
		}
	}
	return false
}

// runtimeEnvNameAllowed is an allowlist: children receive only runtime-relevant
// environment variables. SSH-agent/UI variables are limited to CLI children;
// tailscaled itself never receives an SSH agent socket.
func runtimeEnvNameAllowed(name string, allowSSH bool) bool {
	if sensitiveEnvName(name) {
		return false
	}
	switch name {
	case "PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "TZ", "TMPDIR", "TMP", "TEMP",
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
		"http_proxy", "https_proxy", "all_proxy", "no_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "CURL_CA_BUNDLE",
		"GODEBUG", "GOMAXPROCS", "GOMEMLIMIT", "GOGC",
		"TS_LOGS_DIR", "TERM", "NO_COLOR",
		"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME":
		return true
	case "SSH_AUTH_SOCK", "SSH_ASKPASS", "DISPLAY", "PAGER", "LESS":
		return allowSSH
	}
	return strings.HasPrefix(name, "LC_") || strings.HasPrefix(name, "TS_DEBUG_")
}

func filteredRuntimeEnv(env []string, allowSSH bool) []string {
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, ok := strings.Cut(entry, "=")
		if ok && runtimeEnvNameAllowed(name, allowSSH) {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

// daemonChildEnv pins every standard per-user storage location to the
// configured private runtime directory. The supervisor may itself run with a
// host HOME/XDG layout (including another Tailscale installation); passing
// those values through would let the embedded daemon escape --state-dir.
func daemonChildEnv(env []string, stateDir string) []string {
	filtered := filteredRuntimeEnv(env, false)
	for name, value := range map[string]string{
		"HOME":            stateDir,
		"XDG_CONFIG_HOME": filepath.Join(stateDir, "config"),
		"XDG_DATA_HOME":   filepath.Join(stateDir, "data"),
		"XDG_CACHE_HOME":  filepath.Join(stateDir, "cache"),
		"XDG_STATE_HOME":  filepath.Join(stateDir, "xdg-state"),
		"XDG_RUNTIME_DIR": filepath.Join(stateDir, "runtime"),
		"TS_LOGS_DIR":     stateDir,
	} {
		filtered = setEnv(filtered, name, value)
	}
	return filtered
}

func cliChildEnv(env []string) []string { return filteredRuntimeEnv(env, true) }

// scrubSensitiveEnvironment removes credential-like variables and wrapper-only
// configuration from this process before it starts a child.
func scrubSensitiveEnvironment() {
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if ok && (sensitiveEnvName(name) || name == "PORTABLE_TS_OPERATOR") {
			_ = os.Unsetenv(name)
		}
	}
}

// scrubRuntimeEnvironment leaves only the documented daemon runtime allowlist
// in the long-running supervisor process.
func scrubRuntimeEnvironment() {
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if ok && !runtimeEnvNameAllowed(name, false) {
			_ = os.Unsetenv(name)
		}
	}
}

func withParentDeathSignal(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	scrubSensitiveEnvironment()
	cmd.Env = cliChildEnv(os.Environ())
	return cmd
}

func newChildCommand(path string, args ...string) *exec.Cmd {
	return withParentDeathSignal(exec.Command(path, args...))
}

func newChildCommandContext(ctx context.Context, path string, args ...string) *exec.Cmd {
	return withParentDeathSignal(exec.CommandContext(ctx, path, args...))
}

func waitForSocket(ctx context.Context, s string, done <-chan error, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case e := <-done:
			if e == nil {
				return errors.New("tailscaled exited before LocalAPI socket opened")
			}
			return fmt.Errorf("tailscaled exited before LocalAPI socket opened: %w", e)
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("timed out waiting for LocalAPI socket %s", s)
		case <-tick.C:
			if st, e := os.Stat(s); e == nil && st.Mode()&os.ModeSocket != 0 {
				return nil
			}
		}
	}
}
func getBackendState(cli, socket string) string {
	out, _ := newChildCommand(cli, "--socket="+socket, "status", "--json").CombinedOutput()
	var s statusResponse
	_ = json.Unmarshal(out, &s)
	return s.BackendState
}

func flagWasSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

func setHostname(cli, socket, hostname string) error {
	cmd := newChildCommand(cli, "--socket="+socket, "set", "--hostname="+hostname)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func setOperator(cli, socket, operatorUser string) error {
	cmd := newChildCommand(cli, "--socket="+socket, "set", "--operator="+operatorUser)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func initialUpArgs(c runtimeConfig, operatorUser string, operatorUserSet bool) []string {
	args := []string{"--socket=" + c.socketPath, "up", "--hostname=" + c.hostname}
	if c.loginServer != "" {
		args = append(args, "--login-server="+c.loginServer)
	}
	if operatorUserSet {
		args = append(args, "--operator="+operatorUser)
	}
	return args
}

// readOperatorUser preserves an explicitly configured LocalAPI operator when
// initialUp has to repeat "tailscale up" during login or machine-auth recovery.
func readOperatorUser(cli, socket string) (string, error) {
	out, err := newChildCommand(cli, "--socket="+socket, "get", "operator").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func initialUp(ctx context.Context, cli string, c runtimeConfig) error {
	operatorUser, operatorUserSet := c.operatorUser, c.operatorUserSet
	if buildProfile == "peercred" && !operatorUserSet {
		current, err := readOperatorUser(cli, c.socketPath)
		if err != nil {
			log.Printf("[warning] could not read current LocalAPI operator; set PORTABLE_TS_OPERATOR or --operator to preserve it across recovery: %v", err)
		} else if current != "" {
			operatorUser, operatorUserSet = current, true
		}
	}
	if buildProfile != "peercred" {
		operatorUser, operatorUserSet = "", false
	}
	args := initialUpArgs(c, operatorUser, operatorUserSet)
	var keyPath string
	if c.authKey != "" {
		f, e := os.CreateTemp(filepath.Dir(c.socketPath), ".authkey-*")
		if e != nil {
			return e
		}
		keyPath = f.Name()
		if e = f.Chmod(0600); e != nil {
			f.Close()
			_ = os.Remove(keyPath)
			return e
		}
		if _, e = io.WriteString(f, c.authKey); e != nil {
			f.Close()
			_ = os.Remove(keyPath)
			return e
		}
		if e = f.Close(); e != nil {
			_ = os.Remove(keyPath)
			return e
		}
		defer os.Remove(keyPath)
		args = append(args, "--auth-key=file:"+keyPath)
	}
	cmd := newChildCommandContext(ctx, cli, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if e := cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("tailscale up: %w", e)
	}
	return nil
}

func showTags() error {
	state := defaultStateDir()
	p, err := extractBinaries(state)
	if err != nil {
		return err
	}
	out, err := newChildCommand(p.tailscale, "--socket="+defaultSocketPath(), "status", "--json").Output()
	if err != nil {
		return fmt.Errorf("read Tailscale status: %w", err)
	}
	var st statusResponse
	if err := json.Unmarshal(out, &st); err != nil {
		return fmt.Errorf("decode Tailscale status: %w", err)
	}
	if st.Self.HostName == "" {
		return fmt.Errorf("Tailscale node is not logged in or has no self status")
	}
	fmt.Printf("Node: %s\nDNS: %s\n", st.Self.HostName, strings.TrimSuffix(st.Self.DNSName, "."))
	if len(st.Self.Tags) == 0 {
		fmt.Println("Tags: none assigned by the control plane")
		return nil
	}
	fmt.Println("Tags:")
	for _, tag := range st.Self.Tags {
		fmt.Printf("  %s\n", tag)
	}
	return nil
}

func runCLI(args []string) error {
	if isUpstreamUpdateCommand(args) {
		return errors.New("tailscale update is disabled in Portable mode; install a verified Portable release using the procedure in docs/portable-updates.md")
	}
	state := defaultStateDir()
	p, e := extractBinaries(state)
	if e != nil {
		return e
	}
	cmdArgs := append([]string{"--socket=" + defaultSocketPath()}, args...)
	cmd := newChildCommand(p.tailscale, cmdArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// isUpstreamUpdateCommand detects the CLI subcommand after supported global
// flags. Portable releases are updated as a whole; the upstream updater must
// never target host packages, extracted payloads, or unrelated service units.
func isUpstreamUpdateCommand(args []string) bool {
	for i := 0; i < len(args); {
		arg := args[i]
		if arg == "--" {
			return i+1 < len(args) && args[i+1] == "update"
		}
		if !strings.HasPrefix(arg, "-") {
			return arg == "update"
		}
		switch arg {
		case "--socket", "--timeout":
			i += 2
		default:
			i++
		}
	}
	return false
}

func setEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

func defaultStateDir() string {
	if v := os.Getenv("PORTABLE_TS_STATE_DIR"); v != "" {
		return v
	}
	if v := os.Getenv("XDG_STATE_HOME"); v != "" {
		return filepath.Join(v, "portable-ts")
	}
	h, e := os.UserHomeDir()
	if e != nil || h == "" {
		return filepath.Join(os.TempDir(), "portable-ts")
	}
	return filepath.Join(h, ".local", "state", "portable-ts")
}
func defaultSocketPath() string {
	if v := os.Getenv("PORTABLE_TS_SOCKET"); v != "" {
		return v
	}
	if s, e := os.Stat("/run/portable-ts/tailscaled.sock"); e == nil && s.Mode()&os.ModeSocket != 0 {
		return "/run/portable-ts/tailscaled.sock"
	}
	return filepath.Join(defaultStateDir(), "tailscaled.sock")
}
func ensurePrivateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return os.Chmod(path, 0700)
}

func fileExists(p string) bool { _, e := os.Stat(p); return e == nil }
func sanitizeHostname(h string) string {
	h = strings.ToLower(h)
	var b strings.Builder
	for _, r := range h {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			b.WriteRune(r)
		} else if r == ' ' || r == '_' || r == '.' {
			b.WriteByte('-')
		}
	}
	v := strings.Trim(b.String(), "-")
	if v == "" {
		return "node"
	}
	if len(v) > 48 {
		v = v[:48]
	}
	return v
}
