package rank

import "testing"

// TestDenseRank confere os exemplos normativos de spec/04 §4.9.1 (base62 de largura fixa 8 de 2*ordem+1).
// O quê: exemplos conferidos + invariantes (ordem, sem '0' final, validade). Onde: rank denso do modo derived.
func TestDenseRank(t *testing.T) {
	want := map[int]string{0: "00000001", 1: "00000003", 2: "00000005", 30: "0000000z", 31: "00000011"}
	for i, w := range want {
		if got := DenseRank(i); got != w {
			t.Errorf("DenseRank(%d) = %q, quer %q", i, got, w)
		}
	}
	prev := ""
	for i := 0; i < 5000; i++ {
		r := DenseRank(i)
		if len(r) != 8 || !Valid(r) || r <= prev {
			t.Fatalf("DenseRank(%d) = %q inválido ou fora de ordem (após %q)", i, r, prev)
		}
		prev = r
	}
}
