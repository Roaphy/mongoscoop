// Package connect prepares the connection string for one operation. A direct
// data source uses its saved URI unchanged. An SSH data source opens a fresh
// loopback-only SOCKS5 tunnel through the jump host and adds the proxy options
// to the URI, so every operation uses the tunnel and a direct fallback is
// impossible.
package connect

import (
	"context"

	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
	"github.com/Roaphy/mongoscoop/internal/sshtunnel"
)

// MongoURI returns the URI mongosh must use for one operation and a function
// that closes the tunnel. The caller must call the close function on every
// exit path after a nil error.
func MongoURI(ctx context.Context, conn config.Connection, bin string) (string, func(), error) {
	base, err := conn.URI()
	if err != nil {
		return "", nil, err
	}
	if !conn.SSHEnabled() {
		return base, func() {}, nil
	}
	if err := mongosh.RequireVersion(ctx, bin, mongosh.MinSSHVersion); err != nil {
		return "", nil, err
	}
	tunnel, err := sshtunnel.Dial(ctx, conn.SSHConfig())
	if err != nil {
		return "", nil, err
	}
	proxied, err := tunnel.ApplyToURI(base)
	if err != nil {
		tunnel.Close()
		return "", nil, err
	}
	return proxied, tunnel.Close, nil
}
