package jwtx

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

var key = []byte("0123456789abcdef0123456789abcdef")

func good(now time.Time) Claims {
	return Claims{Iss: "i", Aud: "a", Sub: "c", ClientID: "c", Tenant: "t", Scope: "board:read",
		Exp: now.Add(time.Hour).Unix(), Iat: now.Unix()}
}

// TestRoundTrip: token assinado é aceito e devolve as claims.
func TestRoundTrip(t *testing.T) {
	now := time.Now()
	tok, err := Sign(key, good(now))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Verify(key, tok, "i", "a", now)
	if err != nil || c.Tenant != "t" || c.ClientID != "c" {
		t.Fatalf("%v %+v", err, c)
	}
}

// TestRejeicoes cobre alg=none, assinatura adulterada, segredo errado, expirado, nbf, iss, aud e lixo.
func TestRejeicoes(t *testing.T) {
	now := time.Now()
	tok, _ := Sign(key, good(now))
	p := strings.Split(tok, ".")
	none := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." + p[1] + "."
	hs512 := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS512"}`)) + "." + p[1] + "." + p[2]
	exp := good(now)
	exp.Exp = now.Add(-time.Second).Unix()
	expTok, _ := Sign(key, exp)
	nbf := good(now)
	nbf.Nbf = now.Add(time.Hour).Unix()
	nbfTok, _ := Sign(key, nbf)
	other, _ := Sign([]byte("outro-segredo-outro-segredo-0000"), good(now))
	cases := map[string]string{"none": none, "hs512": hs512, "expirado": expTok, "nbf": nbfTok,
		"segredo": other, "adulterado": p[0] + "." + p[1] + "x." + p[2], "lixo": "abc", "vazio": ""}
	for n, tk := range cases {
		if _, err := Verify(key, tk, "i", "a", now); err == nil {
			t.Errorf("%s deveria ser rejeitado", n)
		}
	}
	if _, err := Verify(key, tok, "x", "a", now); err == nil {
		t.Error("iss errado aceito")
	}
	if _, err := Verify(key, tok, "i", "x", now); err == nil {
		t.Error("aud errado aceito")
	}
}
