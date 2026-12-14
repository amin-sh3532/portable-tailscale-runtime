package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestParseFunnels(t *testing.T) {
	got, err := parseFunnels([]string{"443=http://127.0.0.1:3000", "8443=https://127.0.0.1:8443"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].port != "443" || got[1].port != "8443" {
		t.Fatalf("unexpected result: %#v", got)
	}
}

func TestParseFunnelsRejectsUnsupportedPort(t *testing.T) {
	if _, err := parseFunnels([]string{"8080=http://127.0.0.1:3000"}); err == nil {
		t.Fatal("expected unsupported port error")
	}
}

func TestParseFunnelsRejectsDuplicatePort(t *testing.T) {
	if _, err := parseFunnels([]string{"443=http://127.0.0.1:3000", "443=http://127.0.0.1:4000"}); err == nil {
		t.Fatal("expected duplicate port error")
	}
}

func TestParseFunnelsRejectsInvalidUpstream(t *testing.T) {
	if _, err := parseFunnels([]string{"443=127.0.0.1:3000"}); err == nil {
		t.Fatal("expected invalid upstream error")
	}
}

func TestRequireLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8080", "[::1]:8080", "localhost:8080"} {
		if err := requireLoopback(addr); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:8080", "192.0.2.1:8080"} {
		if err := requireLoopback(addr); err == nil {
			t.Errorf("expected %s to be rejected", addr)
		}
	}
}

func TestSystemDialHTTPConnectProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	proxyURL := "http://" + ln.Addr().String()
	for _, key := range []string{"HTTPS_PROXY", "https_proxy"} {
		t.Setenv(key, proxyURL)
	}
	for _, key := range []string{"HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(key, "")
	}
	serverErr := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer c.Close()
		br := bufio.NewReader(c)
		req, err := http.ReadRequest(br)
		if err != nil {
			serverErr <- err
			return
		}
		if req.Method != http.MethodConnect || req.Host != "example.invalid:443" {
			serverErr <- fmt.Errorf("unexpected CONNECT request: %s %s", req.Method, req.Host)
			return
		}
		if _, err := io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			serverErr <- err
			return
		}
		b := make([]byte, 4)
		if _, err := io.ReadFull(br, b); err != nil {
			serverErr <- err
			return
		}
		_, err = c.Write(b)
		serverErr <- err
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := systemDial(ctx, "tcp", "example.invalid:443")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != "ping" {
		t.Fatalf("got %q, want ping", got)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestBridgeTCPFullDuplex(t *testing.T) {
	clientProxy, client := net.Pipe()
	backendProxy, backend := net.Pipe()
	defer client.Close()
	defer backend.Close()
	go bridgeTCP(clientProxy, backendProxy)
	go func() {
		buf := make([]byte, 4)
		if _, err := io.ReadFull(backend, buf); err == nil {
			_, _ = backend.Write(buf)
		}
	}()
	if _, err := io.WriteString(client, "ping"); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(client, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != "ping" {
		t.Fatalf("got %q, want ping", got)
	}
}

func TestOpenSSHBackendMustBeLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:2222", "[::1]:2222", "localhost:2222"} {
		if err := requireLoopback(addr); err != nil {
			t.Errorf("expected %s to be accepted: %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:2222", "192.0.2.1:2222", "example.com:2222"} {
		if err := requireLoopback(addr); err == nil {
			t.Errorf("expected %s to be rejected", addr)
		}
	}
}
