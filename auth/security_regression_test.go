package auth

import (
	"testing"
	"time"

	"github.com/duxweb/runa/core"
)

func TestJWTRejectsEmptySecret(t *testing.T) {
	if _, err := JWTSign(nil, core.Map{"sub": "1"}); err == nil {
		t.Fatal("expected error for empty secret in JWTSign")
	}
	if _, err := parseJWT("a.b.c", nil); err == nil {
		t.Fatal("expected error for empty secret in parseJWT")
	}
}

func TestJWTRejectsNonNumericExpAndNbf(t *testing.T) {
	secret := []byte("super-secret-key")

	tokExp, err := JWTSign(secret, core.Map{"sub": "1", "exp": "not-a-number"})
	if err != nil {
		t.Fatalf("sign exp: %v", err)
	}
	if _, err := parseJWT(tokExp, secret); err == nil {
		t.Fatal("expected error for non-numeric exp claim")
	}

	tokNbf, err := JWTSign(secret, core.Map{"sub": "1", "nbf": "tomorrow"})
	if err != nil {
		t.Fatalf("sign nbf: %v", err)
	}
	if _, err := parseJWT(tokNbf, secret); err == nil {
		t.Fatal("expected error for non-numeric nbf claim")
	}

	tokOK, err := JWTSign(secret, core.Map{"sub": "1", "exp": time.Now().Add(time.Hour).Unix(), "nbf": time.Now().Add(-time.Minute).Unix()})
	if err != nil {
		t.Fatalf("sign valid: %v", err)
	}
	if _, err := parseJWT(tokOK, secret); err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
}
