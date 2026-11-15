package sig

import (
	"encoding/json"
	"os"
	"testing"
)

type vec struct {
	Name      string `json:"name"`
	Secret    string `json:"secret"`
	T         int64  `json:"t"`
	Body      string `json:"body"`
	Tolerance int64  `json:"tolerance_seconds"`
	Now       int64  `json:"now"`
	Header    string `json:"header"`
	Expected  struct {
		Valid  bool   `json:"valid"`
		Reason string `json:"reason"`
	} `json:"expected"`
}

// TestVetoresOficiais roda todos os vetores de spec/test-vectors/webhook-signature.json.
func TestVetoresOficiais(t *testing.T) {
	raw, err := os.ReadFile("../../../../spec/test-vectors/webhook-signature.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Secrets map[string]string `json:"secrets"`
		Vectors []vec             `json:"vectors"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Vectors) < 5 {
		t.Fatalf("poucos vetores: %d", len(f.Vectors))
	}
	for _, v := range f.Vectors {
		secrets := [][]byte{[]byte(v.Secret)}
		ok, why := Verify(secrets, v.Header, []byte(v.Body), v.Now, v.Tolerance)
		if ok != v.Expected.Valid || why != v.Expected.Reason {
			t.Errorf("%s: got (%v,%s) quer (%v,%s)", v.Name, ok, why, v.Expected.Valid, v.Expected.Reason)
		}
	}
}

// TestHeaderRotacao: Header com 2 segredos tem 2 v1 e ambos verificam.
func TestHeaderRotacao(t *testing.T) {
	a, b := []byte("segredo-novo-segredo-novo-segredo-0"), []byte("segredo-velho-segredo-velho-segre-0")
	h := Header([][]byte{a, b}, 1700000000, []byte("{}"))
	for _, s := range [][]byte{a, b} {
		if ok, why := Verify([][]byte{s}, h, []byte("{}"), 1700000010, 300); !ok {
			t.Fatalf("%s", why)
		}
	}
	if ok, _ := Verify([][]byte{a}, h, []byte("{x}"), 1700000010, 300); ok {
		t.Fatal("corpo adulterado aceito")
	}
}
