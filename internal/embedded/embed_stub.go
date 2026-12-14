//go:build !portable_embed

package embedded

import "errors"

func Binaries() ([]byte, []byte, error) {
	return nil, nil, errors.New("embedded Tailscale binaries unavailable; build with -tags portable_embed using scripts/build-linux.sh")
}
