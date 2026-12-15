package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestFormatVersionLineIncludesBuildProfile(t *testing.T) {
	got := formatVersionLine("v0.3.0-ts1.106.6", "1.106.6", "peercred")
	want := "portable-ts v0.3.0-ts1.106.6 (Tailscale 1.106.6; profile=peercred)"
	if got != want {
		t.Fatalf("formatVersionLine() = %q, want %q", got, want)
	}
}

func TestIsUpstreamUpdateCommand(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "plain update", args: []string{"update"}, want: true},
		{name: "socket equals before update", args: []string{"--socket=/tmp/ts.sock", "update"}, want: true},
		{name: "socket value before update", args: []string{"--socket", "/tmp/ts.sock", "update"}, want: true},
		{name: "timeout before update", args: []string{"--timeout", "10s", "update"}, want: true},
		{name: "flags terminator before update", args: []string{"--", "update"}, want: true},
		{name: "status command", args: []string{"status"}, want: false},
		{name: "auto update preference", args: []string{"set", "--auto-update=false"}, want: false},
		{name: "argument named update after command", args: []string{"status", "update"}, want: false},
		{name: "empty", args: nil, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isUpstreamUpdateCommand(tt.args); got != tt.want {
				t.Fatalf("isUpstreamUpdateCommand(%q) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

func TestRunCLIRejectsUpdateBeforeTouchingState(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		fakeTools bool
	}{
		{name: "host package and service tools available", fakeTools: true},
		{name: "no host package manager or service tools", fakeTools: false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			dir := t.TempDir()
			stateDir := filepath.Join(dir, "must-not-be-created")
			marker := filepath.Join(dir, "host-tool-invoked")
			t.Setenv("PORTABLE_TS_STATE_DIR", stateDir)

			if scenario.fakeTools {
				binDir := filepath.Join(dir, "bin")
				if err := os.Mkdir(binDir, 0700); err != nil {
					t.Fatal(err)
				}
				for _, tool := range []string{"apt-get", "systemctl", "service"} {
					script := "#!/bin/sh\nprintf '%s\\n' " + tool + " >> " + marker + "\n"
					if err := os.WriteFile(filepath.Join(binDir, tool), []byte(script), 0700); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("PATH", binDir)
			} else {
				t.Setenv("PATH", "")
			}

			err := runCLI([]string{"update"})
			if err == nil || !strings.Contains(err.Error(), "disabled in Portable mode") ||
				!strings.Contains(err.Error(), "docs/portable-updates.md") {
				t.Fatalf("runCLI(update) error = %v, want clear Portable-mode rejection", err)
			}
			if _, statErr := os.Stat(stateDir); !os.IsNotExist(statErr) {
				t.Fatalf("update rejection touched/extracted runtime state: stat err = %v", statErr)
			}
			if _, markerErr := os.Stat(marker); !os.IsNotExist(markerErr) {
				t.Fatalf("upstream host package/service tool was invoked: stat err = %v", markerErr)
			}
		})
	}
}

func TestChildCommandsUseParentDeathSignal(t *testing.T) {
	commands := []*exec.Cmd{
		newChildCommand("/bin/true"),
		newChildCommandContext(context.Background(), "/bin/true"),
	}
	for i, cmd := range commands {
		if cmd.SysProcAttr == nil {
			t.Fatalf("command %d: SysProcAttr is nil", i)
		}
		if got, want := cmd.SysProcAttr.Pdeathsig, syscall.SIGTERM; got != want {
			t.Fatalf("command %d: Pdeathsig = %v, want %v", i, got, want)
		}
	}
}

func TestRunEnvironmentIsBootstrappedRequiresCleanEnvironment(t *testing.T) {
	safe := []string{
		"PATH=/usr/bin", "HOME=/tmp/home", "PORTABLE_TS_OPERATOR=nobody",
		"PORTABLE_TS_BOOTSTRAPPED=1", "PORTABLE_TS_STATE_DIR=/tmp/state",
	}
	if !runEnvironmentIsBootstrapped(safe) {
		t.Fatal("expected clean bootstrap environment to pass")
	}
	for _, extra := range []string{"TS_TEST_TOKEN=redacted", "GITHUB_API_TOKEN=redacted", "CLOUDFLARE_ACCOUNT_ID=account-id", "SSH_AUTH_SOCK=/tmp/agent.sock"} {
		if runEnvironmentIsBootstrapped(append(append([]string(nil), safe...), extra)) {
			t.Errorf("environment with %q should require re-exec", extra)
		}
	}
}

func TestBuildRunBootstrapEnvMovesAuthKeyOutOfEnvironment(t *testing.T) {
	input := []string{
		"PATH=/usr/bin", "HOME=/tmp/home", "HTTP_PROXY=http://127.0.0.1:8080",
		"PORTABLE_TS_OPERATOR=nobody", "PORTABLE_TS_STATE_DIR=/tmp/state", "PORTABLE_TS_SOCKET=/tmp/run.sock",
		"XDG_CONFIG_HOME=/host/config", "XDG_DATA_HOME=/host/data", "XDG_CACHE_HOME=/host/cache",
		"XDG_STATE_HOME=/host/state", "XDG_RUNTIME_DIR=/run/user/1000", "TS_LOGS_DIR=/var/log/host",
		"TS_AUTHKEY=tskey-auth-bootstrap-test", "TS_TEST_TOKEN=redacted", "GITHUB_API_TOKEN=redacted",
		"CLOUDFLARE_ACCOUNT_ID=account-id", "SSH_AUTH_SOCK=/tmp/agent.sock",
	}
	got, keyPath, err := buildRunBootstrapEnv(input)
	if err != nil {
		t.Fatal(err)
	}
	if keyPath == "" {
		t.Fatal("bootstrap auth-key file was not created")
	}
	defer os.Remove(keyPath)
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("bootstrap auth-key mode = %04o, want 0600", got)
	}
	key, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(key) != "tskey-auth-bootstrap-test" {
		t.Fatal("bootstrap auth-key file content mismatch")
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"PATH=/usr/bin", "HOME=/tmp/home", "HTTP_PROXY=http://127.0.0.1:8080",
		"PORTABLE_TS_OPERATOR=nobody", "PORTABLE_TS_STATE_DIR=/tmp/state", "PORTABLE_TS_SOCKET=/tmp/run.sock",
		"XDG_CONFIG_HOME=/host/config", "XDG_DATA_HOME=/host/data", "XDG_CACHE_HOME=/host/cache",
		"XDG_STATE_HOME=/host/state", "XDG_RUNTIME_DIR=/run/user/1000", "TS_LOGS_DIR=/var/log/host",
		"PORTABLE_TS_BOOTSTRAPPED=1", "PORTABLE_TS_BOOTSTRAP_FILE=" + keyPath,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("bootstrap env omitted %q", want)
		}
	}
	for _, forbidden := range []string{
		"TS_AUTHKEY=", "TS_TEST_TOKEN=", "GITHUB_API_TOKEN=", "CLOUDFLARE_ACCOUNT_ID=", "SSH_AUTH_SOCK=",
	} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("bootstrap env retained %q", forbidden)
		}
	}
}

func TestBuildRunBootstrapEnvPinsResolvedDefaultStateDir(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		want string
	}{
		{name: "home default", env: []string{"PATH=/usr/bin", "HOME=/tmp/user-home"}, want: "/tmp/user-home/.local/state/portable-ts"},
		{name: "xdg default", env: []string{"PATH=/usr/bin", "HOME=/tmp/user-home", "XDG_STATE_HOME=/tmp/user-state"}, want: "/tmp/user-state/portable-ts"},
		{name: "explicit state dir", env: []string{"PATH=/usr/bin", "HOME=/tmp/user-home", "PORTABLE_TS_STATE_DIR=/tmp/explicit-state"}, want: "/tmp/explicit-state"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, keyPath, err := buildRunBootstrapEnv(tt.env)
			if err != nil {
				t.Fatal(err)
			}
			if keyPath != "" {
				t.Fatalf("unexpected bootstrap key path %q", keyPath)
			}
			if stateDir, _ := envValue(got, "PORTABLE_TS_STATE_DIR"); stateDir != tt.want {
				t.Fatalf("PORTABLE_TS_STATE_DIR = %q, want %q", stateDir, tt.want)
			}
			if home, _ := envValue(got, "HOME"); home != "/tmp/user-home" {
				t.Fatalf("caller HOME = %q, want /tmp/user-home", home)
			}
			if tt.name == "xdg default" {
				if xdg, _ := envValue(got, "XDG_STATE_HOME"); xdg != "/tmp/user-state" {
					t.Fatalf("caller XDG_STATE_HOME = %q, want /tmp/user-state", xdg)
				}
			}
		})
	}
}

func TestBuildRunBootstrapEnvResolvesRelativeStateDir(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(wd, "relative-state")
	got, keyPath, err := buildRunBootstrapEnv([]string{"PATH=/usr/bin", "HOME=/tmp/home", "PORTABLE_TS_STATE_DIR=relative-state"})
	if err != nil {
		t.Fatal(err)
	}
	if keyPath != "" {
		t.Fatalf("unexpected bootstrap key path %q", keyPath)
	}
	if stateDir, _ := envValue(got, "PORTABLE_TS_STATE_DIR"); stateDir != want {
		t.Fatalf("PORTABLE_TS_STATE_DIR = %q, want %q", stateDir, want)
	}
	if home, _ := envValue(got, "HOME"); home != "/tmp/home" {
		t.Fatalf("caller HOME = %q, want /tmp/home", home)
	}
}

func TestReadBootstrapAuthKeyRemovesFileAndEnvPath(t *testing.T) {
	path, err := writeBootstrapAuthKeyFile("tskey-auth-read-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(runtimeBootstrapFileEnv, path)
	got, err := readBootstrapAuthKey()
	if err != nil {
		t.Fatal(err)
	}
	if got != "tskey-auth-read-test" {
		t.Fatalf("readBootstrapAuthKey() = %q", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("bootstrap auth-key file remains (stat err=%v)", err)
	}
	if _, ok := os.LookupEnv(runtimeBootstrapFileEnv); ok {
		t.Fatal("bootstrap auth-key file path remains in environment")
	}
}

func TestSensitiveEnvName(t *testing.T) {
	for _, name := range []string{
		"TS_AUTHKEY", "TS_TEST_TOKEN", "TS_DEBUG_TOKEN", "GITHUB_API_TOKEN", "CLOUDFLARE_API_TOKEN",
		"DAYTONA_API_KEY", "IROH_SERVICES_API_SECRET", "telegram_bot_token",
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "SLACK_BOT_TOKEN",
	} {
		if !sensitiveEnvName(name) {
			t.Errorf("sensitiveEnvName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"PATH", "HOME", "HTTP_PROXY", "TS_DEBUG_PREFER_IPV6_USERDIAL", "CLOUDFLARE_ACCOUNT_ID"} {
		if sensitiveEnvName(name) {
			t.Errorf("sensitiveEnvName(%q) = true, want false", name)
		}
	}
}

func TestDaemonChildEnvIsMinimal(t *testing.T) {
	input := []string{
		"PATH=/usr/bin", "HOME=/tmp/home", "HTTP_PROXY=http://127.0.0.1:8080",
		"TS_DEBUG_SAMPLE=1", "PORTABLE_TS_OPERATOR=nobody", "TS_AUTHKEY=redacted",
		"TS_TEST_TOKEN=redacted", "GITHUB_API_TOKEN=redacted", "DAYTONA_API_KEY=redacted",
		"IROH_SERVICES_API_SECRET=redacted", "CLOUDFLARE_ACCOUNT_ID=account-id",
		"SSH_AUTH_SOCK=/tmp/agent.sock", "XDG_CONFIG_HOME=/host/config", "XDG_DATA_HOME=/host/data",
		"XDG_CACHE_HOME=/host/cache", "XDG_STATE_HOME=/host/state", "XDG_RUNTIME_DIR=/run/user/999",
		"TS_LOGS_DIR=/var/log/host-tailscale",
	}
	got := daemonChildEnv(input, "/private/runtime")
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"PATH=/usr/bin", "HOME=/private/runtime", "HTTP_PROXY=http://127.0.0.1:8080", "TS_DEBUG_SAMPLE=1",
		"XDG_CONFIG_HOME=/private/runtime/config", "XDG_DATA_HOME=/private/runtime/data",
		"XDG_CACHE_HOME=/private/runtime/cache", "XDG_STATE_HOME=/private/runtime/xdg-state",
		"XDG_RUNTIME_DIR=/private/runtime/runtime", "TS_LOGS_DIR=/private/runtime",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("daemonChildEnv omitted %q from %q", want, joined)
		}
	}
	for _, forbidden := range []string{
		"/host/config", "/host/data", "/host/cache", "/host/state", "/run/user/999", "/var/log/host-tailscale",
		"PORTABLE_TS_OPERATOR=", "TS_AUTHKEY=", "TS_TEST_TOKEN=", "GITHUB_API_TOKEN=",
		"DAYTONA_API_KEY=", "IROH_SERVICES_API_SECRET=", "CLOUDFLARE_ACCOUNT_ID=", "SSH_AUTH_SOCK=",
	} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("daemonChildEnv retained %q in %q", forbidden, joined)
		}
	}
}

func TestCLIChildEnvPreservesCallerHomeAndSSHAgent(t *testing.T) {
	input := []string{
		"PATH=/usr/bin", "HOME=/home/portable-ts", "XDG_CONFIG_HOME=/home/portable-ts/.config",
		"SSH_AUTH_SOCK=/tmp/agent.sock", "TS_TEST_TOKEN=redacted",
	}
	cli := strings.Join(cliChildEnv(input), "\n")
	daemon := strings.Join(daemonChildEnv(input, "/private/runtime"), "\n")
	for _, want := range []string{"HOME=/home/portable-ts", "XDG_CONFIG_HOME=/home/portable-ts/.config", "SSH_AUTH_SOCK=/tmp/agent.sock"} {
		if !strings.Contains(cli, want) {
			t.Errorf("CLI child environment did not preserve %q", want)
		}
	}
	if strings.Contains(daemon, "SSH_AUTH_SOCK=") {
		t.Fatal("daemon child environment unexpectedly preserved SSH_AUTH_SOCK")
	}
	if strings.Contains(cli, "TS_TEST_TOKEN=") || strings.Contains(daemon, "TS_TEST_TOKEN=") {
		t.Fatal("a secret token was preserved in a child environment")
	}
}

func TestChildCommandScrubsAmbientCredentials(t *testing.T) {
	t.Setenv("TS_TEST_TOKEN", "redacted")
	t.Setenv("GITHUB_API_TOKEN", "redacted")
	t.Setenv("DAYTONA_API_KEY", "redacted")
	t.Setenv("PORTABLE_TS_OPERATOR", "nobody")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:8080")
	cmd := newChildCommand("/bin/true")
	joined := strings.Join(cmd.Env, "\n")
	for _, forbidden := range []string{"TS_TEST_TOKEN=", "GITHUB_API_TOKEN=", "DAYTONA_API_KEY=", "PORTABLE_TS_OPERATOR="} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("child environment retained %q", forbidden)
		}
	}
	if !strings.Contains(joined, "HTTP_PROXY=http://127.0.0.1:8080") {
		t.Fatal("child environment did not preserve HTTP_PROXY")
	}
	for _, name := range []string{"TS_TEST_TOKEN", "GITHUB_API_TOKEN", "DAYTONA_API_KEY", "PORTABLE_TS_OPERATOR"} {
		if _, ok := os.LookupEnv(name); ok {
			t.Errorf("parent environment still contains %s after child creation", name)
		}
	}
}

func TestSanitizeHostname(t *testing.T) {
	tests := map[string]string{
		"Altare":             "altare",
		"my host_name.local": "my-host-name-local",
		"---":                "node",
		"Boxd":               "boxd",
	}
	for input, want := range tests {
		if got := sanitizeHostname(input); got != want {
			t.Errorf("sanitizeHostname(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestDefaultStateDirUsesXDG(t *testing.T) {
	t.Setenv("PORTABLE_TS_STATE_DIR", "")
	t.Setenv("XDG_STATE_HOME", "/tmp/user-state")
	if got, want := defaultStateDir(), filepath.Join("/tmp/user-state", "portable-ts"); got != want {
		t.Fatalf("defaultStateDir() = %q, want %q", got, want)
	}
}

func TestDefaultSocketPathPrefersEnvironment(t *testing.T) {
	t.Setenv("PORTABLE_TS_SOCKET", "/tmp/custom/tailscaled.sock")
	if got := defaultSocketPath(); got != "/tmp/custom/tailscaled.sock" {
		t.Fatalf("defaultSocketPath() = %q", got)
	}
}

func TestSetEnvReplacesExistingValue(t *testing.T) {
	got := setEnv([]string{"PATH=/bin", "STATE_DIRECTORY=/old"}, "STATE_DIRECTORY", "/new")
	if len(got) != 2 || got[1] != "STATE_DIRECTORY=/new" {
		t.Fatalf("setEnv returned %#v", got)
	}
}

func TestStatusResponseReadsControlPlaneTags(t *testing.T) {
	input := []byte(`{"BackendState":"Running","Self":{"HostName":"portable-node","DNSName":"portable-node.example.ts.net.","Tags":["tag:sample"]}}`)
	var status statusResponse
	if err := json.Unmarshal(input, &status); err != nil {
		t.Fatal(err)
	}
	if status.BackendState != "Running" || status.Self.HostName != "portable-node" {
		t.Fatalf("unexpected status: %#v", status)
	}
	if len(status.Self.Tags) != 1 || status.Self.Tags[0] != "tag:sample" {
		t.Fatalf("unexpected self tags: %#v", status.Self.Tags)
	}
}

func TestAcquireRuntimeLockExcludesSecondOwnerAndRecoversAfterClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.lock")
	first, err := acquireRuntimeLock(path)
	if err != nil {
		t.Fatalf("acquire first lock: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("runtime lock mode = %04o, want 0600", got)
	}
	if second, err := acquireRuntimeLock(path); err == nil {
		_ = second.Close()
		t.Fatal("second runtime unexpectedly acquired an active lock")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	third, err := acquireRuntimeLock(path)
	if err != nil {
		t.Fatalf("lock was not released after owner close: %v", err)
	}
	_ = third.Close()
}

func TestEnsurePrivateDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := ensurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != 0700 {
		t.Fatalf("state directory mode = %04o, want 0700", got)
	}
}

func TestStatusResponseIncludesRestrictedRuntimeDiagnostics(t *testing.T) {
	input := []byte(`{"BackendState":"Running","TUN":false,"Health":["SSH policy denies access"],"Self":{"HostName":"altare","DNSName":"altare-1.example.ts.net.","TailscaleIPs":["100.64.0.1"],"Tags":["tag:co-admin"],"Online":true,"Relay":"ams"}}`)
	var status statusResponse
	if err := json.Unmarshal(input, &status); err != nil {
		t.Fatal(err)
	}
	if status.BackendState != "Running" || status.TUN {
		t.Fatalf("unexpected runtime state: %#v", status)
	}
	if len(status.Health) != 1 || status.Health[0] != "SSH policy denies access" {
		t.Fatalf("unexpected health warnings: %#v", status.Health)
	}
	if status.Self.HostName != "altare" || status.Self.DNSName != "altare-1.example.ts.net." || !status.Self.Online || status.Self.Relay != "ams" {
		t.Fatalf("unexpected self diagnostics: %#v", status.Self)
	}
	if len(status.Self.TailscaleIPs) != 1 || status.Self.TailscaleIPs[0] != "100.64.0.1" || len(status.Self.Tags) != 1 || status.Self.Tags[0] != "tag:co-admin" {
		t.Fatalf("unexpected node identity: %#v", status.Self)
	}
}

func TestFlagWasSet(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.String("hostname", "default-host", "")
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if flagWasSet(fs, "hostname") {
		t.Fatal("hostname should not be marked explicit when the default is used")
	}
	fs = flag.NewFlagSet("test", flag.ContinueOnError)
	fs.String("hostname", "default-host", "")
	if err := fs.Parse([]string{"--hostname=altare-2"}); err != nil {
		t.Fatal(err)
	}
	if !flagWasSet(fs, "hostname") {
		t.Fatal("hostname should be marked explicit when supplied")
	}
}

func TestSetHostnameInvokesUpstreamSet(t *testing.T) {
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args.txt")
	cliPath := filepath.Join(dir, "fake-tailscale")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$TMPDIR/args.txt\"\n"
	if err := os.WriteFile(cliPath, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)
	if err := setHostname(cliPath, "/tmp/test.sock", "altare-2"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "--socket=/tmp/test.sock\nset\n--hostname=altare-2\n"
	if strings.ReplaceAll(string(got), "\r\n", "\n") != want {
		t.Fatalf("upstream args = %q, want %q", got, want)
	}
}

func TestSetOperatorInvokesUpstreamSet(t *testing.T) {
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args.txt")
	cliPath := filepath.Join(dir, "fake-tailscale")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$TMPDIR/args.txt\"\n"
	if err := os.WriteFile(cliPath, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)
	if err := setOperator(cliPath, "/tmp/test.sock", "nobody"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "--socket=/tmp/test.sock\nset\n--operator=nobody\n"
	if strings.ReplaceAll(string(got), "\r\n", "\n") != want {
		t.Fatalf("upstream args = %q, want %q", got, want)
	}
}

func TestParseDoctorArgsCustomStateDir(t *testing.T) {
	t.Setenv("PORTABLE_TS_STATE_DIR", "")
	t.Setenv("PORTABLE_TS_SOCKET", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	stateDir := filepath.Join(t.TempDir(), "altare-state")
	gotState, gotSocket, err := parseDoctorArgs([]string{"--state-dir", stateDir})
	if err != nil {
		t.Fatal(err)
	}
	if gotState != stateDir {
		t.Fatalf("state dir = %q, want %q", gotState, stateDir)
	}
	if want := filepath.Join(stateDir, "tailscaled.sock"); gotSocket != want {
		t.Fatalf("socket = %q, want %q", gotSocket, want)
	}
}

func TestParseDoctorArgsExplicitSocket(t *testing.T) {
	t.Setenv("PORTABLE_TS_STATE_DIR", "")
	t.Setenv("PORTABLE_TS_SOCKET", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	stateDir := filepath.Join(t.TempDir(), "state")
	socket := filepath.Join(t.TempDir(), "custom.sock")
	gotState, gotSocket, err := parseDoctorArgs([]string{"--state-dir=" + stateDir, "--socket=" + socket})
	if err != nil {
		t.Fatal(err)
	}
	if gotState != stateDir || gotSocket != socket {
		t.Fatalf("got state=%q socket=%q, want state=%q socket=%q", gotState, gotSocket, stateDir, socket)
	}
}

func TestParseDoctorArgsUsesEnvironment(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "env-state")
	socket := filepath.Join(t.TempDir(), "env.sock")
	t.Setenv("PORTABLE_TS_STATE_DIR", stateDir)
	t.Setenv("PORTABLE_TS_SOCKET", socket)
	gotState, gotSocket, err := parseDoctorArgs(nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotState != stateDir || gotSocket != socket {
		t.Fatalf("got state=%q socket=%q, want state=%q socket=%q", gotState, gotSocket, stateDir, socket)
	}
}

func TestUDPBufferLimitWarning(t *testing.T) {
	if got := udpBufferLimitWarning(7*1024*1024, 7*1024*1024); got != "" {
		t.Fatalf("warning with sufficient limits = %q, want empty", got)
	}
	got := udpBufferLimitWarning(212992, 212992)
	if !strings.Contains(got, "below Tailscale's 7 MiB request") || !strings.Contains(got, "rmem_max=212992") || !strings.Contains(got, "wmem_max=212992") {
		t.Fatalf("unexpected constrained-buffer warning: %q", got)
	}
}

func TestPersistentStatePathIsVersionIndependent(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "node-state")
	statePath := persistentStatePath(stateDir)
	if want := filepath.Join(stateDir, "tailscaled.state"); statePath != want {
		t.Fatalf("persistentStatePath() = %q, want %q", statePath, want)
	}
	oldBinaryDir := embeddedBinaryDir(stateDir, "1.106.5", "amd64")
	newBinaryDir := embeddedBinaryDir(stateDir, "1.106.6", "amd64")
	if oldBinaryDir == newBinaryDir {
		t.Fatal("embedded binary directory must change with the upstream version")
	}
	if strings.HasPrefix(statePath, filepath.Join(stateDir, "bin")+string(os.PathSeparator)) {
		t.Fatalf("persistent state path must not be nested under versioned binaries: %q", statePath)
	}
}

func TestInstallEmbeddedWritesPrivateExecutableAndDigest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bin", "tailscaled")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte("portable-test-binary")
	if err := installEmbedded(path, payload); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("installed payload = %q, want %q", got, payload)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0700 {
		t.Fatalf("binary mode = %04o, want 0700", st.Mode().Perm())
	}
	sum := sha256.Sum256(payload)
	digest, err := os.ReadFile(path + ".sha256")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(digest)) != hex.EncodeToString(sum[:]) {
		t.Fatalf("digest = %q, want %x", digest, sum)
	}
	// A second install with the same digest must be idempotent.
	if err := installEmbedded(path, payload); err != nil {
		t.Fatal(err)
	}
}

func TestInstallEmbeddedRepairsSameSizeBinaryTampering(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tailscaled")
	original := []byte("trusted-binary")
	if err := installEmbedded(path, original); err != nil {
		t.Fatal(err)
	}
	// Preserve the valid sidecar, executable bit, and exact file size while
	// changing the actual bytes. Metadata-only checks must not accept this.
	tampered := []byte("trussed-binary")
	if len(tampered) != len(original) {
		t.Fatal("test payloads must have equal length")
	}
	if err := os.WriteFile(path, tampered, 0700); err != nil {
		t.Fatal(err)
	}
	if err := installEmbedded(path, original); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(original) {
		t.Fatalf("binary = %q, want restored trusted payload %q", got, original)
	}
}

func TestInstallEmbeddedReplacesSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tailscale")
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("attacker-controlled"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("trusted"))
	if err := os.WriteFile(path+".sha256", []byte(hex.EncodeToString(sum[:])+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installEmbedded(path, []byte("trusted")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("installed executable path remains a symlink")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "trusted" {
		t.Fatalf("binary = %q, want trusted", got)
	}
	linked, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(linked) != "attacker-controlled" {
		t.Fatalf("symlink target was unexpectedly modified: %q", linked)
	}
}

func TestInstallEmbeddedRepairsInvalidFileMetadata(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{name: "truncated", data: []byte("short"), mode: 0700},
		{name: "oversized", data: []byte("trusted-binary-with-extra"), mode: 0700},
		{name: "not-executable", data: []byte("trusted-binary"), mode: 0600},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tailscaled")
			original := []byte("trusted-binary")
			if err := installEmbedded(path, original); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, tt.data, tt.mode); err != nil {
				t.Fatal(err)
			}
			if err := installEmbedded(path, original); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(original) {
				t.Fatalf("binary = %q, want %q", got, original)
			}
		})
	}
}

func TestAtomicWriteFileInterruptedWritePreservesDestination(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tailscaled")
	if err := os.WriteFile(path, []byte("previous-good-binary"), 0700); err != nil {
		t.Fatal(err)
	}
	injected := errors.New("simulated interrupted write")
	err := atomicWriteFileWith(path, []byte("new-binary-payload"), 0700, func(w io.Writer, b []byte) (int, error) {
		n, writeErr := w.Write(b[:3])
		if writeErr != nil {
			return n, writeErr
		}
		return n, injected
	})
	if !errors.Is(err, injected) {
		t.Fatalf("atomicWriteFileWith error = %v, want injected failure", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "previous-good-binary" {
		t.Fatalf("destination changed after interrupted write: %q", got)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("temporary file leaked after interrupted write: %v", entries)
	}
}

func TestInstallEmbeddedConcurrentExtraction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tailscaled")
	payload := []byte("concurrent-trusted-payload")
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- installEmbedded(path, payload)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	sum := sha256.Sum256(payload)
	if !embeddedBinaryMatches(path, int64(len(payload)), hex.EncodeToString(sum[:])) {
		t.Fatal("concurrent extraction left an invalid binary or digest")
	}
}

func TestInstallEmbeddedRepairsCorruptDigest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tailscale")
	if err := installEmbedded(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".sha256", []byte("corrupt\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installEmbedded(path, []byte("replacement")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "replacement" {
		t.Fatalf("binary = %q, want replacement", got)
	}
}

func TestWaitForSocketReturnsWhenUnixSocketAppears(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tailscaled.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	if err := waitForSocket(context.Background(), path, done, time.Second); err != nil {
		t.Fatalf("waitForSocket() error = %v", err)
	}
}

func TestWaitForSocketReportsEarlyDaemonExit(t *testing.T) {
	done := make(chan error, 1)
	done <- errors.New("daemon crashed")
	err := waitForSocket(context.Background(), filepath.Join(t.TempDir(), "missing.sock"), done, time.Second)
	if err == nil || !strings.Contains(err.Error(), "exited before LocalAPI socket opened") {
		t.Fatalf("waitForSocket() error = %v, want early-exit error", err)
	}
}

func TestWaitForSocketHonorsTimeout(t *testing.T) {
	done := make(chan error)
	err := waitForSocket(context.Background(), filepath.Join(t.TempDir(), "missing.sock"), done, 20*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out waiting for LocalAPI socket") {
		t.Fatalf("waitForSocket() error = %v, want timeout", err)
	}
}

func TestInitialUpArgsIncludesConfiguredOperator(t *testing.T) {
	c := runtimeConfig{
		hostname:    "portable-test",
		socketPath:  "/run/portable-ts/tailscaled.sock",
		loginServer: "https://control.example.test",
	}
	got := initialUpArgs(c, "nobody", true)
	want := []string{
		"--socket=/run/portable-ts/tailscaled.sock",
		"up",
		"--hostname=portable-test",
		"--login-server=https://control.example.test",
		"--operator=nobody",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("initialUpArgs() = %#v, want %#v", got, want)
	}
}

func TestReadOperatorUser(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "fake-tailscale")
	script := `#!/bin/sh
if [ "$2" = "get" ] && [ "$3" = "operator" ]; then
  printf 'nobody\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(cli, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	got, err := readOperatorUser(cli, "/tmp/test.sock")
	if err != nil {
		t.Fatal(err)
	}
	if got != "nobody" {
		t.Fatalf("readOperatorUser() = %q, want nobody", got)
	}
}

func TestInitialUpSkipsOperatorInSingleUserProfile(t *testing.T) {
	oldProfile := buildProfile
	buildProfile = "single-user"
	defer func() { buildProfile = oldProfile }()

	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args.txt")
	cli := filepath.Join(dir, "fake-tailscale")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$TMPDIR/args.txt\"\n"
	if err := os.WriteFile(cli, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)
	c := runtimeConfig{
		hostname:        "portable-test",
		socketPath:      filepath.Join(dir, "tailscaled.sock"),
		operatorUser:    "nobody",
		operatorUserSet: true,
	}
	if err := initialUp(context.Background(), cli, c); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "--operator=") {
		t.Fatalf("single-user profile passed peercred-only operator flag: %q", got)
	}
}

func TestInitialUpUsesConfiguredOperatorInPeercredProfile(t *testing.T) {
	oldProfile := buildProfile
	buildProfile = "peercred"
	defer func() { buildProfile = oldProfile }()

	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args.txt")
	cli := filepath.Join(dir, "fake-tailscale")
	script := `#!/bin/sh
if [ "$2" = "get" ] && [ "$3" = "operator" ]; then
  printf 'nobody\n'
  exit 0
fi
printf '%s\n' "$@" > "$TMPDIR/args.txt"
`
	if err := os.WriteFile(cli, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)
	c := runtimeConfig{
		hostname:        "portable-test",
		socketPath:      filepath.Join(dir, "tailscaled.sock"),
		operatorUser:    "nobody",
		operatorUserSet: true,
	}
	if err := initialUp(context.Background(), cli, c); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "--operator=nobody") {
		t.Fatalf("initialUp args = %q, want explicit operator preservation", got)
	}
}

func TestInitialUpUsesPersistedOperatorFallback(t *testing.T) {
	oldProfile := buildProfile
	buildProfile = "peercred"
	defer func() { buildProfile = oldProfile }()

	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args.txt")
	cli := filepath.Join(dir, "fake-tailscale")
	script := `#!/bin/sh
if [ "$2" = "get" ] && [ "$3" = "operator" ]; then
  printf 'nobody\n'
  exit 0
fi
printf '%s\n' "$@" > "$TMPDIR/args.txt"
`
	if err := os.WriteFile(cli, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)
	c := runtimeConfig{
		hostname:   "portable-test",
		socketPath: filepath.Join(dir, "tailscaled.sock"),
	}
	if err := initialUp(context.Background(), cli, c); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "--operator=nobody") {
		t.Fatalf("initialUp args = %q, want operator from existing LocalAPI prefs", got)
	}
}

func TestInitialUpUsesPrivateTemporaryAuthKeyFileAndCleansIt(t *testing.T) {
	dir := t.TempDir()
	observed := filepath.Join(dir, "observed.txt")
	cli := filepath.Join(dir, "fake-tailscale")
	script := `#!/bin/sh
for arg in "$@"; do
  case "$arg" in
    --auth-key=file:*)
      keyfile="${arg#--auth-key=file:}"
      printf '%s\n' "$keyfile" > "$TMPDIR/observed.txt"
      cat "$keyfile" >> "$TMPDIR/observed.txt"
      printf '\n' >> "$TMPDIR/observed.txt"
      stat -c '%a' "$keyfile" >> "$TMPDIR/observed.txt"
      ;;
  esac
done
`
	if err := os.WriteFile(cli, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)
	c := runtimeConfig{
		hostname:   "portable-test",
		socketPath: filepath.Join(dir, "tailscaled.sock"),
		authKey:    "tskey-auth-test-secret",
	}
	if err := initialUp(context.Background(), cli, c); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(observed)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 || lines[1] != c.authKey || lines[2] != "600" {
		t.Fatalf("auth-key handling output = %q, want key content and mode 600", data)
	}
	if _, err := os.Stat(lines[0]); !os.IsNotExist(err) {
		t.Fatalf("temporary auth-key file still exists (stat err=%v)", err)
	}
}

func TestInitialUpStopsChildOnContextCancellationAndCleansAuthKey(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	keyPathFile := filepath.Join(dir, "key-path")
	cli := filepath.Join(dir, "fake-tailscale")
	script := `#!/bin/sh
for arg in "$@"; do
  case "$arg" in
    --auth-key=file:*)
      keyfile="${arg#--auth-key=file:}"
      printf '%s\n' "$keyfile" > "$TMPDIR/key-path"
      ;;
  esac
done
: > "$TMPDIR/started"
exec sleep 30
`
	if err := os.WriteFile(cli, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)

	c := runtimeConfig{
		hostname:   "portable-cancel-test",
		socketPath: filepath.Join(dir, "tailscaled.sock"),
		authKey:    "tskey-auth-cancel-test",
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- initialUp(ctx, cli, c) }()

	deadline := time.After(2 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("fake tailscale CLI did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}

	keyPathBytes, err := os.ReadFile(keyPathFile)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := strings.TrimSpace(string(keyPathBytes))
	keyInfo, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("temporary auth key should exist while CLI is running: %v", err)
	}
	if got := keyInfo.Mode().Perm(); got != 0600 {
		t.Fatalf("temporary auth-key mode = %04o, want 0600", got)
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("initialUp error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("initialUp did not stop the child CLI promptly after cancellation")
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("temporary auth-key file remains after cancellation (stat err=%v)", err)
	}
}

func TestParsePeerAPIDNSResolvers(t *testing.T) {
	got, err := parsePeerAPIDNSResolvers("1.1.1.1, 2606:4700:4700::1111")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1.1.1.1", "2606:4700:4700::1111"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Errorf("resolver %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestParsePeerAPIDNSResolversRejectsUnsafeOrAmbiguousValues(t *testing.T) {
	for _, value := range []string{"resolver.example", "1.1.1.1:53", "0.0.0.0", "224.0.0.1", "1.1.1.1,1.1.1.1", "1.1.1.1,,,,1.0.0.1", "fe80::1%eth0", "100.100.100.100", "fd7a:115c:a1e0::53"} {
		t.Run(value, func(t *testing.T) {
			if got, err := parsePeerAPIDNSResolvers(value); err == nil || got != nil {
				t.Fatalf("got %v, err %v; want validation error", got, err)
			}
		})
	}
}

func TestParsePeerAPIDNSResolversEmptyDisablesFeature(t *testing.T) {
	got, err := parsePeerAPIDNSResolvers("  ")
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, err %v; want disabled", got, err)
	}
}
