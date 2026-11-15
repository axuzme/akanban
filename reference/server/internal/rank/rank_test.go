package rank

import (
	"math/rand"
	"sort"
	"testing"
)

// TestExemplosSpec confere os exemplos numéricos de spec/04 §4.4.2 e §4.7.3.
func TestExemplosSpec(t *testing.T) {
	cases := []struct{ a, b, want string }{
		{"", "", "V"}, {"V", "", "k"}, {"k", "", "s"}, {"s", "", "w"},
		{"", "V", "F"}, {"V", "k", "c"}, {"V", "W", "VV"}, {"a", "a1", "a0V"},
		{"", "1", "0V"}, {"", "0V", "0F"}, {"z", "", "zV"}, {"zz", "", "zzV"}, {"V", "W1", "W"},
	}
	for _, c := range cases {
		got, err := Between(c.a, c.b)
		if err != nil || got != c.want {
			t.Errorf("Between(%q,%q)=%q,%v; quer %q", c.a, c.b, got, err, c.want)
		}
	}
	if got := Rebalance(3); got[0] != "F" || got[1] != "U" || got[2] != "j" {
		t.Errorf("Rebalance(3)=%v", got)
	}
	r := Rebalance(100)
	if r[0] != "0c" || r[1] != "1E" || r[2] != "1q" {
		t.Errorf("Rebalance(100)=%v", r[:3])
	}
}

// TestErros garante que a >= b e ranks inválidos são recusados.
func TestErros(t *testing.T) {
	for _, c := range [][2]string{{"b", "a"}, {"a", "a"}, {"a0", "b"}, {"a", "b0"}, {"a-", ""}} {
		if _, err := Between(c[0], c[1]); err == nil {
			t.Errorf("Between(%q,%q) deveria falhar", c[0], c[1])
		}
	}
}

// TestPropriedadeBetween: 20000 inserções aleatórias numa lista; between sempre estritamente
// entre, nunca termina em '0' e a ordem relativa existente permanece estável.
func TestPropriedadeBetween(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	list := []string{}
	for i := 0; i < 20000; i++ {
		pos := rng.Intn(len(list) + 1)
		a, b := "", ""
		if pos > 0 {
			a = list[pos-1]
		}
		if pos < len(list) {
			b = list[pos]
		}
		r, err := Between(a, b)
		if err != nil {
			t.Fatalf("Between(%q,%q): %v", a, b, err)
		}
		if !Valid(r) || (a != "" && r <= a) || (b != "" && r >= b) {
			t.Fatalf("Between(%q,%q)=%q fora do intervalo/inválido", a, b, r)
		}
		if len(r) > max(len(a), len(b))+1 {
			t.Fatalf("comprimento %d excede max+1 para (%q,%q)", len(r), a, b)
		}
		list = append(list[:pos], append([]string{r}, list[pos:]...)...)
	}
	if !sort.StringsAreSorted(list) {
		t.Fatal("ordem da lista instável")
	}
}

// TestCrescimentoFresta: inserir sempre na mesma fresta mantém ranks válidos e ordenados.
func TestCrescimentoFresta(t *testing.T) {
	lo, hi := "V", "W"
	for i := 0; i < 300; i++ {
		r, err := Between(lo, hi)
		if err != nil || !Valid(r) || r <= lo || r >= hi {
			t.Fatalf("iter %d: %q %v", i, r, err)
		}
		hi = r
	}
}

// TestRebalanceOrdenado: Rebalance(n) devolve n ranks válidos estritamente crescentes.
func TestRebalanceOrdenado(t *testing.T) {
	for _, n := range []int{1, 2, 61, 62, 63, 500, 5000} {
		r := Rebalance(n)
		if len(r) != n {
			t.Fatalf("n=%d len=%d", n, len(r))
		}
		for i, x := range r {
			if !Valid(x) || (i > 0 && x <= r[i-1]) {
				t.Fatalf("n=%d i=%d x=%q", n, i, x)
			}
		}
	}
}
