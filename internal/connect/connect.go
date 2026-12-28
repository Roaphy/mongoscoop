// Copyright 2026 Ahmed Habeeb
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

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
	if err2 := mongosh.RequireVersion(ctx, bin, mongosh.MinSSHVersion); err2 != nil {
		return "", nil, err2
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
