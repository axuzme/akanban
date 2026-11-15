package app_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// derivedEnv sobe o servidor de referência no modo derived (ordem densa reescrita), via configuração.
func derivedEnv(t testing.TB) *env {
	return newEnv(t, func(c *appConfig) { c.Caps.RankStability = "derived" })
}

// rankOf devolve o rank e a version de um card.
func rankOf(e *env, id string) (string, float64) {
	r := e.call("rw", "GET", B+"/cards/"+id, nil).must(e.t, 200)
	return r.str("rank"), r.J["version"].(float64)
}

// reorderItems filtra os itens op:"reorder" do feed incremental a partir de um cursor.
func reorderItems(e *env, cur string) []map[string]any {
	var out []map[string]any
	items, _ := e.feedItems(cur)
	for _, it := range items {
		if it["op"] == "reorder" {
			out = append(out, it)
		}
	}
	return out
}

// TestDerivedDiscovery: rank dense-integer + rank_stability=derived + column.reordered anunciado (coerência §8.4.4b).
func TestDerivedDiscovery(t *testing.T) {
	e := derivedEnv(t)
	d := e.call("", "GET", "/.well-known/akanban", nil).must(t, 200)
	caps, _ := d.J["capabilities"].(map[string]any)
	if caps["rank"] != "dense-integer" || caps["rank_stability"] != "derived" || caps["sync"] != true || caps["move_position"] != true {
		t.Errorf("capabilities derived: %v", caps)
	}
	found := false
	for _, et := range d.J["event_types"].([]any) {
		found = found || et == "akanban.v1.column.reordered"
	}
	if !found {
		t.Errorf("column.reordered ausente de event_types")
	}
	sub, _ := e.sub("https://example.test/h", map[string]any{"event_types": []any{"akanban.v1.column.reordered"}})
	if sub == "" {
		t.Errorf("subscription em column.reordered deve ser aceita")
	}
}

// TestDerivedRanksDensos: ranks são base62 de largura 8 de 2*i+1 e reescritos 0..n-1 sem version++ dos irmãos.
func TestDerivedRanksDensos(t *testing.T) {
	e := derivedEnv(t)
	b := e.board("densa")
	col := e.col(b, "C", "todo")
	a, bb, c := e.card(b, col, "a"), e.card(b, col, "b"), e.card(b, col, "c")
	for i, id := range []string{a, bb, c} {
		if rk, _ := rankOf(e, id); rk != []string{"00000001", "00000003", "00000005"}[i] {
			t.Fatalf("rank denso %d: %q", i, rk)
		}
	}
	colBefore := e.call("rw", "GET", B+"/columns/"+col, nil).must(t, 200)
	time.Sleep(5 * time.Millisecond)
	r := e.move(c, map[string]any{"position": 0}).must(t, 200)
	if r.str("rank") != "00000001" || r.J["version"] != float64(2) {
		t.Errorf("movido: %s", r.Raw)
	}
	if got := r.H.Get("Akanban-Reordered-Columns"); got != col {
		t.Errorf("Akanban-Reordered-Columns = %q, quer %q", got, col)
	}
	for _, w := range []struct {
		id, rk string
	}{{a, "00000003"}, {bb, "00000005"}} { // irmãos deslocados: rank muda, version NÃO
		if rk, v := rankOf(e, w.id); rk != w.rk || v != 1 {
			t.Errorf("irmão %s: rank=%q version=%v (quer %q, 1)", w.id, rk, v, w.rk)
		}
	}
	if got := e.titles(e.ids(b, col)); got != "cab" {
		t.Errorf("ordem: %s", got)
	}
	colAfter := e.call("rw", "GET", B+"/columns/"+col, nil).must(t, 200)
	if colAfter.J["version"] != colBefore.J["version"] || colAfter.etag() != colBefore.etag() {
		t.Errorf("version/etag da coluna não mudam: %s -> %s", colBefore.Raw, colAfter.Raw)
	}
	if colAfter.str("updated_at") <= colBefore.str("updated_at") { // §7.13.4: updated_at avança com order_revision (derived)
		t.Errorf("updated_at da coluna deve avançar: %s -> %s", colBefore.str("updated_at"), colAfter.str("updated_at"))
	}
	if colAfter.J["order_revision"] == colBefore.J["order_revision"] {
		t.Errorf("order_revision deve mudar")
	}
	// polling enxerga a coluna (e NÃO os irmãos) em updated_since
	since := colBefore.str("updated_at")
	cols := e.call("rw", "GET", B+"/boards/"+b+"/columns?updated_since="+since, nil).must(t, 200).items()
	if len(cols) != 1 || cols[0]["id"] != col {
		t.Errorf("polling de colunas: %v", cols)
	}
}

// TestDerivedHeaderOrigemDestino: move entre colunas lista as colunas afetadas; operações sem move não têm header.
func TestDerivedHeaderOrigemDestino(t *testing.T) {
	e := derivedEnv(t)
	b := e.board("hdr")
	c1, c2 := e.col(b, "C1", "todo"), e.col(b, "C2", "doing")
	a, bb, c := e.card(b, c1, "a"), e.card(b, c1, "b"), e.card(b, c1, "c")
	d := e.card(b, c2, "d")
	cUpdated := e.call("rw", "GET", B+"/cards/"+c, nil).must(t, 200).str("updated_at")
	tail := e.feedTail()
	r := e.move(bb, map[string]any{"column_id": c2, "position": 0}).must(t, 200)
	got := strings.Split(r.H.Get("Akanban-Reordered-Columns"), ",")
	if len(got) != 2 || !(got[0] == c1 && got[1] == c2 || got[0] == c2 && got[1] == c1) {
		t.Errorf("header origem+destino: %q", r.H.Get("Akanban-Reordered-Columns"))
	}
	if e.titles(e.ids(b, c1)) != "ac" || e.titles(e.ids(b, c2)) != "bd" {
		t.Errorf("ordens: %s / %s", e.titles(e.ids(b, c1)), e.titles(e.ids(b, c2)))
	}
	// ADENDO 3 C1: a ORIGEM fica com lacuna, sem toque (rank 2*2+1 intacto, version e updated_at idem)
	if rk, v := rankOf(e, c); rk != "00000005" || v != 1 {
		t.Errorf("origem não pode ser tocada: rank=%q v=%v", rk, v)
	}
	if rk, _ := rankOf(e, a); rk != "00000001" {
		t.Errorf("origem não pode ser tocada (a): rank=%q", rk)
	}
	if upd := e.call("rw", "GET", B+"/cards/"+c, nil).must(t, 200).str("updated_at"); upd != cUpdated {
		t.Errorf("updated_at do irmão da origem mudou: %s -> %s", cUpdated, upd)
	}
	if rk, v := rankOf(e, d); rk != "00000003" || v != 1 {
		t.Errorf("destino deslocado: rank=%q v=%v", rk, v)
	}
	// feed: reorder para DESTINO e ORIGEM, ordered_ids completo de cada uma (origem = mesma ordem menos o card)
	got2 := map[string][]any{}
	for _, it := range reorderItems(e, tail) {
		got2[it["id"].(string)], _ = it["data"].(map[string]any)["ordered_ids"].([]any)
		if it["data"].(map[string]any)["order_revision"] != e.rev(it["id"].(string)) {
			t.Errorf("order_revision do reorder de %v diverge da coluna", it["id"])
		}
	}
	if o := got2[c1]; len(o) != 2 || o[0] != a || o[1] != c {
		t.Errorf("reorder da origem: %v", got2)
	}
	if o := got2[c2]; len(o) != 2 || o[0] != bb || o[1] != d {
		t.Errorf("reorder do destino: %v", got2)
	}
	// resposta de PATCH/GET não carrega o header
	if x := e.patch("rw", B+"/cards/"+a, map[string]any{"title": "a2"}).must(t, 200); x.H.Get("Akanban-Reordered-Columns") != "" {
		t.Errorf("header só em move")
	}
	// replay idempotente devolve o mesmo header
	k := "idem-derived-1"
	r1 := e.move(c, map[string]any{"column_id": c2}, "Idempotency-Key", k).must(t, 200)
	r2 := e.move(c, map[string]any{"column_id": c2}, "Idempotency-Key", k).must(t, 200)
	if r2.H.Get("Idempotent-Replayed") != "true" || r1.H.Get("Akanban-Reordered-Columns") != r2.H.Get("Akanban-Reordered-Columns") || r1.H.Get("Akanban-Reordered-Columns") == "" {
		t.Errorf("replay: %q vs %q", r1.H.Get("Akanban-Reordered-Columns"), r2.H.Get("Akanban-Reordered-Columns"))
	}
}

// TestDerivedFeedReorder: item op:"reorder" (resource column, ordered_ids completo) e ausência no snapshot.
func TestDerivedFeedReorder(t *testing.T) {
	e := derivedEnv(t)
	b := e.board("feed")
	col := e.col(b, "C", "todo")
	a, bb, c := e.card(b, col, "a"), e.card(b, col, "b"), e.card(b, col, "c")
	tail := e.feedTail()
	e.move(c, map[string]any{"before_id": a}).must(t, 200)
	items, _ := e.feedItems(tail)
	var moved, reorder map[string]any
	for _, it := range items {
		if it["id"] == c && it["op"] == "upsert" {
			moved = it
		}
		if it["op"] == "reorder" {
			reorder = it
		}
	}
	if moved == nil || reorder == nil {
		t.Fatalf("faltam itens (moved=%v reorder=%v) em %s", moved, reorder, jsonOf(items))
	}
	if reorder["resource"] != "column" || reorder["id"] != col {
		t.Errorf("reorder: %v", reorder)
	}
	data, _ := reorder["data"].(map[string]any)
	ids, _ := data["ordered_ids"].([]any)
	if len(ids) != 3 || ids[0] != c || ids[1] != a || ids[2] != bb {
		t.Errorf("ordered_ids deve ser a ordem COMPLETA: %v", data)
	}
	if data["order_revision"] != e.rev(col) {
		t.Errorf("order_revision no reorder: %v (coluna %s)", data["order_revision"], e.rev(col))
	}
	if reorder["seq"].(float64) <= moved["seq"].(float64) {
		t.Errorf("seq do reorder (%v) deve ser > seq do card.moved (%v)", reorder["seq"], moved["seq"])
	}
	// itens deslocados NÃO geram upsert próprio (sem version++)
	for _, it := range items {
		if (it["id"] == a || it["id"] == bb) && it["op"] == "upsert" {
			t.Errorf("irmão deslocado não gera upsert: %v", it)
		}
	}
	// o snapshot (sem cursor) é estado: não contém reorder
	if n := len(reorderItems(e, "")); n != 0 {
		t.Errorf("snapshot não pode ter reorder: %d", n)
	}
	// seq sem repetição e cursor continua consistente após o reorder
	seen := map[float64]bool{}
	all, _ := e.feedItems("")
	for _, it := range all {
		s := it["seq"].(float64)
		if seen[s] {
			t.Errorf("seq repetido %v", s)
		}
		seen[s] = true
	}
}

// TestDerivedExcluirCompacta: (nome histórico) ADENDO 3 C1: excluir/sair NÃO compacta a origem; ordem relativa preservada;
// só o destino é reescrito 0..n-1.
func TestDerivedExcluirCompacta(t *testing.T) {
	e := derivedEnv(t)
	b := e.board("compacta")
	col := e.col(b, "C", "todo")
	a, bb := e.card(b, col, "a"), e.card(b, col, "b")
	tail := e.feedTail()
	c := e.card(b, col, "c") // no fim: irmãos intactos
	if n := len(reorderItems(e, tail)); n != 0 {
		t.Errorf("criar no fim não gera reorder: %d", n)
	}
	e.del("rw", B+"/cards/"+a).must(t, 204)
	if rk, v := rankOf(e, bb); rk != "00000003" || v != 1 {
		t.Errorf("excluir não compacta: rank=%q v=%v", rk, v)
	}
	if got := e.titles(e.ids(b, col)); got != "bc" {
		t.Errorf("ordem relativa: %s", got)
	}
	// PATCH de column_id (equivale a move ao fim): origem com lacuna, reorder para origem e destino
	col2 := e.col(b, "C2", "doing")
	tail = e.feedTail()
	e.patch("rw", B+"/cards/"+bb, map[string]any{"column_id": col2}).must(t, 200)
	if rk, v := rankOf(e, c); rk != "00000005" || v != 1 {
		t.Errorf("origem do PATCH intacta: rank=%q v=%v", rk, v)
	}
	seen := map[string][]any{}
	for _, it := range reorderItems(e, tail) {
		seen[it["id"].(string)], _ = it["data"].(map[string]any)["ordered_ids"].([]any)
	}
	if o := seen[col]; len(o) != 1 || o[0] != c {
		t.Errorf("reorder da origem do PATCH: %v", seen)
	}
	if o := seen[col2]; len(o) != 1 || o[0] != bb {
		t.Errorf("reorder do destino do PATCH: %v", seen)
	}
	// move_cards_to + exclusão de coluna: destino fica denso
	e.card(b, col2, "x")
	g := e.call("rw", "GET", B+"/columns/"+col, nil).must(t, 200)
	e.call("rw", "DELETE", B+"/columns/"+col+"?move_cards_to="+col2, nil, "If-Match", g.etag()).must(t, 204)
	ids2 := e.ids(b, col2)
	for i, id := range ids2 {
		if rk, _ := rankOf(e, id); rk != []string{"00000001", "00000003", "00000005"}[i] {
			t.Errorf("destino denso após move_cards_to: %d %q", i, rk)
		}
	}
}

// TestDerivedWebhookReordered: evento column.reordered com ordered_ids/order_revision, akanbanseq == seq do reorder no feed.
func TestDerivedWebhookReordered(t *testing.T) {
	e := derivedEnv(t)
	e.startWorker()
	rc := newReceiver(t, ok200)
	_, secret := e.sub(rc.URL, nil)
	b := e.board("hook-reorder")
	col := e.col(b, "C", "todo")
	a, bb := e.card(b, col, "a"), e.card(b, col, "b")
	tail := e.feedTail()
	e.move(bb, map[string]any{"position": 0}).must(t, 200)
	var ev map[string]any
	eventually(t, 5*time.Second, "evento column.reordered", func() bool {
		for _, h := range rc.got() {
			var x map[string]any
			_ = json.Unmarshal(h.Body, &x)
			if x["type"] == "akanban.v1.column.reordered" && x["subject"] == col {
				if !verifyIndep(t, h, secret) {
					t.Error("assinatura inválida")
				}
				ev = x
				return true
			}
		}
		return false
	})
	data, _ := ev["data"].(map[string]any)
	ids, _ := data["ordered_ids"].([]any)
	if data["resource"] != "column" || data["id"] != col || data["board_id"] != b || len(ids) != 2 || ids[0] != bb || ids[1] != a {
		t.Errorf("data do evento: %v", data)
	}
	if data["order_revision"] != e.rev(col) || data["snapshot"] != nil {
		t.Errorf("order_revision/snapshot: %v", data)
	}
	ro := reorderItems(e, tail)
	if len(ro) != 1 || ev["akanbanseq"] != ro[0]["seq"] {
		t.Errorf("akanbanseq %v != seq do reorder %v", ev["akanbanseq"], ro)
	}
}

// TestDerivedPositionSemanticaIgual: position/before/after dão a mesma ordem que em stable (só o rank é denso).
func TestDerivedPositionSemanticaIgual(t *testing.T) {
	e := derivedEnv(t)
	b := e.board("semantica")
	c1, c2 := e.col(b, "C1", "todo"), e.col(b, "C2", "doing")
	id := map[string]string{}
	for _, n := range []string{"a", "b", "c"} {
		id[n] = e.card(b, c1, n)
	}
	id["d"] = e.card(b, c2, "d")
	e.move(id["d"], map[string]any{"column_id": c1, "position": 1}).must(t, 200)
	e.move(id["a"], map[string]any{"position": 1}).must(t, 200)
	e.move(id["c"], map[string]any{"position": 99}).must(t, 200)
	e.move(id["b"], map[string]any{"after_id": id["d"]}).must(t, 200)
	if got := e.titles(e.ids(b, c1)); got != "dbac" {
		t.Errorf("ordem final: %s", got)
	}
	prev := ""
	for _, x := range e.ids(b, c1) {
		rk, _ := rankOf(e, x)
		if len(rk) != 8 || rk <= prev {
			t.Errorf("ranks densos crescentes: %q após %q", rk, prev)
		}
		prev = rk
	}
	// vizinho de outra coluna => 422; Akanban-Expected-Order-Revision continua valendo
	e.move(id["a"], map[string]any{"before_id": "nada"}).problem(t, 422, "validation-error")
	e.move(id["a"], map[string]any{"position": 0}, "Akanban-Expected-Order-Revision", "stale").problem(t, 409, "order-conflict")
	// outras escopos (colunas do board) seguem estáveis: o header só fala de colunas de cards
	r := e.call("rw", "POST", B+"/columns/"+c2+"/move", map[string]any{"position": 0}).must(t, 200)
	if r.H.Get("Akanban-Reordered-Columns") != "" {
		t.Errorf("mover coluna não reordena cards: %q", r.H.Get("Akanban-Reordered-Columns"))
	}
}
