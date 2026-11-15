// Package rank implementa o fractional index em base62 do akanban
// (spec/04-ordenacao-rank.md): between, validação, comparação e rebalanceamento.
package rank

import (
	"errors"
	"strings"
)

// Alphabet é o alfabeto base62 ASCII, na mesma ordem bytewise (spec §4.3.1).
const Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// MaxLen é o comprimento máximo absoluto de um rank (spec §4.3.2).
const MaxLen = 255

// SoftLen é o comprimento acima do qual o servidor agenda rebalanceamento (§4.7.1).
const SoftLen = 64

// ErrInvalid sinaliza argumento inválido para Between (a >= b ou rank mal formado).
var ErrInvalid = errors.New("rank: argumento inválido")

// val devolve o valor (0..61) de um símbolo do alfabeto, ou -1 se inválido.
// O quê: converte byte em dígito base62. Onde: usado por midpoint e Valid.
func val(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 36
	}
	return -1
}

// Valid informa se s é um rank válido: não vazio, só alfabeto, sem '0' final, <= MaxLen.
// O quê: valida a forma canônica (§4.3.2). Onde: Between e testes de propriedade.
func Valid(s string) bool {
	if s == "" || len(s) > MaxLen || s[len(s)-1] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if val(s[i]) < 0 {
			return false
		}
	}
	return true
}

// Between devolve um rank estritamente entre a e b ("" = sem limite), §4.4.1.
// O quê: ponto médio em fração base62. Onde: create/move de recursos ordenados.
func Between(a, b string) (string, error) {
	if a != "" && !Valid(a) {
		return "", ErrInvalid
	}
	if b != "" && (!Valid(b) || a >= b) {
		return "", ErrInvalid
	}
	r := midpoint(a, b, b != "")
	if !Valid(r) || r <= a || (b != "" && r >= b) {
		return "", ErrInvalid
	}
	return r, nil
}

// midpoint é o núcleo recursivo do pseudocódigo §4.4.1; hasB distingue b nulo de b vazio.
// O quê: calcula o sufixo médio. Onde: apenas Between.
func midpoint(a, b string, hasB bool) string {
	if hasB {
		n := 0
		for n < len(b) && padAt(a, n) == b[n] {
			n++
		}
		if n > 0 {
			return b[:n] + midpoint(sliceFrom(a, n), b[n:], true)
		}
	}
	da, db := 0, 62
	if len(a) > 0 {
		da = val(a[0])
	}
	if hasB {
		db = val(b[0])
	}
	if db-da > 1 {
		return string(Alphabet[(da+db)/2])
	}
	if hasB && len(b) > 1 {
		return b[:1]
	}
	return string(Alphabet[da]) + midpoint(sliceFrom(a, 1), "", false)
}

// padAt devolve a[i] ou '0' quando i passa do fim (preenchimento à direita).
func padAt(a string, i int) byte {
	if i < len(a) {
		return a[i]
	}
	return '0'
}

// sliceFrom devolve a[n:] tolerando n além do fim.
func sliceFrom(a string, n int) string {
	if n >= len(a) {
		return ""
	}
	return a[n:]
}

// Rebalance gera n ranks uniformes e ordenados (§4.7.2).
// O quê: k = menor com 62^k >= 2(n+1); passo = 62^k/(n+1); codifica i*passo em k dígitos sem zeros finais.
// Onde: rebalanceamento de escopo quando algum rank passa de SoftLen ou há empate.
func Rebalance(n int) []string {
	if n <= 0 {
		return nil
	}
	k, pow := 1, uint64(62)
	for pow < uint64(2*(n+1)) {
		k++
		pow *= 62
	}
	step := pow / uint64(n+1)
	out := make([]string, n)
	for i := 1; i <= n; i++ {
		out[i-1] = encode(uint64(i)*step, k)
	}
	return out
}

// encode escreve x em base62 com largura fixa k e remove zeros finais.
func encode(x uint64, k int) string {
	buf := make([]byte, k)
	for i := k - 1; i >= 0; i-- {
		buf[i] = Alphabet[x%62]
		x /= 62
	}
	return strings.TrimRight(string(buf), "0")
}
