// Package sigverify implementa a verificação de assinatura de webhook do
// akanban (spec §6.9): v1 = hex(HMAC-SHA256(secret, t + "." + body)).
// Stdlib pura; usada pela suíte de conformidade e reutilizável por receptores.
package sigverify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Reason explica o resultado de uma verificação.
type Reason string

// Motivos possíveis (ver spec/test-vectors/webhook-signature.json).
const (
	ReasonOK              Reason = "ok"
	ReasonTimestamp       Reason = "timestamp_out_of_tolerance"
	ReasonMismatch        Reason = "signature_mismatch"
	ReasonMalformedHeader Reason = "malformed_header"
)

// Result é o veredito de Verify.
type Result struct {
	Valid  bool
	Reason Reason
}

// DefaultTolerance é a janela anti-replay normativa (300 s, §6.10.1).
const DefaultTolerance = 300 * time.Second

// Sign calcula v1 = hex(HMAC-SHA256(secret, t + "." + body)).
// O quê: assinatura de referência. Onde: testes, vetores e receptor da suíte.
func Sign(secret string, t int64, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(strconv.FormatInt(t, 10)))
	m.Write([]byte("."))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// Header monta "t=<t>,v1=<sig>[,v1=<sig>]".
// O quê: formata o cabeçalho Akanban-Signature. Onde: testes e mutantes.
func Header(t int64, sigs ...string) string {
	parts := []string{"t=" + strconv.FormatInt(t, 10)}
	for _, s := range sigs {
		parts = append(parts, "v1="+s)
	}
	return strings.Join(parts, ",")
}

// Parse extrai t e todas as v1 do cabeçalho; ok=false se malformado
// (sem t, sem v1, t não decimal, v1 não hexadecimal, t duplicado).
// O quê: parser estrito. Onde: Verify.
func Parse(header string) (t int64, sigs []string, ok bool) {
	seenT := false
	for _, p := range strings.Split(header, ",") {
		k, v, found := strings.Cut(strings.TrimSpace(p), "=")
		if !found {
			return 0, nil, false
		}
		switch k {
		case "t":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || seenT || n < 0 {
				return 0, nil, false
			}
			t, seenT = n, true
		case "v1":
			if _, err := hex.DecodeString(v); err != nil || v == "" {
				return 0, nil, false
			}
			sigs = append(sigs, strings.ToLower(v))
		}
	}
	if !seenT || len(sigs) == 0 {
		return 0, nil, false
	}
	return t, sigs, true
}

// Verify valida header contra body com um único segredo.
// O quê: precedência malformed > timestamp > mismatch; comparação em tempo
// constante; aceita se QUALQUER v1 casar (rotação). Onde: receptor da suíte e
// testes de anti-replay.
func Verify(secret, header string, body []byte, now time.Time, tolerance time.Duration) Result {
	return VerifyAny([]string{secret}, header, body, now, tolerance)
}

// VerifyAny é Verify para vários segredos ativos (janela de rotação, §6.11).
// O quê: tenta cada segredo contra cada v1. Onde: receptor com rotação.
func VerifyAny(secrets []string, header string, body []byte, now time.Time, tolerance time.Duration) Result {
	t, sigs, ok := Parse(header)
	if !ok {
		return Result{false, ReasonMalformedHeader}
	}
	skew := now.Unix() - t
	if skew < 0 {
		skew = -skew
	}
	if time.Duration(skew)*time.Second > tolerance {
		return Result{false, ReasonTimestamp}
	}
	match := false
	for _, sec := range secrets {
		want := []byte(Sign(sec, t, body))
		for _, s := range sigs {
			// hmac.Equal é constante no tempo para tamanhos iguais e falso (sem vazar conteúdo) para diferentes.
			if hmac.Equal([]byte(s), want) {
				match = true
			}
		}
	}
	if match {
		return Result{true, ReasonOK}
	}
	return Result{false, ReasonMismatch}
}
