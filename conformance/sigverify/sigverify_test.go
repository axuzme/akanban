package sigverify

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

type vector struct {
	Name      string `json:"name"`
	Secret    string `json:"secret"`
	Body      string `json:"body"`
	Tolerance int64  `json:"tolerance_seconds"`
	Now       int64  `json:"now"`
	Header    string `json:"header"`
	Expected  struct {
		Valid  bool   `json:"valid"`
		Reason string `json:"reason"`
	} `json:"expected"`
}

// TestVectors roda todos os vetores oficiais de spec/test-vectors.
// O quê: prova que Verify reproduz cada veredito e motivo. Onde: CI local.
func TestVectors(t *testing.T) {
	raw, err := os.ReadFile("../../spec/test-vectors/webhook-signature.json")
	if err != nil {
		t.Fatalf("lendo vetores: %v", err)
	}
	var doc struct {
		Vectors []vector `json:"vectors"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("json: %v", err)
	}
	if len(doc.Vectors) < 10 {
		t.Fatalf("poucos vetores: %d", len(doc.Vectors))
	}
	for _, v := range doc.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			got := Verify(v.Secret, v.Header, []byte(v.Body), time.Unix(v.Now, 0), time.Duration(v.Tolerance)*time.Second)
			if got.Valid != v.Expected.Valid || string(got.Reason) != v.Expected.Reason {
				t.Fatalf("got %+v want %+v", got, v.Expected)
			}
		})
	}
}

// TestSpecExample reproduz o vetor informativo do §6.9.3 bit a bit.
func TestSpecExample(t *testing.T) {
	body := `{"specversion":"1.0","id":"evt_1","type":"akanban.v1.webhook.ping"}`
	got := Sign("whsec_test_0123456789abcdef0123456789abcdef", 1700000000, []byte(body))
	if got != "7f3df6d1ae9c36e33ce5f65fdfa1fb98380809e4a68b893a7d89f476daa54f8a" {
		t.Fatalf("assinatura difere: %s", got)
	}
}

// TestRoundTripAndMutations garante que Sign+Verify fecham e que cada mutação falha.
func TestRoundTripAndMutations(t *testing.T) {
	body := []byte(`{"a":1}`)
	now := time.Unix(1700000000, 0)
	h := Header(1700000000, Sign("s", 1700000000, body))
	if r := Verify("s", h, body, now, DefaultTolerance); !r.Valid {
		t.Fatalf("esperava válido: %+v", r)
	}
	if r := Verify("s", h, []byte(`{"a":2}`), now, DefaultTolerance); r.Reason != ReasonMismatch {
		t.Fatalf("corpo adulterado: %+v", r)
	}
	if r := Verify("s", h, body, now.Add(301*time.Second), DefaultTolerance); r.Reason != ReasonTimestamp {
		t.Fatalf("replay: %+v", r)
	}
	if r := Verify("outro", h, body, now, DefaultTolerance); r.Reason != ReasonMismatch {
		t.Fatalf("segredo errado: %+v", r)
	}
	if r := Verify("s", "lixo", body, now, DefaultTolerance); r.Reason != ReasonMalformedHeader {
		t.Fatalf("malformado: %+v", r)
	}
	if r := VerifyAny([]string{"novo", "s"}, h, body, now, DefaultTolerance); !r.Valid {
		t.Fatalf("rotação: %+v", r)
	}
}
