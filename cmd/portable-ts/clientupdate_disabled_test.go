//go:build ts_omit_clientupdate

package main

import (
	"testing"

	"tailscale.com/feature"
	"tailscale.com/feature/buildfeatures"
)

func TestPortableBuildDisablesClientUpdates(t *testing.T) {
	if buildfeatures.HasClientUpdate {
		t.Fatal("buildfeatures.HasClientUpdate = true; Portable updater must be omitted")
	}
	if feature.CanAutoUpdate() {
		t.Fatal("feature.CanAutoUpdate() = true; Portable must not advertise automatic updates")
	}
}
