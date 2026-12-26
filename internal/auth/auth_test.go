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

package auth

import (
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
)

// Known PBKDF2-HMAC-SHA256 vectors (P="password", S="salt"), so a mistake in
// the loop cannot pass by hashing the same value on both sides.
func TestPBKDF2KnownVectors(t *testing.T) {
	cases := []struct {
		iterations int
		want       string
	}{
		{1, "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"},
		{2, "ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43"},
		{4096, "c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a"},
	}
	for _, c := range cases {
		got := hex.EncodeToString(pbkdf2SHA256([]byte("password"), []byte("salt"), c.iterations, 32))
		if got != c.want {
			t.Errorf("pbkdf2(%d) = %s, want %s", c.iterations, got, c.want)
		}
	}
}

func TestHashAndVerify(t *testing.T) {
	const password = "correct horse battery staple 9"
	hash, err := Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	if hash == password {
		t.Fatal("the hash is the password")
	}
	if !strings.HasPrefix(hash, Scheme+"$"+strconv.Itoa(Iterations)+"$") {
		t.Fatalf("hash = %q", hash)
	}
	if !Verify(hash, password) {
		t.Error("the password does not verify against its own hash")
	}
	if Verify(hash, password+"x") {
		t.Error("a wrong password verified")
	}
}

func TestHashUsesAFreshSalt(t *testing.T) {
	first, err := Hash("long-enough-password")
	if err != nil {
		t.Fatal(err)
	}
	second, err := Hash("long-enough-password")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Error("two hashes of the same password are identical, so the salt is fixed")
	}
}

func TestVerifyRejectsMalformedHashes(t *testing.T) {
	for _, encoded := range []string{
		"",
		"plain-text",
		"pbkdf2-sha256$210000$not-base64$not-base64",
		"pbkdf2-sha256$0$AAAA$AAAA",
		"pbkdf2-sha256$999999999$AAAA$AAAA",
		"md5$210000$AAAA$AAAA",
	} {
		if Verify(encoded, "long-enough-password") {
			t.Errorf("Verify(%q) accepted a malformed hash", encoded)
		}
	}
}

func TestCheckRequiresTwelveCharactersAndTwoKinds(t *testing.T) {
	refused := []string{"short", "onlyletters", "1234567890", "!!!!!!!!", "long enough", "letters9", "Sales-2026"}
	for _, password := range refused {
		if err := Check(password); err == nil {
			t.Errorf("Check(%q) accepted a weak password", password)
		}
	}
	allowed := []string{"long enough!", "letters9pass", "Sales-2026-ok", "pässwörd1-long"}
	for _, password := range allowed {
		if err := Check(password); err != nil {
			t.Errorf("Check(%q) refused a good password: %v", password, err)
		}
	}
}

// The longest allowed password passes, and one character more is refused so one
// request cannot make the server hash a huge string.
func TestCheckPasswordLengthBoundary(t *testing.T) {
	longest := strings.Repeat("a", MaxPasswordLength-1) + "1"
	if err := Check(longest); err != nil {
		t.Errorf("a %d-character password was refused: %v", len(longest), err)
	}
	tooLong := strings.Repeat("a", MaxPasswordLength) + "1"
	if err := Check(tooLong); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("a %d-character password = %v, want a refusal", len(tooLong), err)
	}
}
