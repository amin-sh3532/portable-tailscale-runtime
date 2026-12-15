//go:build portable_embed

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/amin-sh3532/portable-tailscale-runtime/internal/embedded"
)

func TestEmbeddedBinaryIntegrityAcrossArchitectures(t *testing.T) {
	daemon, cli, err := embedded.Binaries()
	if err != nil {
		t.Fatal(err)
	}
	if len(daemon) == 0 || len(cli) == 0 {
		t.Fatal("expected both embedded Tailscale binaries")
	}
	artifacts := []struct {
		name string
		data []byte
	}{{name: "tailscaled", data: daemon}, {name: "tailscale", data: cli}}

	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			dir := embeddedBinaryDir(t.TempDir(), upstreamVersion, arch)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			for _, artifact := range artifacts {
				t.Run(artifact.name, func(t *testing.T) {
					path := filepath.Join(dir, artifact.name)
					sum := sha256.Sum256(artifact.data)
					want := hex.EncodeToString(sum[:])
					if err := installEmbedded(path, artifact.data); err != nil {
						t.Fatal(err)
					}
					if !embeddedBinaryMatches(path, int64(len(artifact.data)), want) {
						t.Fatal("freshly installed embedded binary did not verify")
					}
					f, err := os.OpenFile(path, os.O_WRONLY, 0)
					if err != nil {
						t.Fatal(err)
					}
					bad := []byte{artifact.data[0] ^ 0xff}
					if _, err := f.WriteAt(bad, 0); err != nil {
						f.Close()
						t.Fatal(err)
					}
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
					if embeddedBinaryMatches(path, int64(len(artifact.data)), want) {
						t.Fatal("same-size modified embedded binary was accepted")
					}
					if err := installEmbedded(path, artifact.data); err != nil {
						t.Fatal(err)
					}
					if !embeddedBinaryMatches(path, int64(len(artifact.data)), want) {
						t.Fatal("modified embedded binary was not repaired")
					}
				})
			}
		})
	}
}
