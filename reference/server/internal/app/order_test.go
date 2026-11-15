package app_test

import (
	"strings"
	"testing"
)

// TestCapsOrdem: discovery declara rank_stability=stable, move_position, polling e sync (ref em modo stable).
func TestCapsOrdem(t *testing.T) {
	e := newEnv(t)
	d := e.call("", "GET", "/.well-known/akanban", nil).must(t, 200)
	caps, _ := d.J["capabilities"].(map[string]any)
	if caps["rank"] != "fractional-index" || caps["rank_stability"] != "stable" || caps["move_position"] != true ||
		caps["polling"] != true || caps["sync"] != true {
		t.Errorf("capabilities de ordem: %v", caps)
	}
	for _, et := range d.J["event_types"].([]any) {
		if et == "akanban.v1.column.reordered" {
			t.Errorf("stable não pode anunciar column.reordered")
		}
	}
}

// TestColunaCampos: is_terminal/role/order_revision (defaults, validação, somente leitura) e Board.columns_mutable.
func TestColunaCampos(t *testing.T) {
	e := newEnv(t)
	b := e.board("campos")
	bd := e.call("rw", "GET", B+"/boards/"+b, nil).must(t, 200)
	if bd.J["columns_mutable"] != true {
		t.Errorf("board.columns_mutable: %s", bd.Raw)
	}
	c := e.mk("rw", B+"/boards/"+b+"/columns", map[string]any{"name": "padrão", "category": "todo"})
	if c.J["is_terminal"] != false || c.J["role"] != nil || c.J["order_revision"] != "e3b0c44298fc1c149afbf4c8996fb924" {
		t.Errorf("defaults da coluna: %s", c.Raw)
	}
	if _, ok := c.J["role"]; !ok {
		t.Errorf("role deve vir explícito (null): %s", c.Raw)
	}
	r := e.mk("rw", B+"/boards/"+b+"/columns", map[string]any{"name": "revisão", "category": "doing", "role": "review", "is_terminal": false})
	if r.J["role"] != "review" || r.J["category"] != "doing" {
		t.Errorf("role/category ortogonais: %s", r.Raw)
	}
	f := e.mk("rw", B+"/boards/"+b+"/columns", map[string]any{"name": "fechada", "category": "done", "role": "done", "is_terminal": true})
	if f.J["is_terminal"] != true {
		t.Errorf("is_terminal: %s", f.Raw)
	}
	id := r.str("id")
	if p := e.patch("rw", B+"/columns/"+id, map[string]any{"role": nil}).must(t, 200); p.J["role"] != nil || p.J["version"] != float64(2) {
		t.Errorf("role null: %s", p.Raw)
	}
	if p := e.patch("rw", B+"/columns/"+id, map[string]any{"is_terminal": true, "role": "backlog"}).must(t, 200); p.J["is_terminal"] != true || p.J["role"] != "backlog" {
		t.Errorf("patch: %s", p.Raw)
	}
	e.patch("rw", B+"/columns/"+id, map[string]any{"role": "inexistente"}).problem(t, 422, "validation-error")
	e.patch("rw", B+"/columns/"+id, map[string]any{"is_terminal": "sim"}).problem(t, 422, "validation-error")
	for _, f := range []string{"order_revision", "columns_mutable"} { // somente leitura: 422 com pointer
		x := e.patch("rw", B+"/columns/"+id, map[string]any{f: 5}).problem(t, 422, "validation-error")
		if !strings.Contains(string(x.Raw), "/"+f) {
			t.Errorf("pointer /%s ausente: %s", f, x.Raw)
		}
	}
	e.patch("rw", B+"/boards/"+b, map[string]any{"columns_mutable": false}).problem(t, 422, "validation-error")
	e.call("rw", "POST", B+"/workspaces/"+e.seed.WorkspaceA+"/boards", map[string]any{"name": "x", "columns_mutable": false}).problem(t, 422, "validation-error")
}

// TestBoardColunasFixas: board semeado com columns_mutable=false => 501 em POST/PATCH/DELETE/move de coluna; cards movem.
func TestBoardColunasFixas(t *testing.T) {
	e := newEnv(t)
	fx := e.seed.BoardFixed
	if fx == "" {
		t.Fatal("seed sem board de colunas fixas")
	}
	if bd := e.call("rw", "GET", B+"/boards/"+fx, nil).must(t, 200); bd.J["columns_mutable"] != false {
		t.Fatalf("board fixo: %s", bd.Raw)
	}
	cols := e.call("rw", "GET", B+"/boards/"+fx+"/columns", nil).must(t, 200).items()
	if len(cols) != 3 {
		t.Fatalf("colunas fixas: %d", len(cols))
	}
	c0, c1 := cols[0]["id"].(string), cols[1]["id"].(string)
	e.call("rw", "POST", B+"/boards/"+fx+"/columns", map[string]any{"name": "n", "category": "todo"}).problem(t, 501, "capability-unsupported")
	e.call("rw", "PATCH", B+"/columns/"+c0, map[string]any{"name": "n"}, "If-Match", `"1"`).problem(t, 501, "capability-unsupported")
	e.call("rw", "DELETE", B+"/columns/"+c0, nil, "If-Match", `"1"`).problem(t, 501, "capability-unsupported")
	e.call("rw", "POST", B+"/columns/"+c0+"/move", map[string]any{"after_id": c1}).problem(t, 501, "capability-unsupported")
	e.call("ro", "GET", B+"/columns/"+c0, nil).must(t, 200)
	card := e.card(fx, c0, "fixo")
	e.move(card, map[string]any{"column_id": c1}).must(t, 200) // card ainda se move entre colunas fixas
	// 501 não vaza para quem não vê o board (404 antes) nem para anônimos (401 antes)
	e.call("other_tenant", "POST", B+"/columns/"+c0+"/move", map[string]any{}).problem(t, 404, "not-found")
	e.call("", "POST", B+"/columns/"+c0+"/move", map[string]any{}).problem(t, 401, "unauthenticated")
	// board comum continua mutável
	b := e.board("livre")
	e.col(b, "x", "todo")
}

// TestMoveSeletorUnico: no máximo UM entre before_id/after_id/position (dois => 422); nenhum => fim.
func TestMoveSeletorUnico(t *testing.T) {
	e := newEnv(t)
	b := e.board("seletor")
	col := e.col(b, "T", "todo")
	id := map[string]string{}
	for _, n := range []string{"a", "b", "c"} {
		id[n] = e.card(b, col, n)
	}
	for _, body := range []map[string]any{
		{"before_id": id["b"], "after_id": id["c"]}, {"before_id": id["b"], "position": 0}, {"after_id": id["b"], "position": 0},
		{"before_id": id["b"], "after_id": id["c"], "position": 1},
	} {
		e.move(id["a"], body).problem(t, 422, "validation-error")
	}
	if got := e.titles(e.ids(b, col)); got != "abc" {
		t.Fatalf("422 não pode mover: %s", got)
	}
	e.move(id["a"], map[string]any{}).must(t, 200) // nenhum => fim da coluna
	if got := e.titles(e.ids(b, col)); got != "bca" {
		t.Errorf("fim da coluna: %s", got)
	}
	e.move(id["b"], nil).must(t, 200) // corpo ausente também é "fim"
	if got := e.titles(e.ids(b, col)); got != "cab" {
		t.Errorf("corpo ausente: %s", got)
	}
}

// TestMovePosition: position 0-based na coluna destino já sem o card; >= n => fim; inválidos => 422.
func TestMovePosition(t *testing.T) {
	e := newEnv(t)
	b := e.board("posicao")
	c1, c2 := e.col(b, "C1", "todo"), e.col(b, "C2", "doing")
	id := map[string]string{}
	for _, n := range []string{"a", "b", "c"} {
		id[n] = e.card(b, c1, n)
	}
	id["d"] = e.card(b, c2, "d")
	e.move(id["d"], map[string]any{"column_id": c1, "position": 1}).must(t, 200)
	if got := e.titles(e.ids(b, c1)); got != "adbc" {
		t.Errorf("entre colunas: %s", got)
	}
	e.move(id["a"], map[string]any{"position": 1}).must(t, 200) // própria coluna: sem 'a' = [d,b,c], índice 1
	if got := e.titles(e.ids(b, c1)); got != "dabc" {
		t.Errorf("própria coluna: %s", got)
	}
	e.move(id["c"], map[string]any{"position": 0}).must(t, 200)
	if got := e.titles(e.ids(b, c1)); got != "cdab" {
		t.Errorf("posição 0: %s", got)
	}
	e.move(id["c"], map[string]any{"position": 3}).must(t, 200) // n=3 sem o card => fim
	e.move(id["d"], map[string]any{"position": 99}).must(t, 200)
	if got := e.titles(e.ids(b, c1)); got != "abcd" {
		t.Errorf("position >= n: %s", got)
	}
	r := e.move(id["a"], map[string]any{"column_id": c2, "position": 0}).must(t, 200)
	if r.J["column_id"] != c2 {
		t.Errorf("column_id: %s", r.Raw)
	}
	for _, bad := range []any{-1, 1.5, "1", true} {
		e.move(id["b"], map[string]any{"position": bad}).problem(t, 422, "validation-error")
	}
	// position é equivalente a before/after do vizinho: ranks válidos e estritamente crescentes
	prev := ""
	for _, it := range e.call("rw", "GET", B+"/boards/"+b+"/cards?column_id="+c1, nil).items() {
		rk := it["rank"].(string)
		if rk <= prev || strings.HasSuffix(rk, "0") {
			t.Errorf("rank %q após %q", rk, prev)
		}
		prev = rk
	}
}

// TestMovePositionColunaEItem: position/fim também em POST /columns/{id}/move e /items/{id}/move.
func TestMovePositionColunaEItem(t *testing.T) {
	e := newEnv(t)
	b := e.board("pos-col")
	ca, cb, cc := e.col(b, "A", "todo"), e.col(b, "B", "doing"), e.col(b, "C", "done")
	names := func() string {
		var sb strings.Builder
		for _, it := range e.call("rw", "GET", B+"/boards/"+b+"/columns", nil).items() {
			sb.WriteString(it["name"].(string))
		}
		return sb.String()
	}
	e.call("rw", "POST", B+"/columns/"+cc+"/move", map[string]any{"position": 0}).must(t, 200)
	if got := names(); got != "CAB" {
		t.Errorf("coluna position 0: %s", got)
	}
	e.call("rw", "POST", B+"/columns/"+cc+"/move", map[string]any{"position": 1}).must(t, 200) // sem C = [A,B] -> A,C,B
	if got := names(); got != "ACB" {
		t.Errorf("coluna position 1: %s", got)
	}
	e.call("rw", "POST", B+"/columns/"+ca+"/move", map[string]any{}).must(t, 200) // fim
	if got := names(); got != "CBA" {
		t.Errorf("coluna fim: %s", got)
	}
	e.call("rw", "POST", B+"/columns/"+cb+"/move", map[string]any{"position": 0, "after_id": ca}).problem(t, 422, "validation-error")
	card := e.card(b, ca, "x")
	cl := e.mk("rw", B+"/cards/"+card+"/checklists", map[string]any{}).str("id")
	var it []string
	for _, tx := range []string{"i1", "i2", "i3"} {
		it = append(it, e.mk("rw", B+"/checklists/"+cl+"/items", map[string]any{"text": tx}).str("id"))
	}
	texts := func() string {
		var sb strings.Builder
		for _, x := range e.call("rw", "GET", B+"/checklists/"+cl+"/items", nil).items() {
			sb.WriteString(x["text"].(string))
		}
		return sb.String()
	}
	e.call("rw", "POST", B+"/items/"+it[2]+"/move", map[string]any{"position": 0}).must(t, 200)
	if got := texts(); got != "i3i1i2" {
		t.Errorf("item position 0: %s", got)
	}
	e.call("rw", "POST", B+"/items/"+it[2]+"/move", map[string]any{}).must(t, 200)
	if got := texts(); got != "i1i2i3" {
		t.Errorf("item fim: %s", got)
	}
	e.call("rw", "POST", B+"/items/"+it[0]+"/move", map[string]any{"position": 1, "before_id": it[2]}).problem(t, 422, "validation-error")
}

// TestOrderRevision: string opaca (hash dos ids vivos em ordem) que muda com pertença/ordem, é estável sem mudança
// e não mexe em version/etag/updated_at da coluna (stable).
func TestOrderRevision(t *testing.T) {
	e := newEnv(t)
	b := e.board("rev")
	c1, c2 := e.col(b, "C1", "todo"), e.col(b, "C2", "doing")
	r0 := e.rev(c1)
	if r0 != e.rev(c2) {
		t.Fatalf("colunas vazias têm a mesma revisão: %s vs %s", r0, e.rev(c2))
	}
	before := e.call("rw", "GET", B+"/columns/"+c1, nil).must(t, 200)
	a := e.card(b, c1, "a")
	r1 := e.rev(c1)
	if r1 == r0 || r1 != e.rev(c1) {
		t.Errorf("inserir muda; sem mudança permanece igual: %s -> %s", r0, r1)
	}
	bb := e.card(b, c1, "b")
	r2 := e.rev(c1)
	if r2 == r1 {
		t.Errorf("segunda inserção deve mudar")
	}
	e.move(a, map[string]any{"position": 1}).must(t, 200)
	r3 := e.rev(c1)
	if r3 == r2 {
		t.Errorf("reordenar deve mudar")
	}
	e.move(a, map[string]any{"position": 0}).must(t, 200)
	if e.rev(c1) != r2 { // hash sem estado: restaurar a ordem restaura o valor (consumidor não assume monotonia)
		t.Errorf("ordem restaurada => mesmo valor: %s vs %s", e.rev(c1), r2)
	}
	r1c, r2c := e.rev(c1), e.rev(c2)
	e.move(bb, map[string]any{"column_id": c2}).must(t, 200)
	if e.rev(c1) == r1c || e.rev(c2) == r2c {
		t.Errorf("mover entre colunas muda origem e destino")
	}
	r2c = e.rev(c2)
	e.del("rw", B+"/cards/"+bb).must(t, 204)
	if e.rev(c2) == r2c {
		t.Errorf("excluir card muda a coluna")
	}
	after := e.call("rw", "GET", B+"/columns/"+c1, nil).must(t, 200)
	if after.J["version"] != before.J["version"] || after.etag() != before.etag() || after.J["updated_at"] != before.J["updated_at"] {
		t.Errorf("order_revision não mexe em version/etag/updated_at (stable): %s -> %s", before.Raw, after.Raw)
	}
	if x := e.call("rw", "GET", B+"/columns/"+c1, nil, "If-None-Match", after.etag()); x.Status != 200 {
		t.Errorf("GET de coluna com If-None-Match não pode dar 304 (order_revision muda sem version++): %d", x.Status)
	}
	// stable: nunca Akanban-Reordered-Columns e nenhum item/evento de reorder
	tail := e.feedTail()
	x := e.move(a, map[string]any{"position": 0}).must(t, 200)
	if x.H.Get("Akanban-Reordered-Columns") != "" {
		t.Errorf("stable não emite Akanban-Reordered-Columns: %q", x.H.Get("Akanban-Reordered-Columns"))
	}
	items, _ := e.feedItems(tail)
	for _, it := range items {
		if it["op"] == "reorder" {
			t.Errorf("stable não emite reorder: %v", it)
		}
	}
}

// TestOrderConflict: Akanban-Expected-Order-Revision (string opaca) divergente com position => 409 sem aplicar.
func TestOrderConflict(t *testing.T) {
	e := newEnv(t)
	b := e.board("conflito")
	col := e.col(b, "C", "todo")
	a, c := e.card(b, col, "a"), e.card(b, col, "c")
	rev := e.rev(col)
	x := e.move(c, map[string]any{"position": 0}, "Akanban-Expected-Order-Revision", "stale-revision").problem(t, 409, "order-conflict")
	if x.J["current_order_revision"] != rev {
		t.Errorf("current_order_revision deve ser a string atual %q: %s", rev, x.Raw)
	}
	if got := e.titles(e.ids(b, col)); got != "ac" || e.rev(col) != rev {
		t.Errorf("409 não pode aplicar: %s rev=%s", got, e.rev(col))
	}
	e.move(c, map[string]any{"position": 0}, "Akanban-Expected-Order-Revision", rev).must(t, 200)
	if got := e.titles(e.ids(b, col)); got != "ca" {
		t.Errorf("aplicado: %s", got)
	}
	// o header não se aplica a before_id/after_id (§4.13.3)
	e.move(c, map[string]any{"after_id": a}, "Akanban-Expected-Order-Revision", "9999").must(t, 200)
	// 412 (If-Match do card) é avaliado antes do 409
	e.move(c, map[string]any{"position": 0}, "Akanban-Expected-Order-Revision", "9999", "If-Match", `"99"`).problem(t, 412, "version-conflict")
	// opaco: qualquer token imprimível é aceito (diverge => 409); vazio/gigante => 400
	e.move(c, map[string]any{"position": 0}, "Akanban-Expected-Order-Revision", "abc").problem(t, 409, "order-conflict")
	e.move(c, map[string]any{"position": 0}, "Akanban-Expected-Order-Revision", strings.Repeat("x", 300)).problem(t, 400, "validation-error")
	// replay idempotente do 200 não reavalia a revisão
	k := "idem-order-1"
	r1 := e.move(a, map[string]any{"position": 0}, "Idempotency-Key", k, "Akanban-Expected-Order-Revision", e.rev(col)).must(t, 200)
	r2 := e.move(a, map[string]any{"position": 0}, "Idempotency-Key", k, "Akanban-Expected-Order-Revision", "velha").must(t, 200)
	if r2.H.Get("Idempotent-Replayed") != "true" || string(r1.Raw) != string(r2.Raw) {
		t.Errorf("replay: %s vs %s", r1.Raw, r2.Raw)
	}
}

// TestMovePositionDesligada: move_position=false => position no corpo => 501; o header de revisão é aceito/ignorado.
func TestMovePositionDesligada(t *testing.T) {
	e := newEnv(t, func(c *appConfig) { c.Caps.MovePosition = false })
	b := e.board("sempos")
	col := e.col(b, "C", "todo")
	a, c := e.card(b, col, "a"), e.card(b, col, "c")
	e.move(c, map[string]any{"position": 0}).problem(t, 501, "capability-unsupported")
	e.call("rw", "POST", B+"/columns/"+col+"/move", map[string]any{"position": 0}).problem(t, 501, "capability-unsupported")
	e.move(c, map[string]any{"before_id": a}, "Akanban-Expected-Order-Revision", "12345").must(t, 200)
	d := e.call("", "GET", "/.well-known/akanban", nil).must(t, 200)
	if d.J["capabilities"].(map[string]any)["move_position"] != false {
		t.Errorf("discovery: %s", d.Raw)
	}
}
