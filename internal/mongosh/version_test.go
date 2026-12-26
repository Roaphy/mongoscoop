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

package mongosh

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestRequireVersionForSSH(t *testing.T) {
	t.Setenv("FAKE_MONGOSH", "1")
	t.Setenv("FAKE_MONGOSH_VERSION", "1.1.8")
	if err := RequireVersion(context.Background(), os.Args[0], MinSSHVersion); err != nil {
		t.Fatalf("1.1.8 was refused: %v", err)
	}
	t.Setenv("FAKE_MONGOSH_VERSION", "2.14.3")
	if err := RequireVersion(context.Background(), os.Args[0], MinSSHVersion); err != nil {
		t.Fatalf("2.14.3 was refused: %v", err)
	}
	t.Setenv("FAKE_MONGOSH_VERSION", "1.1.7")
	err := RequireVersion(context.Background(), os.Args[0], MinSSHVersion)
	if err == nil {
		t.Fatal("1.1.7 was accepted for SSH")
	}
	if !strings.Contains(err.Error(), "1.1.8") || !strings.Contains(err.Error(), "1.1.7") {
		t.Fatalf("old version error is not clear: %v", err)
	}
	t.Setenv("FAKE_MONGOSH_VERSION", "1.0.9")
	if err := RequireVersion(context.Background(), os.Args[0], MinSSHVersion); err == nil {
		t.Fatal("1.0.9 was accepted for SSH")
	}
}

func TestRedactHidesProxySecrets(t *testing.T) {
	line := "MongoNetworkError: connect mongodb://reader:dbpass@db.example.test:27017/sales?proxyHost=127.0.0.1&proxyPort=41234&proxyUsername=mcs-user&proxyPassword=mcs-secret failed"
	got := Redact(line)
	for _, secret := range []string{"dbpass", "mcs-user", "mcs-secret", "41234"} {
		if strings.Contains(got, secret) {
			t.Errorf("redacted line still holds %q: %s", secret, got)
		}
	}
	if !strings.Contains(got, "db.example.test:27017") {
		t.Errorf("redacted line lost the server label: %s", got)
	}
}
