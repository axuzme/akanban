package app_test

import (
	"testing"
)

// TestColunaNaoVazia: DELETE de coluna com cards => 409 column-not-empty; move_cards_to move ao fim e exclui.
func TestColunaNaoVazia(t *testing.T) {
	e := newEnv(t)
	b := e.board("restrict-col")
	c1, c2, c3 := e.col(b, "C1", "todo"), e.col(b, "C2", "doing"), e.col(b, "C3", "done")
	x, y := e.card(b, c1, "x"), e.card(b, c1, "y")
	e.card(b, c2, "z")
	g := e.call("rw", "GET", B+"/columns/"+c1, nil).must(t, 200)
	p := e.call("rw", "DELETE", B+"/columns/"+c1, nil, "If-Match", g.etag()).problem(t, 409, "column-not-empty")
	if p.J["type"] != "urn:akanban:problem:column-not-empty" {
		t.Errorf("type: %s", p.Raw)
	}
	e.call("rw", "GET", B+"/cards/"+x, nil).must(t, 200) // nada foi apagado
	e.call("rw", "DELETE", B+"/columns/"+c1+"?move_cards_to="+c1, nil, "If-Match", g.etag()).problem(t, 422, "validation-error")
	e.call("rw", "DELETE", B+"/columns/"+c1+"?move_cards_to=inexistente", nil, "If-Match", g.etag()).problem(t, 422, "validation-error")
	e.call("rw", "DELETE", B+"/columns/"+c1+"?move_cards_to="+c2, nil, "If-Match", g.etag()).must(t, 204)
	if got := e.titles(e.ids(b, c2)); got != "zxy" {
		t.Errorf("cards movidos ao fim da destino, em ordem: %s", got)
	}
	e.call("rw", "GET", B+"/columns/"+c1, nil).problem(t, 404, "not-found")
	// coluna vazia exclui sem parâmetro
	e.del("rw", B+"/columns/"+c3).must(t, 204)
	// card em coluna excluída por tombstone não conta: cards já tombstonados não bloqueiam
	z := e.card(b, c2, "w")
	e.del("rw", B+"/cards/"+z).must(t, 204)
	_ = y
}

// TestCardTemDependentes: DELETE de card com subcards ativos ou dependentes => 409 has-dependents; cascade=true tombstona.
func TestCardTemDependentes(t *testing.T) {
	e := newEnv(t)
	b := e.board("restrict-card")
	col := e.col(b, "C", "todo")
	pai := e.card(b, col, "pai")
	filho := e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "filho", "column_id": col, "parent_card_id": pai}).str("id")
	neto := e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "neto", "column_id": col, "parent_card_id": filho}).str("id")
	chk := e.mk("rw", B+"/cards/"+filho+"/checklists", map[string]any{}).str("id")
	g := e.call("rw", "GET", B+"/cards/"+pai, nil).must(t, 200)
	p := e.call("rw", "DELETE", B+"/cards/"+pai, nil, "If-Match", g.etag()).problem(t, 409, "has-dependents")
	if p.J["type"] != "urn:akanban:problem:has-dependents" {
		t.Errorf("type: %s", p.Raw)
	}
	for _, id := range []string{pai, filho, neto} {
		e.call("rw", "GET", B+"/cards/"+id, nil).must(t, 200) // nada apagado
	}
	e.call("rw", "DELETE", B+"/cards/"+pai+"?cascade=false", nil, "If-Match", g.etag()).problem(t, 409, "has-dependents")
	e.call("rw", "DELETE", B+"/cards/"+pai+"?cascade=talvez", nil, "If-Match", g.etag()).problem(t, 400, "validation-error")
	tail := e.feedTail()
	e.call("rw", "DELETE", B+"/cards/"+pai+"?cascade=true", nil, "If-Match", g.etag()).must(t, 204)
	for _, id := range []string{pai, filho, neto} {
		e.call("rw", "GET", B+"/cards/"+id, nil).problem(t, 404, "not-found")
	}
	e.call("rw", "GET", B+"/checklists/"+chk+"/items", nil).problem(t, 404, "not-found")
	deleted := map[string]bool{}
	items, _ := e.feedItems(tail)
	for _, it := range items {
		if it["op"] == "delete" {
			deleted[it["id"].(string)] = true
		}
	}
	for _, id := range []string{pai, filho, neto, chk} {
		if !deleted[id] {
			t.Errorf("sem tombstone no feed para %s", id)
		}
	}

	// dependentes por dependency: outros cards que dependem dele
	a, c, d := e.card(b, col, "a"), e.card(b, col, "c"), e.card(b, col, "d")
	dep := e.mk("rw", B+"/cards/"+c+"/dependencies", map[string]any{"depends_on_card_id": a}).str("id")
	e.mk("rw", B+"/cards/"+d+"/dependencies", map[string]any{"depends_on_card_id": a})
	e.del("rw", B+"/cards/"+a).problem(t, 409, "has-dependents")
	// excluir o card DEPENDENTE não é bloqueado (§2.11.6): remove só as suas arestas
	e.del("rw", B+"/cards/"+c).must(t, 204)
	if x := e.call("rw", "DELETE", B+"/dependencies/"+dep, nil); x.Status != 204 {
		t.Errorf("aresta do card excluído deve ser tombstone idempotente: %d %s", x.Status, x.Raw)
	}
	// cascade tombstona as arestas, não o card que dependia
	ga := e.call("rw", "GET", B+"/cards/"+a, nil).must(t, 200)
	e.call("rw", "DELETE", B+"/cards/"+a+"?cascade=true", nil, "If-Match", ga.etag()).must(t, 204)
	e.call("rw", "GET", B+"/cards/"+d, nil).must(t, 200)
	if n := len(e.call("rw", "GET", B+"/cards/"+d+"/dependencies", nil).must(t, 200).items()); n != 0 {
		t.Errorf("aresta deveria ter sido tombstonada: %d", n)
	}
	// cascade sem dependentes é aceito (no-op)
	e2 := e.card(b, col, "solo")
	g2 := e.call("rw", "GET", B+"/cards/"+e2, nil).must(t, 200)
	e.call("rw", "DELETE", B+"/cards/"+e2+"?cascade=true", nil, "If-Match", g2.etag()).must(t, 204)
}
