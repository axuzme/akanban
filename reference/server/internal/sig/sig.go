// Package sig implementa a assinatura Akanban-Signature (spec/06 §6.9) do emissor e um verificador.
package sig

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// Compute devolve hex(HMAC-SHA256(secret, t + "." + body)).
// O quê: assinatura v1 de um segredo. Onde: Header e testes contra os vetores oficiais.
func Compute(secret []byte, t int64, body []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(strconv.FormatInt(t, 10)))
	m.Write([]byte("."))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// Header monta "t=<t>,v1=<hex>[,v1=<hex>]" com uma v1 por segredo ativo (rotação, §6.11).
func Header(secrets [][]byte, t int64, body []byte) string {
	parts := []string{"t=" + strconv.FormatInt(t, 10)}
	for _, s := range secrets {
		parts = append(parts, "v1="+Compute(s, t, body))
	}
	return strings.Join(parts, ",")
}

// Verify valida header contra body: cabeçalho bem formado, |now-t| <= tol, alguma v1 igual
// (tempo constante). Devolve (ok, motivo) com motivos de spec/test-vectors.
func Verify(secrets [][]byte, header string, body []byte, now int64, tol int64) (bool, string) {
	t, sigs, ok := parse(header)
	if !ok {
		return false, "malformed_header"
	}
	if d := now - t; d > tol || -d > tol {
		return false, "timestamp_out_of_tolerance"
	}
	for _, s := range secrets {
		exp := []byte(Compute(s, t, body))
		for _, g := range sigs {
			if hmac.Equal([]byte(g), exp) {
				return true, "ok"
			}
		}
	}
	return false, "signature_mismatch"
}

// parse extrai t e as v1 do cabeçalho; falha se faltar t ou v1.
func parse(h string) (int64, []string, bool) {
	var t int64
	hasT := false
	var sigs []string
	for _, p := range strings.Split(h, ",") {
		k, v, found := strings.Cut(strings.TrimSpace(p), "=")
		if !found {
			return 0, nil, false
		}
		switch k {
		case "t":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || hasT {
				return 0, nil, false
			}
			t, hasT = n, true
		case "v1":
			if b, err := hex.DecodeString(v); err != nil || len(b) != sha256.Size {
				return 0, nil, false
			}
			sigs = append(sigs, v)
		}
	}
	return t, sigs, hasT && len(sigs) > 0
}
