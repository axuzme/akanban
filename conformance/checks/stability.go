package checks

import (
	"strings"
	"time"

	"github.com/axuzme/akanban/conformance/runner"
)

// isStability devolve um Cond que só aplica o check quando rank_stability == want (default stable).
func isStability(want string) func(*runner.Discovery) string {
	return func(d *runner.Discovery) string {
		if got := d.Str("rank_stability", "stable"); got != want {
			return "rank_stability=" + got + " (check exige " + want + ")"
		}
		return ""
	}
}

// stab aplica needs e a condição de rank_stability.
func stab(c runner.Check, want string, n ...string) runner.Check {
	c = needs(c, append([]string{"write", "rank"}, n...)...)
	c.Cond = isStability(want)
	return c
}

// ranksOf devolve id→rank dos cards vivos da coluna.
func ranksOf(t *T, board string, cols ...string) map[string]string {
	out := map[string]string{}
	for _, col := range cols {
		for _, c := range cardsInCol(t, board, col) {
			out[str(c, "id")] = str(c, "rank")
		}
	}
	return out
}

// versionsOf devolve id→version dos cards da coluna.
func versionsOf(t *T, board string, col string) map[string]float64 {
	out := map[string]float64{}
	for _, c := range cardsInCol(t, board, col) {
		out[str(c, "id")] = num(c, "version")
	}
	return out
}

// changedCols devolve as colunas (entre cols) cujos irmãos (exceto mover) mudaram de rank entre before e after.
func changedCols(t *T, board string, cols []string, before map[string]string, mover string) []string {
	var out []string
	for _, col := range cols {
		for _, c := range cardsInCol(t, board, col) {
			id := str(c, "id")
			if old, had := before[id]; id != mover && had && old != str(c, "rank") {
				out = append(out, col)
				break
			}
		}
	}
	return out
}

// stabilityChecks cobre rank_stability stable|derived, Akanban-Reordered-Columns, op:"reorder" e column.reordered (spec §4.11).
func stabilityChecks() []runner.Check {
	return []runner.Check{
		stab(chk("AK-STAB-001", "rank_stability", 2, "§4.11", "stable: um move altera SÓ o rank do card movido — irmãos mantêm rank e version; sem Akanban-Reordered-Columns", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "st1")
			c := seedCards(t, b, cols[0], 5)
			steps := []M{{"id": c[4], "body": M{"before_id": c[0]}}, {"id": c[0], "body": M{"after_id": c[3]}}, {"id": c[2], "body": M{"after_id": c[4]}}}
			if t.E.Disc.Has("move_position") {
				steps = append(steps, M{"id": c[1], "body": M{"position": 0}})
			}
			if len(cols) > 1 {
				steps = append(steps, M{"id": c[3], "body": M{"column_id": cols[1]}})
			}
			for _, s := range steps {
				before := ranksOf(t, b, cols...)
				vers := versionsOf(t, b, cols[0])
				id := str(s, "id")
				r := moveRaw(t, "/cards/"+id+"/move", s["body"].(M), nil)
				wantStatus(t, r, 200)
				t.Expect(r.Header.Get("Akanban-Reordered-Columns") == "", "host stable emitiu Akanban-Reordered-Columns=%q", r.Header.Get("Akanban-Reordered-Columns"))
				after := ranksOf(t, b, cols...)
				for sib, rk := range before {
					t.Expect(sib == id || after[sib] == rk, "irmão %s mudou de rank num move de %s: %q → %q", sib, id, rk, after[sib])
				}
				for sib, v := range versionsOf(t, b, cols[0]) {
					t.Expect(sib == id || vers[sib] == 0 || vers[sib] == v, "irmão %s teve version++ (%v → %v)", sib, vers[sib], v)
				}
			}
		}), "stable"),
		stab(chk("AK-STAB-002", "rank_stability", 2, "§4.11.2(a)", "derived: o move devolve Akanban-Reordered-Columns listando a coluna DESTINO e, em move entre colunas, também a ORIGEM (pertença mudou), além de toda coluna cujos irmãos mudaram de rank; não exige densidade", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "st2")
			c := seedCards(t, b, cols[0], 3) // A B C
			before := ranksOf(t, b, cols...)
			r := moveRaw(t, "/cards/"+c[2]+"/move", M{"before_id": c[0]}, nil)
			wantStatus(t, r, 200)
			got := reorderedCols(r)
			t.Expect(hasStr(got, cols[0]), "coluna destino %s ausente de Akanban-Reordered-Columns=%v", cols[0], got)
			for _, col := range changedCols(t, b, cols, before, c[2]) {
				t.Expect(hasStr(got, col), "coluna %s teve irmãos reordenados e não está em Akanban-Reordered-Columns=%v", col, got)
			}
			if len(cols) > 1 {
				x := seedCards(t, b, cols[1], 2) // X Y na coluna 1
				before = ranksOf(t, b, cols...)
				r = moveRaw(t, "/cards/"+x[0]+"/move", M{"column_id": cols[0], "before_id": c[2]}, nil)
				wantStatus(t, r, 200)
				got = reorderedCols(r)
				t.Expect(hasStr(got, cols[0]), "coluna DESTINO %s ausente de Akanban-Reordered-Columns=%v", cols[0], got)
				t.Expect(hasStr(got, cols[1]), "coluna ORIGEM %s ausente de Akanban-Reordered-Columns=%v (a pertença/order_revision dela mudou)", cols[1], got)
				for _, col := range changedCols(t, b, cols, before, x[0]) {
					t.Expect(hasStr(got, col), "coluna %s mudou e não está em Akanban-Reordered-Columns=%v", col, got)
				}
			}
			for _, col := range got {
				t.Expect(hasStr(cols, col), "Akanban-Reordered-Columns cita coluna %q que não é do board", col)
			}
		}), "derived"),
		stab(chk("AK-STAB-003", "rank_stability", 3, "§4.11.2(b), §7.7.2.8", "derived + feed: o move gera item op:\"reorder\" (resource column, id=coluna, version null, data.ordered_ids COMPLETO na nova ordem) e nenhum upsert dos irmãos deslocados", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "st3")
			c := seedCards(t, b, cols[0], 3) // A B C
			fr := walkFeed(t, "", 200)
			if fr.cursor == "" {
				t.Skipf("feed sem cursor de continuação no fim: não verificável")
			}
			moveCard(t, c[2], M{"before_id": c[0]})
			want := orderIDs(t, b, cols[0])
			got := walkFeed(t, fr.cursor, 200).items
			var re M
			for _, it := range got {
				if str(it, "op") == "reorder" && str(it, "id") == cols[0] {
					re = it
				}
				if str(it, "op") == "upsert" && str(it, "resource") == "card" && (str(it, "id") == c[0] || str(it, "id") == c[1]) {
					t.Errorf("irmão deslocado %s gerou upsert no feed (deveria só reorder, §4.11.4)", str(it, "id"))
				}
			}
			t.Require(re != nil, "feed sem item op:\"reorder\" da coluna após move em host derived")
			t.Expect(str(re, "resource") == "column" && re["version"] == nil && num(re, "seq") > 0, "item reorder: %.250s", jsonOf(re))
			t.Expect(sameOrder(strList(obj(re, "data")["ordered_ids"]), want), "ordered_ids %v != ordem da coluna %v (deve ser COMPLETO)", obj(re, "data")["ordered_ids"], want)
			if len(cols) < 2 {
				return
			}
			x := seedCards(t, b, cols[1], 3) // X Y Z
			fr = walkFeed(t, "", 200)
			moveCard(t, x[1], M{"column_id": cols[0], "before_id": c[0]})
			wantDst, wantSrc := orderIDs(t, b, cols[0]), orderIDs(t, b, cols[1])
			byCol := map[string]M{}
			for _, it := range walkFeed(t, fr.cursor, 200).items {
				if str(it, "op") == "reorder" {
					byCol[str(it, "id")] = it
				}
			}
			t.Require(byCol[cols[0]] != nil && byCol[cols[1]] != nil, "move entre colunas: reorder deve existir para DESTINO e ORIGEM (veio %v)", len(byCol))
			t.Expect(sameOrder(strList(obj(byCol[cols[0]], "data")["ordered_ids"]), wantDst), "reorder do destino: %v != %v", obj(byCol[cols[0]], "data")["ordered_ids"], wantDst)
			t.Expect(sameOrder(strList(obj(byCol[cols[1]], "data")["ordered_ids"]), wantSrc), "reorder da origem: %v != %v (ordem relativa menos o card)", obj(byCol[cols[1]], "data")["ordered_ids"], wantSrc)
		}), "derived", "sync"),
		stab(chk("AK-STAB-004", "rank_stability", 3, "§4.11.2(b), §6.3.2", "derived + webhooks: evento column.reordered (subject=coluna, data.ordered_ids completo, sem snapshot) com o mesmo akanbanseq do item reorder do feed", func(t *T) {
			t.Fixture()
			recv(t)
			b, cols := freshBoard(t, "st4")
			c := seedCards(t, b, cols[0], 3)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			fr := walkFeed(t, "", 200)
			moveCard(t, c[2], M{"before_id": c[0]})
			want := orderIDs(t, b, cols[0])
			ev, _ := waitEvent(t, s, 20*time.Second, evOf("column.reordered", cols[0]))
			envelope(t, ev)
			d := obj(ev, "data")
			t.Expect(str(ev, "type") == "akanban.v1.column.reordered" && str(d, "resource") == "column" && str(d, "id") == cols[0], "evento: %.250s", jsonOf(ev))
			t.Expect(sameOrder(strList(d["ordered_ids"]), want), "ordered_ids %v != %v", d["ordered_ids"], want)
			t.Expect(d["snapshot"] == nil, "column.reordered não tem snapshot")
			var seq float64
			for _, it := range walkFeed(t, fr.cursor, 200).items {
				if str(it, "op") == "reorder" && str(it, "id") == cols[0] {
					seq = num(it, "seq")
				}
			}
			t.Expect(seq > 0 && num(ev, "akanbanseq") == seq, "akanbanseq do evento (%v) != seq do item reorder (%v)", ev["akanbanseq"], seq)
		}), "derived", "sync", "webhooks"),
		stab(chk("AK-STAB-006", "rank_stability", 2, "§4.11.1, §4.11.2", "derived: após move entre colunas a coluna DESTINO tem ranks ordenados (base62 de 2*i+1 se dense-integer) e a ORIGEM preserva a ordem relativa SEM nenhum rank reescrito (lacunas aceitas, densidade não exigida)", func(t *T) {
			t.Fixture()
			b, cols := twoCols(t, "st6")
			a := seedCards(t, b, cols[0], 4) // A B C D
			x := seedCards(t, b, cols[1], 3) // X Y Z
			srcBefore := ranksOf(t, b, cols[1])
			r := moveRaw(t, "/cards/"+x[1]+"/move", M{"column_id": cols[0], "before_id": a[1]}, nil)
			wantStatus(t, r, 200)
			wantDst := []string{a[0], x[1], a[1], a[2], a[3]}
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), wantDst), "destino: %v (esperado A Y B C D)", orderIDs(t, b, cols[0]))
			ranksAscending(t, b, cols[0], t.E.Disc.Str("rank", "") == "dense-integer")
			t.Expect(sameOrder(orderIDs(t, b, cols[1]), []string{x[0], x[2]}), "origem perdeu a ordem relativa: %v (esperado X Z)", orderIDs(t, b, cols[1]))
			for id, old := range srcBefore {
				if id == x[1] {
					continue
				}
				t.Expect(ranksOf(t, b, cols[1])[id] == old, "origem: rank do irmão %s reescrito (%q → %q); lacunas devem ser aceitas, sem tocar a origem", id, old, ranksOf(t, b, cols[1])[id])
			}
			got := reorderedCols(r)
			t.Expect(hasStr(got, cols[0]) && hasStr(got, cols[1]), "Akanban-Reordered-Columns=%v deve listar destino e origem", got)
			moveCard(t, a[3], M{"before_id": a[0]}) // move dentro do destino: continua ordenado
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), []string{a[3], a[0], x[1], a[1], a[2]}), "mover dentro: %v", orderIDs(t, b, cols[0]))
			ranksAscending(t, b, cols[0], t.E.Disc.Str("rank", "") == "dense-integer")
		}), "derived"),
		stab(chk("AK-STAB-005", "rank_stability", 3, "§4.11.5", "stable + feed: nenhum item op:\"reorder\" e column.reordered não consta em event_types", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "st5")
			c := seedCards(t, b, cols[0], 3)
			fr := walkFeed(t, "", 200)
			moveCard(t, c[2], M{"before_id": c[0]})
			if fr.cursor != "" {
				for _, it := range walkFeed(t, fr.cursor, 200).items {
					t.Expect(str(it, "op") != "reorder", "host stable emitiu op:reorder: %.200s", jsonOf(it))
				}
			}
			t.Expect(!strings.Contains(jsonOf(t.E.Disc.Raw["event_types"]), "column.reordered"), "event_types declara column.reordered em host stable")
		}), "stable", "sync"),
	}
}

// strList converte []any em []string.
func strList(v any) []string {
	a, _ := v.([]any)
	out := make([]string, 0, len(a))
	for _, x := range a {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// hasStr informa se l contém s.
func hasStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// b62val decodifica base62 (0-9A-Za-z); ok=false com símbolo fora do alfabeto ou largura != 8.
func b62val(s string) (int, bool) {
	if len(s) != 8 {
		return 0, false
	}
	n := 0
	for _, c := range s {
		i := strings.IndexRune("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", c)
		if i < 0 {
			return 0, false
		}
		n = n*62 + i
	}
	return n, true
}

// ranksAscending exige ranks estritamente crescentes (bytewise) na ordem da listagem da coluna; se denseInt,
// o rank de fio é base62_fixed_width_8(2*ordem+1) (spec 04 §4.9.1): exige valor decodificado == 2*i+1 (0-based).
// Onde: AK-STAB-006.
func ranksAscending(t *T, board, col string, denseInt bool) {
	cs := cardsInCol(t, board, col)
	for i, c := range cs {
		rk := str(c, "rank")
		if i > 0 {
			t.Expect(str(cs[i-1], "rank") < rk, "coluna %s: ranks não estritamente crescentes (%q, %q)", col, str(cs[i-1], "rank"), rk)
		}
		if denseInt {
			v, ok := b62val(rk)
			t.Expect(ok && v == 2*i+1, "coluna destino dense-integer: rank[%d]=%q deve ser base62_fixed_width_8(2*%d+1)", i, rk, i)
		}
	}
}
