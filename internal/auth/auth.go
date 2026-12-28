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

// Package auth turns the login password into a salted hash and checks a typed
// password against it, so neither the config nor the service unit has to keep
// the password itself.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// Scheme names the hash format written to config.json.
	Scheme = "pbkdf2-sha256"

	// Iterations is the PBKDF2 work factor. The check runs on sign-in only, so
	// the cost is paid once per sign-in, not on every request.
	Iterations = 210000

	// minIterations and maxIterations are the work factors Verify accepts, so
	// an old hash still works after Iterations is raised. Tests use the minimum
	// to keep password fixtures cheap.
	minIterations = 1000
	maxIterations = 2000000

	SaltBytes = 16
	KeyBytes  = 32

	// MinPasswordLength is the one rule `mongoscoop passwd` enforces. Twelve is
	// the OWASP ASVS rule for a password an administrator hands out.
	MinPasswordLength = 12

	// MaxPasswordLength stops one request from hashing a huge string. No person
	// types more than this.
	MaxPasswordLength = 1024
)

// Hash returns a self-describing hash: pbkdf2-sha256$<iterations>$<salt>$<key>,
// with the salt and key base64 (unpadded). A fresh salt is used every time.
func Hash(password string) (string, error) {
	return HashWithIterations(password, Iterations)
}

// HashWithIterations is Hash with an explicit work factor. Hash writes the
// production Iterations value; tests use a smaller one to keep password
// fixtures fast while still checking a real PBKDF2 hash.
func HashWithIterations(password string, iterations int) (string, error) {
	if err := Check(password); err != nil {
		return "", err
	}
	if iterations < minIterations || iterations > maxIterations {
		return "", errors.New("the work factor is out of range")
	}
	salt := make([]byte, SaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("cannot read random bytes: %w", err)
	}
	key := pbkdf2SHA256([]byte(password), salt, iterations, KeyBytes)
	return strings.Join([]string{
		Scheme,
		strconv.Itoa(iterations),
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	}, "$"), nil
}

// Verify reports whether password matches the stored hash. A malformed or
// unrecognised hash is never a match; the comparison itself is constant time.
func Verify(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != Scheme {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < minIterations || iterations > maxIterations {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) < 16 {
		return false
	}
	got := pbkdf2SHA256([]byte(password), salt, iterations, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash is a real hash of a fixed phrase, kept so a sign-in for a name that
// does not exist can spend the same time as one for a name that does. The value
// is precomputed so starting a process does not spend a PBKDF2 run; the test
// binary starts once for each fake mongosh call, where that cost would add up.
// The value is not a secret and never matches a typed password.
var dummyHash = "pbkdf2-sha256$210000$nQ9cHz5qS3yNLh8KW2x9jg$1ufRcKsyB4jaSI8WTZ2tPVOise/G9GrQm6VW9ZlwtXM"

// DummyVerify spends the work of one failed check and always says no. The
// sign-in calls it for an unknown account, so the answer time does not tell a
// stranger which account names exist.
func DummyVerify(password string) bool {
	if dummyHash == "" {
		return false
	}
	return Verify(dummyHash, password)
}

// Check is the password rule: long enough that hashing it is worth anything, and
// mixed enough that one plain word does not pass.
func Check(password string) error {
	count := utf8.RuneCountInString(password)
	if count < MinPasswordLength {
		return fmt.Errorf("the password must be at least %d characters", MinPasswordLength)
	}
	if count > MaxPasswordLength {
		return fmt.Errorf("the password must be at most %d characters", MaxPasswordLength)
	}
	letter, other := false, false
	for _, r := range password {
		switch {
		case unicode.IsLetter(r):
			letter = true
		case unicode.IsDigit(r), strings.ContainsRune("!@#$%^&*()-_=+[]{};:'\",.<>/?\\|`~", r):
			other = true
		}
	}
	if !letter || !other {
		return errors.New("the password needs a letter and a digit or a symbol")
	}
	return nil
}

// pbkdf2SHA256 is PBKDF2 (RFC 8018) with HMAC-SHA256. The standard library has
// no implementation in the Go version this project builds with, and the loop
// is short enough to state plainly.
func pbkdf2SHA256(password, salt []byte, iterations, keyLen int) []byte {
	mac := hmac.New(sha256.New, password)
	hashLen := mac.Size()
	blocks := (keyLen + hashLen - 1) / hashLen
	out := make([]byte, 0, blocks*hashLen)
	var counter [4]byte
	for block := 1; block <= blocks; block++ {
		mac.Reset()
		mac.Write(salt)
		counter[0] = byte(block >> 24)
		counter[1] = byte(block >> 16)
		counter[2] = byte(block >> 8)
		counter[3] = byte(block)
		mac.Write(counter[:])
		u := mac.Sum(nil)
		t := append([]byte(nil), u...)
		for i := 1; i < iterations; i++ {
			mac.Reset()
			mac.Write(u)
			u = mac.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}
