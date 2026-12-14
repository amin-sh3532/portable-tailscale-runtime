package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARGS_PATH\"\n"
	if err := os.WriteFile(cliPath, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARGS_PATH", argsPath)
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
