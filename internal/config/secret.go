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

package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// keyName is the file that holds the key for the saved data source passwords.
// It sits beside the config, with the same owner and the same private mode.
const keyName = "secret.key"

// sealedPrefix marks a value this package encrypted. A value without it is
// either empty or came from a release before encryption existed.
const sealedPrefix = "v1:"

// keySize is the length of the key, in bytes, for AES-256.
const keySize = 32

// keyFileFor finds the key that belongs to a config file. A config restored from
// the backups folder is still read with the key beside the live config, so a
// backup opens its own passwords.
func keyFileFor(configPath string) string {
	dir := filepath.Dir(configPath)
	here := filepath.Join(dir, keyName)
	if fileExists(here) {
		return here
	}
	up := filepath.Join(filepath.Dir(dir), keyName)
	if fileExists(up) {
		return up
	}
	return here
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// loadKey reads the key, and makes one the first time a password is saved. A
// new key is 32 random bytes in a file only this account can read.
func loadKey(configPath string) ([]byte, error) {
	path := keyFileFor(configPath)
	data, err := os.ReadFile(path)
	if err == nil {
		if len(data) == keySize {
			// A key that root wrote before this rule existed belongs to root,
			// and the service cannot read it: give it back to the config owner.
			_ = handOver(path, ownerOf(configPath))
			return data, nil
		}
		return nil, fmt.Errorf("%s does not hold a valid key; remove it to start again (the saved data source passwords must then be typed again)", path)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}

	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("cannot make a key: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, fmt.Errorf("cannot write %s: %w", path, err)
	}
	_ = os.Chmod(path, 0o600)
	// `sudo mongoscoop passwd` makes the key as root. Hand it to the account
	// that owns the config, or the service cannot read it and every saved
	// password is lost to it.
	if err := handOver(path, ownerOf(configPath)); err != nil {
		return nil, fmt.Errorf("cannot give %s to the account that owns the config: %w", path, err)
	}
	return key, nil
}

// CopyKeyTo writes a copy of the key into dir, so a folder of config copies
// opens its own passwords on another server. A config with no sealed password
// has no key, and then there is nothing to copy.
func CopyKeyTo(configPath, dir string) (string, error) {
	source := keyFileFor(configPath)
	data, err := os.ReadFile(source)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("cannot read %s: %w", source, err)
	}
	if len(data) != keySize {
		return "", fmt.Errorf("%s does not hold a valid key", source)
	}
	target := filepath.Join(dir, keyName)
	if err := os.WriteFile(target, data, 0o600); err != nil {
		return "", fmt.Errorf("cannot write %s: %w", target, err)
	}
	_ = os.Chmod(target, 0o600)
	if err := handOver(target, ownerOf(configPath)); err != nil {
		return "", fmt.Errorf("cannot give %s to the account that owns the config: %w", target, err)
	}
	return target, nil
}

// seal encrypts one value: a fresh nonce, then AES-GCM, then base64. The result
// carries its own marker, so a value sealed by a later version is never read as
// plain text.
func seal(key []byte, plain string) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(sealed), nil
}

// open undoes seal. A value this package did not write is returned as it is.
func open(key []byte, sealed string) (string, error) {
	if !strings.HasPrefix(sealed, sealedPrefix) {
		return sealed, nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(sealed, sealedPrefix))
	if err != nil {
		return "", fmt.Errorf("the saved password is not readable: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("the saved password is not readable")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", errors.New("the saved password does not open with " + keyName + "; the key file does not match this config")
	}
	return string(plain), nil
}

// unseal reads the saved passwords of every data source into the fields the rest
// of the program uses. A file that holds no sealed value needs no key.
func (c *Config) unseal() error {
	var key []byte
	var err error
	for i := range c.Connections {
		conn := &c.Connections[i]
		if conn.PasswordEnc == "" && conn.URIEnc == "" && conn.SSHPasswordEnc == "" && conn.SSHPassphraseEnc == "" {
			continue
		}
		if key == nil {
			if key, err = loadKey(c.path); err != nil {
				return err
			}
		}
		if conn.PasswordEnc != "" {
			if conn.Password, err = open(key, conn.PasswordEnc); err != nil {
				return err
			}
		}
		if conn.URIEnc != "" {
			if conn.URIString, err = open(key, conn.URIEnc); err != nil {
				return err
			}
		}
		if conn.SSHPasswordEnc != "" {
			if conn.SSHPassword, err = open(key, conn.SSHPasswordEnc); err != nil {
				return err
			}
		}
		if conn.SSHPassphraseEnc != "" {
			if conn.SSHPassphrase, err = open(key, conn.SSHPassphraseEnc); err != nil {
				return err
			}
		}
	}
	if c.AuditWebhookURLEnc != "" {
		if key == nil {
			if key, err = loadKey(c.path); err != nil {
				return err
			}
		}
		if c.AuditWebhookURL, err = open(key, c.AuditWebhookURLEnc); err != nil {
			return err
		}
	}
	if c.AuditWebhookSecretEnc != "" {
		if key == nil {
			if key, err = loadKey(c.path); err != nil {
				return err
			}
		}
		if c.AuditWebhookSecret, err = open(key, c.AuditWebhookSecretEnc); err != nil {
			return err
		}
	}
	return nil
}

// sealFields fills the sealed fields of a copy of the config and blanks the
// plain ones, so the file on disk holds no password in clear text. The config
// in memory keeps its plain values: the copy is what is written.
func (c *Config) sealFields() error {
	var key []byte
	var err error
	for i := range c.Connections {
		conn := &c.Connections[i]
		if conn.Password == "" && conn.URIString == "" && conn.SSHPassword == "" && conn.SSHPassphrase == "" {
			continue
		}
		if key == nil {
			if key, err = loadKey(c.path); err != nil {
				return err
			}
		}
		if conn.Password != "" {
			if conn.PasswordEnc, err = seal(key, conn.Password); err != nil {
				return err
			}
			conn.Password = ""
		}
		if conn.URIString != "" {
			if conn.URIEnc, err = seal(key, conn.URIString); err != nil {
				return err
			}
			conn.URIString = ""
		}
		if conn.SSHPassword != "" {
			if conn.SSHPasswordEnc, err = seal(key, conn.SSHPassword); err != nil {
				return err
			}
			conn.SSHPassword = ""
		}
		if conn.SSHPassphrase != "" {
			if conn.SSHPassphraseEnc, err = seal(key, conn.SSHPassphrase); err != nil {
				return err
			}
			conn.SSHPassphrase = ""
		}
	}
	if c.AuditWebhookURL != "" {
		if key == nil {
			if key, err = loadKey(c.path); err != nil {
				return err
			}
		}
		if c.AuditWebhookURLEnc, err = seal(key, c.AuditWebhookURL); err != nil {
			return err
		}
		c.AuditWebhookURL = ""
	}
	if c.AuditWebhookSecret != "" {
		if key == nil {
			if key, err = loadKey(c.path); err != nil {
				return err
			}
		}
		if c.AuditWebhookSecretEnc, err = seal(key, c.AuditWebhookSecret); err != nil {
			return err
		}
		c.AuditWebhookSecret = ""
	}
	return nil
}
