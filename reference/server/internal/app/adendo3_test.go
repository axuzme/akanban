package app_test

import (
	"strings"
	"testing"
)

// TestCompletedAtLimpaAoSair: sair da coluna done (move, PATCH e move_cards_to) limpa completed_at; entrar define.
func TestCompletedAtLimpaAoSair(t *testing.T) {
	e := newEnv(t)
	b := e.board("completed")
	todo, done := e.col(b, "T", "todo"), e.col(b, "D", "done")
	c := e.card(b, done, "c")
	if g := e.call("rw", "GET", B+"/cards/"+c, nil).must(t, 200); g.J["completed_at"] == nil {
		t.Fatalf("criado em done => completed_at: %s", g.Raw)
	}
	if p := e.patch("rw", B+"/cards/"+c, map[string]any{"column_id": todo}).must(t, 200); p.J["completed_at"] != nil {
		t.Errorf("PATCH saindo de done deve limpar: %s", p.Raw)
	}
	if m := e.move(c, map[string]any{"column_id": done}).must(t, 200); m.J["completed_at"] == nil {
		t.Errorf("entrar em done define: %s", m.Raw)
	}
	if m := e.move(c, map[string]any{"column_id": todo}).must(t, 200); m.J["completed_at"] != nil {
		t.Errorf("move saindo de done deve limpar: %s", m.Raw)
	}
	e.move(c, map[string]any{"column_id": done}).must(t, 200)
	g := e.call("rw", "GET", B+"/columns/"+done, nil).must(t, 200)
	e.call("rw", "DELETE", B+"/columns/"+done+"?move_cards_to="+todo, nil, "If-Match", g.etag()).must(t, 204)
	if x := e.call("rw", "GET", B+"/cards/"+c, nil).must(t, 200); x.J["completed_at"] != nil || x.J["column_id"] != todo {
		t.Errorf("move_cards_to saindo de done deve limpar: %s", x.Raw)
	}
}

// TestDescriptionMaxConfiguravel: limits.description_max (default 100000) é o limite real do card (422 acima).
func TestDescriptionMaxConfiguravel(t *testing.T) {
	d := newEnv(t).call("", "GET", "/.well-known/akanban", nil).must(t, 200)
	if lim, _ := d.J["limits"].(map[string]any); lim["description_max"] != float64(100000) {
		t.Errorf("default description_max: %v", lim["description_max"])
	}
	e := newEnv(t, func(c *appConfig) { c.DescriptionMax = 50 })
	d = e.call("", "GET", "/.well-known/akanban", nil).must(t, 200)
	if lim, _ := d.J["limits"].(map[string]any); lim["description_max"] != float64(50) {
		t.Fatalf("description_max declarado: %v", lim["description_max"])
	}
	b := e.board("desc")
	col := e.col(b, "C", "todo")
	url := B + "/boards/" + b + "/cards"
	ok := e.call("rw", "POST", url, map[string]any{"title": "t", "column_id": col, "description": strings.Repeat("é", 50)}).must(t, 201)
	e.call("rw", "POST", url, map[string]any{"title": "t", "column_id": col, "description": strings.Repeat("é", 51)}).problem(t, 422, "validation-error")
	e.patch("rw", B+"/cards/"+ok.str("id"), map[string]any{"description": strings.Repeat("x", 51)}).problem(t, 422, "validation-error")
	e.patch("rw", B+"/cards/"+ok.str("id"), map[string]any{"description": strings.Repeat("x", 50)}).must(t, 200)
	big := newEnv(t, func(c *appConfig) { c.DescriptionMax = 150000 })
	bb := big.board("desc2")
	big.call("rw", "POST", B+"/boards/"+bb+"/cards", map[string]any{"title": "t", "column_id": big.col(bb, "C", "todo"),
		"description": strings.Repeat("x", 120000)}).must(t, 201)
}
