// Package jwtx emite e valida JWT HS256 (RFC 9068) com allowlist de algoritmo.
package jwtx

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrInvalid é devolvido para qualquer falha de validação (sem detalhar, para não vazar).
var ErrInvalid = errors.New("jwt: token inválido")

// Claims são as claims aceitas pelo servidor de referência.
type Claims struct {
	Iss      string `json:"iss"`
	Aud      string `json:"aud"`
	Sub      string `json:"sub"`
	ClientID string `json:"client_id"`
	Tenant   string `json:"tenant_id"`
	Scope    string `json:"scope"`
	Exp      int64  `json:"exp"`
	Nbf      int64  `json:"nbf"`
	Iat      int64  `json:"iat"`
	Jti      string `json:"jti"`
}

var enc = base64.RawURLEncoding

// Sign assina as claims com HS256 e typ "at+jwt".
// O quê: serializa header.payload e anexa HMAC-SHA256. Onde: POST /oauth/token.
func Sign(secret []byte, c Claims) (string, error) {
	h, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "at+jwt"})
	if err != nil {
		return "", err
	}
	p, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	in := enc.EncodeToString(h) + "." + enc.EncodeToString(p)
	return in + "." + enc.EncodeToString(mac(secret, in)), nil
}

// mac calcula HMAC-SHA256(secret, in).
func mac(secret []byte, in string) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(in))
	return m.Sum(nil)
}

// Verify valida assinatura, alg (só HS256), exp, nbf, iss e aud.
// O quê: rejeita alg=none/outros, assinatura errada, expirado, ainda não válido, iss/aud divergentes.
// Onde: middleware de autenticação de toda rota protegida.
func Verify(secret []byte, token, iss, aud string, now time.Time) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrInvalid
	}
	hb, err := enc.DecodeString(parts[0])
	if err != nil {
		return nil, ErrInvalid
	}
	var h struct {
		Alg string `json:"alg"`
	}
	if json.Unmarshal(hb, &h) != nil || h.Alg != "HS256" {
		return nil, ErrInvalid
	}
	sig, err := enc.DecodeString(parts[2])
	if err != nil || !hmac.Equal(sig, mac(secret, parts[0]+"."+parts[1])) {
		return nil, ErrInvalid
	}
	pb, err := enc.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalid
	}
	var c Claims
	if json.Unmarshal(pb, &c) != nil {
		return nil, ErrInvalid
	}
	if err := checkClaims(&c, iss, aud, now); err != nil {
		return nil, err
	}
	return &c, nil
}

// checkClaims valida tempo e destinatário; exp é obrigatório.
func checkClaims(c *Claims, iss, aud string, now time.Time) error {
	t := now.Unix()
	if c.Exp == 0 || t >= c.Exp || (c.Nbf != 0 && t < c.Nbf) {
		return ErrInvalid
	}
	if c.Iss != iss || c.Aud != aud || c.ClientID == "" || c.Tenant == "" {
		return ErrInvalid
	}
	return nil
}
