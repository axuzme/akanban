package app_test

import (
	"context"
	"strings"
	"testing"
)

// order devolve os títulos dos cards de uma coluna na ordem da listagem.
func (e *env) order(board, col string) []string {
	var out []string
	for _, it := range e.call("rw", "GET", B+"/boards/"+board+"/cards?column_id="+col, nil).must(e.t, 200).items() {
		out = append(out, it["title"].(string))
	}
	return out
}

// TestMoveRank: move relativo estável, entre colunas, adjacência e referências inválidas.
func TestMoveRank(t *testing.T) {
	e := newEnv(t)
	b := e.board("move")
	todo, done := e.col(b, "T", "todo"), e.col(b, "D", "done")
	id := map[string]string{}
	for _, n := range []string{"a", "b", "c", "d"} {
		id[n] = e.card(b, todo, n)
	}
	mv := func(card string, body map[string]any) *res {
		return e.call("rw", "POST", B+"/cards/"+card+"/move", body)
	}
	mv(id["d"], map[string]any{"before_id": id["b"]}).must(t, 200)
	if got := strings.Join(e.order(b, todo), ""); got != "adbc" {
		t.Fatalf("antes: %s", got)
	}
	mv(id["a"], map[string]any{"after_id": id["c"]}).must(t, 200)
	if got := strings.Join(e.order(b, todo), ""); got != "dbca" {
		t.Fatalf("depois: %s", got)
	}
	mv(id["b"], map[string]any{"after_id": id["d"], "before_id": id["c"]}).problem(t, 422, "validation-error") // seletor único
	mv(id["b"], map[string]any{"after_id": id["d"]}).must(t, 200)
	mv(id["b"], map[string]any{"after_id": id["b"]}).problem(t, 422, "validation-error")
	mv(id["b"], map[string]any{"after_id": "inexistente"}).problem(t, 422, "validation-error")
	mv(id["b"], map[string]any{}).must(t, 200) // nenhum seletor = fim da coluna
	r := mv(id["c"], map[string]any{"column_id": done}).must(t, 200)
	if r.J["column_id"] != done || r.J["completed_at"] == nil || r.J["version"] != float64(2) {
		t.Errorf("done: %s", r.Raw)
	}
	mv(id["c"], map[string]any{"column_id": done, "after_id": id["d"]}).problem(t, 422, "validation-error") // d fora da coluna destino
	r = mv(id["c"], map[string]any{"column_id": todo}).must(t, 200)
	if r.J["completed_at"] != nil {
		t.Errorf("completed_at deveria limpar: %s", r.Raw)
	}
	g := e.call("rw", "GET", B+"/cards/"+id["c"], nil)
	if g.etag() != r.etag() {
		t.Errorf("etag do move %s != %s", r.etag(), g.etag())
	}
	// PATCH com column_id equivale a move ao fim
	p := e.patch("rw", B+"/cards/"+id["d"], map[string]any{"column_id": done}).must(t, 200)
	if p.J["column_id"] != done || p.J["completed_at"] == nil {
		t.Errorf("patch column: %s", p.Raw)
	}
	// 40 inserções na mesma fresta: ordem preservada e ranks válidos
	first := e.card(b, todo, "z0")
	for i := 0; i < 40; i++ {
		mv(e.card(b, todo, "zz"), map[string]any{"before_id": first}).must(t, 200)
	}
	items := e.call("rw", "GET", B+"/boards/"+b+"/cards?column_id="+todo+"&limit=200", nil).items()
	prev := ""
	for _, it := range items {
		rk := it["rank"].(string)
		if rk <= prev || strings.HasSuffix(rk, "0") {
			t.Fatalf("rank fora de ordem/inválido: %q após %q", rk, prev)
		}
		prev = rk
	}
}

// TestRebalance: rank longo (>64) dispara rebalanceamento preservando a ordem.
func TestRebalance(t *testing.T) {
	e := newEnv(t)
	b := e.board("rebal")
	todo := e.col(b, "T", "todo")
	a, c := e.card(b, todo, "a"), e.card(b, todo, "c")
	long := strings.Repeat("z", 70) + "V"
	if _, err := e.pool.Exec(context.Background(), `UPDATE resources SET rank=$1 WHERE id=$2`, long, a); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE resources SET rank=$1 WHERE id=$2`, long+"W", c); err != nil {
		t.Fatal(err)
	}
	n := e.card(b, todo, "n")
	e.call("rw", "POST", B+"/cards/"+n+"/move", map[string]any{"after_id": a}).must(t, 200)
	if got := strings.Join(e.order(b, todo), ""); got != "anc" {
		t.Fatalf("ordem após rebalance: %s", got)
	}
	for _, it := range e.call("rw", "GET", B+"/boards/"+b+"/cards", nil).items() {
		if len(it["rank"].(string)) > 64 {
			t.Errorf("rank ainda longo: %v", it["rank"])
		}
	}
}

// TestTombstonePrivacidade: DELETE esvazia conteúdo, GET 404, listagem omite, include_deleted mínimo, idempotente.
func TestTombstonePrivacidade(t *testing.T) {
	e := newEnv(t)
	b := e.board("tomb")
	c := e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "segredo pessoal", "description": "dado", "column_id": e.col(b, "T", "todo"),
		"external_refs": []any{map[string]any{"system": "trello", "id": "t1"}}}).str("id")
	e.del("rw", B+"/cards/"+c).must(t, 204)
	e.call("rw", "GET", B+"/cards/"+c, nil).problem(t, 404, "not-found")
	e.call("rw", "DELETE", B+"/cards/"+c, nil).must(t, 204)
	e.call("rw", "DELETE", B+"/cards/"+c, nil, "If-Match", `"99"`).must(t, 204)
	e.call("rw", "DELETE", B+"/cards/naoexiste", nil, "If-Match", `"1"`).problem(t, 404, "not-found")
	if n := len(e.call("rw", "GET", B+"/boards/"+b+"/cards", nil).items()); n != 0 {
		t.Errorf("listagem deveria omitir: %d", n)
	}
	inc := e.call("rw", "GET", B+"/boards/"+b+"/cards?include_deleted=true", nil).must(t, 200).items()
	if len(inc) != 1 || len(inc[0]) != 4 || inc[0]["version"] != float64(2) || inc[0]["resource"] != "card" || inc[0]["deleted_at"] == nil {
		t.Errorf("tombstone mínimo: %v", inc)
	}
	var data, title string
	if err := e.pool.QueryRow(context.Background(), `SELECT data::text, COALESCE(data->>'title','') FROM resources WHERE id=$1`, c).Scan(&data, &title); err != nil {
		t.Fatal(err)
	}
	if data != "{}" || title != "" {
		t.Errorf("conteúdo não apagado: %s", data)
	}
	// o external_ref segue reservado durante a retenção (409), sem expor quem o detém
	e.call("rw", "POST", B+"/boards/"+b+"/cards", map[string]any{"title": "n", "column_id": e.col(b, "T2", "todo"),
		"external_refs": []any{map[string]any{"system": "trello", "id": "t1"}}}).problem(t, 409, "conflict")
}

// TestCascataBoard: excluir o board gera tombstones em todos os filhos.
func TestCascataBoard(t *testing.T) {
	e := newEnv(t)
	b := e.board("casc")
	col := e.col(b, "T", "todo")
	c := e.card(b, col, "x")
	cl := e.mk("rw", B+"/cards/"+c+"/checklists", map[string]any{}).str("id")
	e.mk("rw", B+"/checklists/"+cl+"/items", map[string]any{"text": "i"})
	e.mk("rw", B+"/cards/"+c+"/comments", map[string]any{"body": "k"})
	e.del("rw", B+"/boards/"+b).must(t, 204)
	var live int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM resources WHERE board_id=$1 AND deleted_at IS NULL`, b).Scan(&live); err != nil || live != 0 {
		t.Errorf("filhos vivos: %d %v", live, err)
	}
	e.call("rw", "GET", B+"/cards/"+c, nil).problem(t, 404, "not-found")
	e.call("rw", "GET", B+"/boards/"+b, nil).problem(t, 404, "not-found")
}

// TestExternalRefs: unicidade atômica, filtro, substituição e system repetido.
func TestExternalRefs(t *testing.T) {
	e := newEnv(t)
	b := e.board("refs")
	col := e.col(b, "T", "todo")
	ref := func(sys, id string) []any {
		return []any{map[string]any{"system": sys, "id": id, "url": "https://x.example.test/" + id}}
	}
	c1 := e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "a", "column_id": col, "external_refs": ref("example-crm", "t:1")}).str("id")
	e.call("rw", "POST", B+"/boards/"+b+"/cards", map[string]any{"title": "b", "column_id": col, "external_refs": ref("example-crm", "t:1")}).problem(t, 409, "conflict")
	e.call("rw", "POST", B+"/boards/"+b+"/cards", map[string]any{"title": "b", "column_id": col,
		"external_refs": []any{map[string]any{"system": "a", "id": "1"}, map[string]any{"system": "a", "id": "2"}}}).problem(t, 422, "validation-error")
	e.call("rw", "POST", B+"/boards/"+b+"/cards", map[string]any{"title": "b", "column_id": col, "external_refs": ref("MAIÚSCULO", "1")}).problem(t, 422, "validation-error")
	f := e.call("rw", "GET", B+"/boards/"+b+"/cards?external_ref=example-crm:t:1", nil).must(t, 200).items()
	if len(f) != 1 || f[0]["id"] != c1 {
		t.Errorf("filtro: %v", f)
	}
	e.call("rw", "GET", B+"/boards/"+b+"/cards?external_ref=semdoispontos", nil).problem(t, 400, "validation-error")
	p := e.patch("rw", B+"/cards/"+c1, map[string]any{"external_refs": ref("trello", "9")}).must(t, 200)
	if len(p.J["external_refs"].([]any)) != 1 || p.J["version"] != float64(2) {
		t.Errorf("substituição: %s", p.Raw)
	}
	e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "reuso", "column_id": col, "external_refs": ref("example-crm", "t:1")}) // liberado após o PATCH
}

// TestSubcardsEDependencias: profundidade, ciclo de parent, dependência (self/ciclo/duplicata).
func TestSubcardsEDependencias(t *testing.T) {
	e := newEnv(t)
	b := e.board("subs")
	col := e.col(b, "T", "todo")
	root := e.card(b, col, "r")
	parent := root
	for i := 0; i < 5; i++ {
		parent = e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "s", "column_id": col, "parent_card_id": parent}).str("id")
	}
	e.call("rw", "POST", B+"/boards/"+b+"/cards", map[string]any{"title": "fundo", "column_id": col, "parent_card_id": parent}).problem(t, 422, "validation-error")
	e.patch("rw", B+"/cards/"+root, map[string]any{"parent_card_id": parent}).problem(t, 422, "validation-error") // ciclo
	a, c, d := e.card(b, col, "a"), e.card(b, col, "c"), e.card(b, col, "d")
	dep := func(from, to string) *res {
		return e.call("rw", "POST", B+"/cards/"+from+"/dependencies", map[string]any{"depends_on_card_id": to})
	}
	dep(a, a).problem(t, 422, "dependency-cycle")
	dep(a, c).must(t, 201)
	dep(a, c).problem(t, 409, "conflict")
	dep(c, d).must(t, 201)
	dep(d, a).problem(t, 422, "dependency-cycle")
	dep(a, "naoexiste").problem(t, 422, "validation-error")
	deps := e.call("rw", "GET", B+"/cards/"+a+"/dependencies", nil).items()
	if len(deps) != 1 || deps[0]["type"] != "finish_to_start" {
		t.Errorf("deps: %v", deps)
	}
	e.call("rw", "DELETE", B+"/dependencies/"+deps[0]["id"].(string), nil, "If-Match", `"1"`).must(t, 204)
	// excluir card do qual outros dependem => 409 has-dependents; cascade=true remove as arestas que o referenciam
	e.del("rw", B+"/cards/"+d).problem(t, 409, "has-dependents")
	e.call("rw", "DELETE", B+"/cards/"+d+"?cascade=true", nil, "If-Match", `"1"`).must(t, 204)
	if n := len(e.call("rw", "GET", B+"/cards/"+c+"/dependencies", nil).items()); n != 0 {
		t.Errorf("dependência órfã: %d", n)
	}
	// excluir pai com subcards => 409 has-dependents; cascade=true apaga os subcards em cascata
	e.del("rw", B+"/cards/"+root).problem(t, 409, "has-dependents")
	e.call("rw", "DELETE", B+"/cards/"+root+"?cascade=true", nil, "If-Match", `"1"`).must(t, 204)
	e.call("rw", "GET", B+"/cards/"+parent, nil).problem(t, 404, "not-found")
}

// TestCustomFields: todos os tipos, erros com pointer, remoção de opção limpa valores, delete limpa cards.
func TestCustomFields(t *testing.T) {
	e := newEnv(t)
	b := e.board("cf")
	col := e.col(b, "T", "todo")
	mkf := func(n, typ string, extra ...any) string {
		body := map[string]any{"name": n, "type": typ}
		if len(extra) > 0 {
			body["options"] = extra[0]
		}
		return e.mk("rw", B+"/boards/"+b+"/custom-fields", body).str("id")
	}
	opts := []any{map[string]any{"label": "A"}, map[string]any{"label": "B"}}
	f := map[string]string{"text": mkf("t", "text"), "number": mkf("n", "number"), "date": mkf("d", "date"), "checkbox": mkf("c", "checkbox"),
		"url": mkf("u", "url"), "select": mkf("s", "select", opts), "multi": mkf("m", "multiselect", opts), "user": mkf("p", "user")}
	e.call("rw", "POST", B+"/boards/"+b+"/custom-fields", map[string]any{"name": "t", "type": "text"}).problem(t, 409, "conflict")
	e.call("rw", "POST", B+"/boards/"+b+"/custom-fields", map[string]any{"name": "x", "type": "select"}).problem(t, 422, "validation-error")
	e.call("rw", "POST", B+"/boards/"+b+"/custom-fields", map[string]any{"name": "y", "type": "text", "options": opts}).problem(t, 422, "validation-error")
	sel := e.call("rw", "GET", B+"/boards/"+b+"/custom-fields", nil).items()
	var o1, o2 string
	for _, it := range sel {
		if it["id"] == f["select"] {
			os := it["options"].([]any)
			o1, o2 = os[0].(map[string]any)["id"].(string), os[1].(map[string]any)["id"].(string)
		}
	}
	var m1, m2 string
	for _, it := range sel {
		if it["id"] == f["multi"] {
			os := it["options"].([]any)
			m1, m2 = os[0].(map[string]any)["id"].(string), os[1].(map[string]any)["id"].(string)
		}
	}
	good := map[string]any{f["text"]: "x", f["number"]: 3.5, f["date"]: "2026-11-20", f["checkbox"]: true, f["url"]: "https://a.example.test",
		f["select"]: o1, f["multi"]: []any{m1, m2}, f["user"]: "prn-ana-tnt-a"}
	c := e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "k", "column_id": col, "custom_fields": good})
	cid := c.str("id")
	for fld, v := range map[string]any{f["number"]: "texto", f["checkbox"]: 1, f["select"]: "opt_inexistente", f["multi"]: []any{m1, m1}, f["user"]: "ninguem", f["url"]: "ftp://x", "idinexistente": 1} {
		r := e.patch("rw", B+"/cards/"+cid, map[string]any{"custom_fields": map[string]any{fld: v}}).problem(t, 422, "validation-error")
		if ptr := r.J["errors"].([]any)[0].(map[string]any)["pointer"]; ptr != "/custom_fields/"+fld {
			t.Errorf("pointer %v para %s", ptr, fld)
		}
	}
	p := e.patch("rw", B+"/cards/"+cid, map[string]any{"custom_fields": map[string]any{f["text"]: nil}}).must(t, 200)
	if _, has := p.J["custom_fields"].(map[string]any)[f["text"]]; has || len(p.J["custom_fields"].(map[string]any)) != 7 {
		t.Errorf("null deveria limpar só uma chave: %s", p.Raw)
	}
	e.call("rw", "PATCH", B+"/custom-fields/"+f["select"], map[string]any{"options": []any{map[string]any{"id": o2, "label": "B"}}}, "If-Match", `"1"`).must(t, 200)
	g := e.call("rw", "GET", B+"/cards/"+cid, nil).must(t, 200)
	cfs := g.J["custom_fields"].(map[string]any)
	if _, has := cfs[f["select"]]; has || len(cfs[f["multi"]].([]any)) != 2 {
		t.Errorf("opção removida deveria limpar select: %v", cfs)
	}
	e.call("rw", "PATCH", B+"/custom-fields/"+f["number"], map[string]any{"type": "text"}, "If-Match", `"1"`).problem(t, 422, "validation-error")
	e.call("rw", "DELETE", B+"/custom-fields/"+f["number"], nil, "If-Match", `"1"`).must(t, 204)
	if _, has := e.call("rw", "GET", B+"/cards/"+cid, nil).J["custom_fields"].(map[string]any)[f["number"]]; has {
		t.Error("campo excluído deveria sair dos cards")
	}
}

// TestChecklistItens: done_at derivado, versão do card intacta, move entre checklists do mesmo card.
func TestChecklistItens(t *testing.T) {
	e := newEnv(t)
	b := e.board("ck")
	c := e.card(b, e.col(b, "T", "todo"), "k")
	l1 := e.mk("rw", B+"/cards/"+c+"/checklists", map[string]any{"title": "um"}).str("id")
	l2 := e.mk("rw", B+"/cards/"+c+"/checklists", map[string]any{}).str("id")
	i1 := e.mk("rw", B+"/checklists/"+l1+"/items", map[string]any{"text": "a"}).str("id")
	i2 := e.mk("rw", B+"/checklists/"+l1+"/items", map[string]any{"text": "b"}).str("id")
	d := e.call("rw", "PATCH", B+"/items/"+i1, map[string]any{"done": true}, "If-Match", `"1"`).must(t, 200)
	if d.J["done"] != true || d.J["done_at"] == nil {
		t.Errorf("done_at: %s", d.Raw)
	}
	if v := e.call("rw", "GET", B+"/cards/"+c, nil).J["version"]; v != float64(1) {
		t.Errorf("version do card mudou: %v", v)
	}
	u := e.call("rw", "PATCH", B+"/items/"+i1, map[string]any{"done": false}, "If-Match", `"2"`).must(t, 200)
	if u.J["done_at"] != nil {
		t.Errorf("done_at deveria limpar: %s", u.Raw)
	}
	e.call("rw", "POST", B+"/items/"+i2+"/move", map[string]any{"before_id": i1}).must(t, 200)
	r := e.call("rw", "POST", B+"/items/"+i1+"/move", map[string]any{"checklist_id": l2}).must(t, 200)
	if r.J["checklist_id"] != l2 {
		t.Errorf("move: %s", r.Raw)
	}
	if n := len(e.call("rw", "GET", B+"/checklists/"+l1+"/items", nil).items()); n != 1 {
		t.Errorf("itens em l1: %d", n)
	}
	other := e.card(b, e.col(b, "T2", "todo"), "k2")
	l3 := e.mk("rw", B+"/cards/"+other+"/checklists", map[string]any{}).str("id")
	e.call("rw", "POST", B+"/items/"+i2+"/move", map[string]any{"checklist_id": l3}).problem(t, 422, "validation-error")
	e.call("rw", "POST", B+"/checklists/"+l1+"/items", map[string]any{"text": "x", "assignee": "ninguem"}).problem(t, 422, "validation-error")
}

// TestBoardArquivado: escrita nos filhos => 409 conflict; PATCH archived destrava.
func TestBoardArquivado(t *testing.T) {
	e := newEnv(t)
	b := e.board("arq")
	col := e.col(b, "T", "todo")
	c := e.card(b, col, "x")
	e.patch("rw", B+"/boards/"+b, map[string]any{"archived": true}).must(t, 200)
	e.call("rw", "POST", B+"/boards/"+b+"/cards", map[string]any{"title": "n", "column_id": col}).problem(t, 409, "conflict")
	e.call("rw", "PATCH", B+"/cards/"+c, map[string]any{"title": "n"}, "If-Match", `"1"`).problem(t, 409, "conflict")
	e.call("rw", "GET", B+"/cards/"+c, nil).must(t, 200)
	e.patch("rw", B+"/boards/"+b, map[string]any{"archived": false}).must(t, 200)
	e.call("rw", "PATCH", B+"/cards/"+c, map[string]any{"title": "n"}, "If-Match", `"1"`).must(t, 200)
}

// TestColunaEtiquetaDelete: coluna com cards => 409/move_cards_to; label removido dos cards.
func TestColunaEtiquetaDelete(t *testing.T) {
	e := newEnv(t)
	b := e.board("del")
	c1, c2 := e.col(b, "A", "todo"), e.col(b, "B", "doing")
	lab := e.mk("rw", B+"/boards/"+b+"/labels", map[string]any{"name": "L", "color": "#FF0000"})
	e.call("rw", "POST", B+"/boards/"+b+"/labels", map[string]any{"name": "l", "color": "red"}).problem(t, 409, "conflict")
	e.call("rw", "POST", B+"/boards/"+b+"/labels", map[string]any{"name": "z", "color": "chartreuse"}).problem(t, 422, "validation-error")
	card := e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "x", "column_id": c1, "label_ids": []any{lab.str("id")}}).str("id")
	g := e.call("rw", "GET", B+"/columns/"+c1, nil)
	e.call("rw", "DELETE", B+"/columns/"+c1, nil, "If-Match", g.etag()).problem(t, 409, "column-not-empty")
	e.call("rw", "DELETE", B+"/columns/"+c1+"?move_cards_to="+c1, nil, "If-Match", g.etag()).problem(t, 422, "validation-error")
	e.call("rw", "DELETE", B+"/columns/"+c1+"?move_cards_to="+c2, nil, "If-Match", g.etag()).must(t, 204)
	if got := e.call("rw", "GET", B+"/cards/"+card, nil); got.J["column_id"] != c2 || got.J["version"] != float64(2) {
		t.Errorf("card movido: %s", got.Raw)
	}
	e.call("rw", "DELETE", B+"/labels/"+lab.str("id"), nil, "If-Match", lab.etag()).must(t, 204)
	if got := e.call("rw", "GET", B+"/cards/"+card, nil); len(got.J["label_ids"].([]any)) != 0 || got.J["version"] != float64(3) {
		t.Errorf("label deveria sair do card: %s", got.Raw)
	}
	cols := e.call("rw", "GET", B+"/boards/"+b+"/columns", nil).items()
	e.call("rw", "POST", B+"/columns/"+cols[0]["id"].(string)+"/move", map[string]any{"after_id": "x"}).problem(t, 422, "validation-error")
}
