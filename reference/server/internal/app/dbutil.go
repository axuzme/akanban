package app

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// dbq é a interface comum a *pgxpool.Pool e pgx.Tx para leituras.
type dbq interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// isNoRows informa se err é "nenhuma linha".
func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// mapDBErr converte erros de banco em apiErr: unique -> 409; indisponibilidade -> 503.
// Devolve nil se não reconhecer (o chamador decide 500).
func mapDBErr(err error) *apiErr {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "23505":
			d := "Conflito de unicidade."
			if strings.Contains(pe.ConstraintName, "ext_refs") {
				d = "external-ref-duplicate"
			} else if strings.Contains(pe.ConstraintName, "name_uq") {
				d = "Já existe um recurso com este nome."
			}
			return newErr(409, "conflict", d)
		case "57P01", "57P03", "08006", "08001", "08004", "53300":
			return errUnavailable("Banco indisponível.")
		}
		return nil
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) || strings.Contains(err.Error(), "failed to connect") ||
		strings.Contains(err.Error(), "conn closed") || strings.Contains(err.Error(), "closed pool") {
		return errUnavailable("Banco indisponível.")
	}
	return nil
}

// newID gera um UUIDv7 (48 bits de ms + aleatório), forma canônica minúscula.
func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	ms := uint64(time.Now().UnixMilli())
	b[0], b[1], b[2], b[3], b[4], b[5] = byte(ms>>40), byte(ms>>32), byte(ms>>24), byte(ms>>16), byte(ms>>8), byte(ms)
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	const hexd = "0123456789abcdef"
	out := make([]byte, 0, 36)
	for i, x := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out = append(out, '-')
		}
		out = append(out, hexd[x>>4], hexd[x&15])
	}
	return string(out)
}

// nowUS devolve o instante atual truncado a microssegundos (precisão do Postgres).
func nowUS() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

// ckOf devolve a chave de ordenação textual por criação (lexicográfica == cronológica).
func ckOf(t time.Time) string { return t.UTC().Format("20060102150405.000000") }

// secretBox cifra segredos de webhook em repouso (AES-256-GCM, chave derivada do JWT_SECRET).
type secretBox struct{ aead cipher.AEAD }

// newSecretBox deriva a chave e cria o AEAD.
func newSecretBox(master string) *secretBox {
	k := sha256.Sum256([]byte("akanban-secretbox:" + master))
	blk, _ := aes.NewCipher(k[:])
	g, _ := cipher.NewGCM(blk)
	return &secretBox{aead: g}
}

// seal cifra com nonce aleatório prefixado.
func (b *secretBox) seal(plain []byte) []byte {
	n := make([]byte, b.aead.NonceSize())
	_, _ = rand.Read(n)
	return b.aead.Seal(n, n, plain, nil)
}

// open decifra; erro se adulterado.
func (b *secretBox) open(ct []byte) ([]byte, error) {
	ns := b.aead.NonceSize()
	if len(ct) < ns {
		return nil, errors.New("secretbox: curto")
	}
	return b.aead.Open(nil, ct[:ns], ct[ns:], nil)
}
