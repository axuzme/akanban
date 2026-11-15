package app_test

import "testing"

// TestSmokeBasico: discovery, token, board/coluna/card e leitura com ETag.
func TestSmokeBasico(t *testing.T) {
	e := newEnv(t)
	d := e.call("", "GET", "/.well-known/akanban", nil).must(t, 200)
	if d.J["level"] != float64(3) {
		t.Fatalf("level: %s", d.Raw)
	}
	b := e.board("Smoke")
	c := e.col(b, "A fazer", "todo")
	id := e.card(b, c, "Primeiro")
	g := e.call("rw", "GET", "/akanban/v1/cards/"+id, nil).must(t, 200)
	if g.etag() != `"1"` || g.J["rank"] != "V" || g.J["column_id"] != c {
		t.Fatalf("card: %s etag=%s", g.Raw, g.etag())
	}
}
