package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"sync"
)

const wirePrefix = "rc1:"

var (
	// ErrEmptyKey is returned when a required encryption or signing key is empty.
	ErrEmptyKey = errors.New("crypt: encryption key is required")
	// ErrInvalidCiphertext is returned when a ciphertext does not match the rc1 wire format.
	ErrInvalidCiphertext = errors.New("crypt: invalid ciphertext format")
	// ErrDecryptFailed is returned when AES-256-GCM authentication or decryption fails.
	ErrDecryptFailed = errors.New("crypt: decryption failed")
)

// GenerateKey returns a cryptographically random 32-byte key encoded as 64 lowercase hex characters.
func GenerateKey() (string, error) {
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// IsEncrypted reports whether value carries the rc1 ciphertext prefix.
func IsEncrypted(value string) bool {
	return strings.HasPrefix(value, wirePrefix)
}

// Encrypt encrypts plaintext with AES-256-GCM using a key derived from key.
func Encrypt(plaintext, key string) (string, error) {
	if key == "" {
		return "", ErrEmptyKey
	}
	return EncryptBytes([]byte(plaintext), []byte(key))
}

// Decrypt decrypts an rc1 ciphertext using a key derived from key.
func Decrypt(ciphertext, key string) (string, error) {
	if key == "" {
		return "", ErrEmptyKey
	}
	plain, err := DecryptBytes(ciphertext, []byte(key))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// EncryptBytes encrypts plaintext bytes with AES-256-GCM using a 32-byte key derived from key.
func EncryptBytes(plaintext, key []byte) (string, error) {
	if len(key) == 0 {
		return "", ErrEmptyKey
	}
	return sealWithKey(plaintext, normalizeKey(key), nil)
}

// DecryptBytes decrypts an rc1 ciphertext using a 32-byte key derived from key.
func DecryptBytes(ciphertext string, key []byte) ([]byte, error) {
	if len(key) == 0 {
		return nil, ErrEmptyKey
	}
	return openWithKey(ciphertext, normalizeKey(key), nil)
}

// Sign computes a hex-encoded HMAC-SHA256 signature for message using key.
func Sign(message, key string) string {
	if key == "" {
		return ""
	}
	return signWithKey(message, normalizeKey([]byte(key)))
}

// Verify verifies a hex-encoded HMAC-SHA256 signature in constant time.
func Verify(message, signature, key string) bool {
	if key == "" || signature == "" {
		return false
	}
	expected := signWithKey(message, normalizeKey([]byte(key)))
	return subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) == 1
}

// Cipher provides thread-safe AES-256-GCM encryption, HMAC-SHA256 signing,
// key rotation, and purpose-isolated key derivation.
type Cipher struct {
	mu       sync.RWMutex
	primary  []byte
	previous [][]byte

	parent  *Cipher
	purpose string
}

// New creates a Cipher from a primary secret and optional previous secrets for decryption rotation.
func New(primaryKey string, previousKeys ...string) (*Cipher, error) {
	c := &Cipher{}
	if err := c.SetKeys(primaryKey, previousKeys...); err != nil {
		return nil, err
	}
	return c, nil
}

// NewEphemeral creates a Cipher backed by a fresh random in-memory 32-byte key.
func NewEphemeral() *Cipher {
	key := make([]byte, 32)
	_, _ = io.ReadFull(rand.Reader, key)
	return &Cipher{primary: key}
}

// SetKeys replaces the Cipher's primary and previous keys atomically.
func (c *Cipher) SetKeys(primaryKey string, previousKeys ...string) error {
	if c == nil {
		return ErrEmptyKey
	}
	if c.parent != nil {
		return c.parent.SetKeys(primaryKey, previousKeys...)
	}
	if strings.TrimSpace(primaryKey) == "" {
		return ErrEmptyKey
	}
	primary := normalizeKey([]byte(primaryKey))
	prev := make([][]byte, 0, len(previousKeys))
	for _, k := range previousKeys {
		if strings.TrimSpace(k) == "" {
			continue
		}
		prev = append(prev, normalizeKey([]byte(k)))
	}
	c.mu.Lock()
	c.primary = primary
	c.previous = prev
	c.mu.Unlock()
	return nil
}

// Derive returns a purpose-isolated Cipher derived from c.
// Ciphertexts produced by different purposes cannot decrypt each other,
// and key updates on the parent automatically apply to derived ciphers.
func (c *Cipher) Derive(purpose string) *Cipher {
	if c == nil || purpose == "" {
		return c
	}
	if c.parent != nil {
		return &Cipher{parent: c.parent, purpose: c.purpose + ":" + purpose}
	}
	return &Cipher{parent: c, purpose: purpose}
}

// DeriveKey returns an isolated 32-byte key derived from the current primary key for purpose
// (for example, auth.JWTAuth(kit.Crypt().DeriveKey("jwt"))).
func (c *Cipher) DeriveKey(purpose string) []byte {
	primary, _ := c.snapshotKeys()
	if len(primary) == 0 {
		return nil
	}
	if purpose == "" {
		return append([]byte(nil), primary...)
	}
	return deriveSubkey(primary, purpose)
}

// Encrypt encrypts plaintext with the current primary key.
func (c *Cipher) Encrypt(plaintext string) (string, error) {
	return c.EncryptWithAAD(plaintext, nil)
}

// Decrypt decrypts ciphertext using the primary key, falling back to previous keys.
func (c *Cipher) Decrypt(ciphertext string) (string, error) {
	return c.DecryptWithAAD(ciphertext, nil)
}

// EncryptWithAAD encrypts plaintext bound to optional additional authenticated data.
func (c *Cipher) EncryptWithAAD(plaintext string, aad []byte) (string, error) {
	return c.EncryptBytes([]byte(plaintext), aad)
}

// DecryptWithAAD decrypts ciphertext bound to optional additional authenticated data.
func (c *Cipher) DecryptWithAAD(ciphertext string, aad []byte) (string, error) {
	plain, err := c.DecryptBytes(ciphertext, aad)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// EncryptBytes encrypts plaintext bytes with optional AAD.
func (c *Cipher) EncryptBytes(plaintext []byte, aad ...[]byte) (string, error) {
	primary, _ := c.snapshotKeys()
	if len(primary) == 0 {
		return "", ErrEmptyKey
	}
	var authData []byte
	if len(aad) > 0 {
		authData = aad[0]
	}
	return sealWithKey(plaintext, primary, authData)
}

// DecryptBytes decrypts ciphertext into plaintext bytes with optional AAD.
func (c *Cipher) DecryptBytes(ciphertext string, aad ...[]byte) ([]byte, error) {
	primary, previous := c.snapshotKeys()
	if len(primary) == 0 {
		return nil, ErrEmptyKey
	}
	var authData []byte
	if len(aad) > 0 {
		authData = aad[0]
	}
	plain, err := openWithKey(ciphertext, primary, authData)
	if err == nil || errors.Is(err, ErrInvalidCiphertext) {
		return plain, err
	}
	for _, key := range previous {
		if p, prevErr := openWithKey(ciphertext, key, authData); prevErr == nil {
			return p, nil
		}
	}
	return nil, ErrDecryptFailed
}

// Sign computes a hex-encoded HMAC-SHA256 signature using the primary key.
func (c *Cipher) Sign(message string) string {
	primary, _ := c.snapshotKeys()
	if len(primary) == 0 {
		return ""
	}
	return signWithKey(message, primary)
}

// Verify verifies a hex-encoded HMAC-SHA256 signature against the primary and previous keys.
func (c *Cipher) Verify(message, signature string) bool {
	if signature == "" {
		return false
	}
	primary, previous := c.snapshotKeys()
	if len(primary) == 0 {
		return false
	}
	sigBytes := []byte(signature)
	matched := subtle.ConstantTimeCompare([]byte(signWithKey(message, primary)), sigBytes)
	for _, key := range previous {
		matched |= subtle.ConstantTimeCompare([]byte(signWithKey(message, key)), sigBytes)
	}
	return matched == 1
}

func (c *Cipher) snapshotKeys() ([]byte, [][]byte) {
	if c == nil {
		return nil, nil
	}
	if c.parent != nil {
		primary, previous := c.parent.snapshotKeys()
		if len(primary) == 0 {
			return nil, nil
		}
		derivedPrimary := deriveSubkey(primary, c.purpose)
		var derivedPrev [][]byte
		if len(previous) > 0 {
			derivedPrev = make([][]byte, len(previous))
			for i, key := range previous {
				derivedPrev[i] = deriveSubkey(key, c.purpose)
			}
		}
		return derivedPrimary, derivedPrev
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.primary) == 0 {
		return nil, nil
	}
	primary := append([]byte(nil), c.primary...)
	var previous [][]byte
	if len(c.previous) > 0 {
		previous = make([][]byte, len(c.previous))
		for i, k := range c.previous {
			previous[i] = append([]byte(nil), k...)
		}
	}
	return primary, previous
}

func normalizeKey(raw []byte) []byte {
	sum := sha256.Sum256(raw)
	return sum[:]
}

func deriveSubkey(root []byte, purpose string) []byte {
	h := sha256.New()
	h.Write([]byte("runa.crypt.derive:v1:"))
	h.Write([]byte(purpose))
	h.Write([]byte{0})
	h.Write(root)
	return h.Sum(nil)
}

func sealWithKey(plaintext, key, aad []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, aad)
	return wirePrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func openWithKey(ciphertext string, key, aad []byte) ([]byte, error) {
	if !strings.HasPrefix(ciphertext, wirePrefix) {
		return nil, ErrInvalidCiphertext
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(ciphertext, wirePrefix))
	if err != nil {
		return nil, ErrInvalidCiphertext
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
	if len(raw) < nonceSize+gcm.Overhead() {
		return nil, ErrInvalidCiphertext
	}
	plain, err := gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], aad)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	return plain, nil
}

func signWithKey(message string, key []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}
