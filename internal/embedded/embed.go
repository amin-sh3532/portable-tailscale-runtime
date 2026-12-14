//go:build portable_embed

package embedded

import _ "embed"

//go:embed assets/tailscaled
var tailscaled []byte

//go:embed assets/tailscale
var tailscale []byte

func Binaries() ([]byte, []byte, error) { return tailscaled, tailscale, nil }
