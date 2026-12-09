package crypt

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duxweb/runa"
	"github.com/duxweb/runa/runtime"
)

func TestStatelessEncryptDecryptAndSign(t *testing.T) {
	key, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	if len(key) != 64 {
		t.Fatalf("expected 64-hex key, got len=%d", len(key))
	}

	cipher, err := Encrypt("hello-aula", key)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if !IsEncrypted(cipher) {
		t.Fatalf("expected rc1 prefix, got %q", cipher)
	}
	plain, err := Decrypt(cipher, key)
	if err != nil || plain != "hello-aula" {
		t.Fatalf("Decrypt = %q, %v", plain, err)
	}

	// Empty plaintext round-trips cleanly
	emptyCipher, err := Encrypt("", key)
	if err != nil {
		t.Fatalf("Encrypt empty: %v", err)
	}
	if got, err := Decrypt(emptyCipher, key); err != nil || got != "" {
		t.Fatalf("Decrypt empty = %q, %v", got, err)
	}

	// Tampered ciphertext rejected
	if _, err := Decrypt(cipher+"x", key); !errors.Is(err, ErrDecryptFailed) && !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("expected tamper error, got %v", err)
	}
	if _, err := Decrypt(cipher, "wrong-key"); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("expected ErrDecryptFailed, got %v", err)
	}

	// Sign & Verify
	sig := Sign("payload", key)
	if !Verify("payload", sig, key) {
		t.Fatal("Verify failed for valid signature")
	}
	if Verify("tampered", sig, key) || Verify("payload", sig, "wrong-key") {
		t.Fatal("Verify accepted invalid signature")
	}
}

func TestCipherRotationDeriveAndAAD(t *testing.T) {
	oldCipher, err := New("old-secret")
	if err != nil {
		t.Fatal(err)
	}
	oldToken, err := oldCipher.Encrypt("legacy-value")
	if err != nil {
		t.Fatal(err)
	}
	oldSig := oldCipher.Sign("signed-msg")

	// Derive BEFORE SetKeys to verify dynamic key propagation
	parent := NewEphemeral()
	jwtKeyBefore := parent.DeriveKey("jwt")
	derivedA := parent.Derive("domain-a")
	derivedB := parent.Derive("domain-b")

	if err := parent.SetKeys("new-secret", "old-secret"); err != nil {
		t.Fatal(err)
	}
	jwtKeyAfter := parent.DeriveKey("jwt")
	if bytes.Equal(jwtKeyBefore, jwtKeyAfter) || len(jwtKeyAfter) != 32 {
		t.Fatalf("DeriveKey did not update after SetKeys (len=%d)", len(jwtKeyAfter))
	}
	if bytes.Equal(jwtKeyAfter, parent.DeriveKey("session")) {
		t.Fatal("different purposes produced identical derived keys")
	}

	// Old ciphertext & signature still verify after rotation
	got, err := parent.Decrypt(oldToken)
	if err != nil || got != "legacy-value" {
		t.Fatalf("rotated Decrypt = %q, %v", got, err)
	}
	if !parent.Verify("signed-msg", oldSig) {
		t.Fatal("rotated Verify failed")
	}

	// Domain isolation between derived ciphers
	sealedA, err := derivedA.Encrypt("secret-a")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := derivedA.Decrypt(sealedA); err != nil || got != "secret-a" {
		t.Fatalf("derivedA Decrypt = %q, %v", got, err)
	}
	if _, err := derivedB.Decrypt(sealedA); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("derivedB should not decrypt derivedA ciphertext, got %v", err)
	}

	// AAD binding
	aadCipher, err := parent.EncryptWithAAD("bound", []byte("tenant:42"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := parent.DecryptWithAAD(aadCipher, []byte("tenant:42")); err != nil || got != "bound" {
		t.Fatalf("DecryptWithAAD = %q, %v", got, err)
	}
	if _, err := parent.DecryptWithAAD(aadCipher, []byte("tenant:99")); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("wrong AAD should fail, got %v", err)
	}
}

func TestProviderLoadsAppTomlSecretAndPreviousSecrets(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tomlContent := `
name = "demo"
secret = "primary-app-secret"
previous_secrets = ["previous-app-secret"]
`
	if err := os.WriteFile(filepath.Join(cfgDir, "app.toml"), []byte(strings.TrimSpace(tomlContent)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	app := runa.New(
		runa.BasePath(root),
		runa.ConfigPath("config"),
		runa.DataPath("storage"),
	)
	app.Install(Provider())
	ctx := context.Background()
	if err := app.Freeze(ctx); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	defer app.Shutdown(ctx)

	c := runtime.MustInvoke[*Cipher](app)
	legacy, err := Encrypt("from-old-key", "previous-app-secret")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := c.Decrypt(legacy)
	if err != nil || plain != "from-old-key" {
		t.Fatalf("Provider decrypt previous_secret = %q, %v", plain, err)
	}

	fresh, err := c.Encrypt("from-primary")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Decrypt(fresh, "primary-app-secret"); err != nil || got != "from-primary" {
		t.Fatalf("Decrypt with primary-app-secret = %q, %v", got, err)
	}
}
