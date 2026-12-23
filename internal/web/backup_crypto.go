package web

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"
)

// Encrypted backups use a fresh salt and nonce and AES-256-GCM. The passphrase
// is stretched with PBKDF2-HMAC-SHA256 before it becomes the key.
const (
	backupEncMagic      = "MONGOSCOOP-BACKUP-1\n"
	backupEncIterations = 210000
	backupEncSaltSize   = 16
)

func deriveBackupKey(passphrase string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, passphrase, salt, backupEncIterations, 32)
}

func encryptBackup(plain []byte, passphrase string) ([]byte, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, errors.New("enter a passphrase for the encrypted backup")
	}
	salt := make([]byte, backupEncSaltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key, err := deriveBackupKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ciphertext := gcm.Seal(nil, nonce, plain, []byte(backupEncMagic))
	out := make([]byte, 0, len(backupEncMagic)+len(salt)+len(nonce)+len(ciphertext))
	out = append(out, backupEncMagic...)
	out = append(out, salt...)
	out = append(out, nonce...)
	out = append(out, ciphertext...)
	return out, nil
}

func decryptBackup(data []byte, passphrase string) ([]byte, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, errors.New("enter the passphrase for this encrypted backup")
	}
	if !strings.HasPrefix(string(data), backupEncMagic) {
		return nil, errors.New("this is not an encrypted mongoscoop backup")
	}
	body := data[len(backupEncMagic):]
	if len(body) < backupEncSaltSize+12+16 {
		return nil, errors.New("the encrypted backup is damaged")
	}
	salt := body[:backupEncSaltSize]
	key, err := deriveBackupKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonceSize := gcm.NonceSize()
	if len(body) < backupEncSaltSize+nonceSize {
		return nil, errors.New("the encrypted backup is damaged")
	}
	nonce := body[backupEncSaltSize : backupEncSaltSize+nonceSize]
	ciphertext := body[backupEncSaltSize+nonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, []byte(backupEncMagic))
	if err != nil {
		return nil, errors.New("the passphrase is wrong or the encrypted backup is damaged")
	}
	return plain, nil
}
