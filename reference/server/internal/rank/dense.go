package rank

// DenseWidth é a largura fixa (em símbolos) do rank denso (spec/04 §4.9.1).
const DenseWidth = 8

// DenseRank devolve o rank de fio de um host de inteiro denso para a posição 0-based i do escopo:
// base62 de largura fixa 8 de 2*i+1 (zero-pad à esquerda com '0').
// O quê: codifica a posição como rank válido (ímpar => nunca termina em '0'; largura fixa => ordem
// lexicográfica == numérica). Onde: modo `rank_stability=derived` do servidor (reescrita 0..n-1).
func DenseRank(i int) string {
	n := 2*i + 1
	b := make([]byte, DenseWidth)
	for k := DenseWidth - 1; k >= 0; k-- {
		b[k] = Alphabet[n%62]
		n /= 62
	}
	return string(b)
}
