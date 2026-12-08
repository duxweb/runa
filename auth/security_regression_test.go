package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

type testRequestHolder struct{ req *http.Request }

func (h testRequestHolder) Request() *http.Request { return h.req }

func TestAPIKeyAuthClonesDataMap(t *testing.T) {
	shared := core.Map{"user_id": 7}
	authenticator := APIKeyAuth(func(token string) (core.Map, bool, error) {
		return shared, token == "secret-key", nil
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-API-Key", "secret-key")
	info, err := authenticator.Authenticate(testRequestHolder{req: req})
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if info.Data["token"] != "secret-key" {
		t.Fatalf("info token = %v", info.Data["token"])
	}
	if _, mutated := shared["token"]; mutated {
		t.Fatal("shared data map was mutated with token")
	}
}

func TestJWTAuthPreserves64BitIntegerID(t *testing.T) {
	secret := []byte("super-secret-key")
	const wantID int64 = 9007199254740993
	token, err := JWTSign(secret, core.Map{
		"id":  wantID,
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	claims, err := parseJWT(token, secret)
	if err != nil {
		t.Fatalf("parseJWT: %v", err)
	}
	num, ok := claims["id"].(json.Number)
	if !ok {
		t.Fatalf("claims[id] type = %T, want json.Number", claims["id"])
	}
	gotID, err := num.Int64()
	if err != nil || gotID != wantID {
		t.Fatalf("got id=%d err=%v, want %d", gotID, err, wantID)
	}
}
