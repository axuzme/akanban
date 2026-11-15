package checks

import (
	"net/http"
	"strings"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// colRev lê o order_revision atual da coluna (GET /columns/{id}).
// O quê: exige string OPACA não vazia (ADENDO 3 C2) — nunca assume inteiro nem monotonia; o valor só é
// comparado por igualdade. Onde: checks de order_revision, position e rank_stability.
func colRev(t *T, col string) string {
	m, _ := getOK(t, t.E.RW, "/columns/"+col)
	v, isStr := m["order_revision"].(string)
	t.Require(isStr && v != "", "coluna sem order_revision string opaca não vazia: %.200s", jsonOf(m))
	return v
}

// orderIDs devolve os ids dos cards da coluna na ordem do servidor.
func orderIDs(t *T, board, col string) []string { return ids(cardsInCol(t, board, col)) }

// sameOrder compara duas listas de ids.
func sameOrder(a, b []string) bool { return jsonOf(a) == jsonOf(b) }

// twoCols cria um board fresco com ao menos 2 colunas ou pula o check.
func twoCols(t *T, tag string) (string, []string) {
	b, cols := freshBoard(t, tag)
	if len(cols) < 2 {
		t.Skipf("board sem 2 colunas")
	}
	return b, cols
}

// moveRaw faz POST move com cabeçalhos extras e devolve a resposta crua.
func moveRaw(t *T, path string, body M, hdr map[string]string) *client.Resp {
	return call(t, t.E.RW, http.MethodPost, path, client.Opts{JSON: body, Header: hdr})
}

// reorderedCols interpreta o cabeçalho Akanban-Reordered-Columns.
func reorderedCols(r *client.Resp) []string {
	h := strings.TrimSpace(r.Header.Get("Akanban-Reordered-Columns"))
	if h == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(h, ",") {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

// moveChecks cobre o corpo do move: um seletor, nenhum = fim, position absoluto (spec §4.6, §4.10, §4.12).
func moveChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write", "rank") }
	pos := func(c runner.Check) runner.Check { return needs(w(c), "move_position") }
	return []runner.Check{
		w(chk("AK-MOVE-001", "move", 2, "§4.6.2, §4.10", "move aceita EXATAMENTE um de before_id|after_id|position: dois seletores juntos → 422 validation-error e a ordem não muda", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "mv1")
			c := seedCards(t, b, cols[0], 3)
			before := orderIDs(t, b, cols[0])
			bodies := []M{{"before_id": c[1], "after_id": c[2]}}
			if t.E.Disc.Has("move_position") {
				bodies = append(bodies, M{"before_id": c[1], "position": 0}, M{"after_id": c[2], "position": 0}, M{"before_id": c[1], "after_id": c[2], "position": 0})
			}
			for _, body := range bodies {
				problem(t, moveRaw(t, "/cards/"+c[0]+"/move", body, nil), 422, "validation-error")
			}
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), before), "ordem mudou após move com dois seletores")
		})),
		w(chk("AK-MOVE-002", "move", 2, "§4.6.2, §4.12", "move sem seletor ({}) leva o card ao FIM da coluna (200, version+1)", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "mv2")
			c := seedCards(t, b, cols[0], 3) // A B C
			r := moveRaw(t, "/cards/"+c[0]+"/move", M{}, nil)
			wantStatus(t, r, 200)
			t.Expect(num(r.Map(), "version") == 2, "version após move = %v", r.Map()["version"])
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), []string{c[1], c[2], c[0]}), "após {}: %v (esperado B C A)", orderIDs(t, b, cols[0]))
		})),
		pos(chk("AK-MOVE-003", "move", 2, "§4.12.1, §4.12.4", "position absoluto 0-based na coluna destino SEM o card; position >= n → fim; entre colunas com column_id", func(t *T) {
			t.Fixture()
			b, cols := twoCols(t, "mv3")
			c := seedCards(t, b, cols[0], 3) // A B C
			moveCard(t, c[0], M{"position": 1})
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), []string{c[1], c[0], c[2]}), "A position 1 na própria coluna: %v (esperado B A C)", orderIDs(t, b, cols[0]))
			moveCard(t, c[2], M{"position": 0})
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), []string{c[2], c[1], c[0]}), "C position 0: %v (esperado C B A)", orderIDs(t, b, cols[0]))
			moveCard(t, c[2], M{"position": 99})
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), []string{c[1], c[0], c[2]}), "C position 99 (>= n) deve ir ao fim: %v (esperado B A C)", orderIDs(t, b, cols[0]))
			d := str(cardIn(t, b, cols[1], "dd"), "id")
			m := moveCard(t, d, M{"column_id": cols[0], "position": 1})
			t.Expect(str(m, "column_id") == cols[0], "column_id=%v", m["column_id"])
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), []string{c[1], d, c[0], c[2]}), "D de outra coluna com position 1: %v (esperado B D A C)", orderIDs(t, b, cols[0]))
			t.Expect(len(orderIDs(t, b, cols[1])) == 0, "coluna origem ainda tem cards")
		})),
		missing(w(chk("AK-MOVE-004", "move", 2, "§4.10, §8.3", "move_position não declarada: position no corpo → 501 capability-unsupported e a ordem não muda", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "mv4")
			c := seedCards(t, b, cols[0], 2)
			before := orderIDs(t, b, cols[0])
			problem(t, moveRaw(t, "/cards/"+c[0]+"/move", M{"position": 1}, nil), 501, "capability-unsupported")
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), before), "ordem mudou após position não suportado")
		})), "move_position"),
		pos(chk("AK-MOVE-005", "move", 2, "§4.12.1", "position inválida (negativa, fracionária, string) → 422 validation-error", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "mv5")
			c := seedCards(t, b, cols[0], 2)
			before := orderIDs(t, b, cols[0])
			for _, p := range []any{-1, 1.5, "1"} {
				problem(t, moveRaw(t, "/cards/"+c[0]+"/move", M{"position": p}, nil), 422, "validation-error")
			}
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), before), "ordem mudou após position inválida")
		})),
		needs(pos(chk("AK-MOVE-006", "move", 2, "§4.12.2", "POST /columns/{id}/move aceita position (escopo: colunas do board; >= n → fim)", func(t *T) {
			t.Fixture()
			b := mkBoard(t, "mv6")
			bid := str(b, "id")
			needMutable(t, b)
			var cs []string
			for _, cat := range []string{"todo", "doing", "done"} {
				cs = append(cs, str(create(t, t.E.RW, "/boards/"+bid+"/columns", M{"name": t.E.Name(cat), "category": cat}), "id"))
			}
			wantStatus(t, moveRaw(t, "/columns/"+cs[2]+"/move", M{"position": 0}, nil), 200)
			t.Expect(sameOrder(ids(listAll(t, t.E.RW, "/boards/"+bid+"/columns", 0)), []string{cs[2], cs[0], cs[1]}), "position 0: %v", ids(listAll(t, t.E.RW, "/boards/"+bid+"/columns", 0)))
			wantStatus(t, moveRaw(t, "/columns/"+cs[2]+"/move", M{"position": 99}, nil), 200)
			t.Expect(sameOrder(ids(listAll(t, t.E.RW, "/boards/"+bid+"/columns", 0)), []string{cs[0], cs[1], cs[2]}), "position 99: %v", ids(listAll(t, t.E.RW, "/boards/"+bid+"/columns", 0)))
		})), "columns", "columns_mutable"),
		needs(pos(chk("AK-MOVE-007", "move", 2, "§4.12.2", "POST /items/{id}/move aceita position (escopo: checklist; >= n → fim)", func(t *T) {
			t.Fixture()
			ck := create(t, t.E.RW, cardColl(t, "checklists"), M{"title": t.E.Name("mv7")})
			base := "/checklists/" + str(ck, "id") + "/items"
			var it []string
			for i := 0; i < 3; i++ {
				it = append(it, str(create(t, t.E.RW, base, M{"text": t.E.Name("i" + itoa(i))}), "id"))
			}
			wantStatus(t, moveRaw(t, "/items/"+it[2]+"/move", M{"position": 1}, nil), 200)
			t.Expect(sameOrder(ids(listAll(t, t.E.RW, base, 0)), []string{it[0], it[2], it[1]}), "position 1: %v", ids(listAll(t, t.E.RW, base, 0)))
			wantStatus(t, moveRaw(t, "/items/"+it[0]+"/move", M{"position": 99}, nil), 200)
			t.Expect(sameOrder(ids(listAll(t, t.E.RW, base, 0)), []string{it[2], it[1], it[0]}), "position 99: %v", ids(listAll(t, t.E.RW, base, 0)))
		})), "checklists"),
	}
}

// needMutable pula o check se o board (Board.columns_mutable efetivo) não aceita escrita de colunas.
func needMutable(t *T, board M) {
	if v, ok := board["columns_mutable"].(bool); ok && !v {
		t.Skipf("board com columns_mutable=false")
	}
}

// orderChecks cobre order_revision e o conflito de ordem (spec §4.13).
func orderChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write", "rank") }
	pos := func(c runner.Check) runner.Check { return needs(w(c), "move_position") }
	return []runner.Check{
		w(chk("AK-ORDER-001", "order", 2, "§4.13.1, §2.5", "Column.order_revision é string OPACA: MUDA quando a pertença/ordem muda (criar, mover dentro, mover entre colunas, excluir card) e é IGUAL se nada mudou; sem assumir inteiro nem monotonia", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "or1")
			r0 := colRev(t, cols[0])
			t.Expect(colRev(t, cols[0]) == r0, "order_revision muda sem escrita")
			c := seedCards(t, b, cols[0], 2)
			r1 := colRev(t, cols[0])
			t.Expect(r1 != r0, "criar card não mudou order_revision (%q)", r0)
			t.Expect(colRev(t, cols[0]) == r1, "order_revision mudou sem escrita (leitura repetida)")
			moveCard(t, c[0], M{"after_id": c[1]})
			r2 := colRev(t, cols[0])
			t.Expect(r2 != r1, "mover dentro da coluna não mudou order_revision (%q)", r1)
			if len(cols) > 1 {
				d0 := colRev(t, cols[1])
				moveCard(t, c[1], M{"column_id": cols[1]})
				t.Expect(colRev(t, cols[0]) != r2, "coluna ORIGEM não mudou order_revision ao perder card")
				t.Expect(colRev(t, cols[1]) != d0, "coluna DESTINO não mudou order_revision ao receber card")
			}
			r3 := colRev(t, cols[0])
			g, _ := getOK(t, t.E.RW, "/cards/"+c[0])
			wantStatus(t, del(t, t.E.RW, "/cards/"+c[0], etagOf(num(g, "version"))), 204)
			t.Expect(colRev(t, cols[0]) != r3, "excluir card não mudou order_revision")
			r4 := colRev(t, cols[0])
			problem(t, moveRaw(t, "/cards/"+c[1]+"/move", M{"before_id": c[1], "after_id": c[1]}, nil), 422, "validation-error")
			t.Expect(colRev(t, cols[0]) == r4, "move rejeitado alterou order_revision")
		})),
		w(chk("AK-ORDER-004", "order", 2, "§2.5", "Mudar só o order_revision NÃO incrementa a version (nem o ETag) da coluna", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "or4")
			before, r := getOK(t, t.E.RW, "/columns/"+cols[0])
			c := seedCards(t, b, cols[0], 2)
			moveCard(t, c[0], M{"after_id": c[1]})
			after, r2 := getOK(t, t.E.RW, "/columns/"+cols[0])
			t.Expect(str(after, "order_revision") != str(before, "order_revision"), "order_revision não mudou")
			t.Expect(num(after, "version") == num(before, "version") && r.ETag() == r2.ETag(), "version/ETag da coluna mudaram só por order_revision: %v→%v %s→%s", before["version"], after["version"], r.ETag(), r2.ETag())
		})),
		pos(chk("AK-ORDER-002", "order", 2, "§4.13.2", "Akanban-Expected-Order-Revision divergente → 409 order-conflict com current_order_revision, sem aplicar; reenvio com a revisão atual → 200", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "or2")
			c := seedCards(t, b, cols[0], 3) // A B C
			stale := colRev(t, cols[0])
			moveCard(t, c[2], M{"before_id": c[0]}) // muda a ordem: C A B
			cur := colRev(t, cols[0])
			t.Require(cur != stale, "order_revision não mudou após move (%q)", cur)
			before := orderIDs(t, b, cols[0])
			r := moveRaw(t, "/cards/"+c[0]+"/move", M{"position": 2}, map[string]string{"Akanban-Expected-Order-Revision": stale})
			m := problem(t, r, 409, "order-conflict")
			cs, isStr := m["current_order_revision"].(string)
			t.Expect(m != nil && isStr && cs == cur, "current_order_revision=%v (deve ser a string opaca %q)", m["current_order_revision"], cur)
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), before), "move com revisão divergente foi aplicado")
			g, _ := getOK(t, t.E.RW, "/cards/"+c[0])
			t.Expect(num(g, "version") == 1, "version do card mudou apesar do 409: %v", g["version"])
			ok := moveRaw(t, "/cards/"+c[0]+"/move", M{"position": 2}, map[string]string{"Akanban-Expected-Order-Revision": cur})
			wantStatus(t, ok, 200)
			t.Expect(sameOrder(orderIDs(t, b, cols[0]), []string{c[2], c[1], c[0]}), "reenvio com revisão atual: %v (esperado C B A)", orderIDs(t, b, cols[0]))
		})),
		pos(chk("AK-ORDER-003", "order", 2, "§4.13.4", "If-Match defasado (412 version-conflict) é avaliado ANTES de order-conflict (409)", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "or3")
			c := seedCards(t, b, cols[0], 2)
			stale := colRev(t, cols[0])
			moveCard(t, c[0], M{"after_id": c[1]}) // card c[0] v2 e revisão nova
			r := moveRaw(t, "/cards/"+c[0]+"/move", M{"position": 0}, map[string]string{"Akanban-Expected-Order-Revision": stale, "If-Match": `"1"`})
			problem(t, r, 412, "version-conflict")
		})),
		w(chk("AK-ORDER-005", "order", 2, "§4.13.3", "Akanban-Expected-Order-Revision não se aplica a before_id/after_id: cabeçalho defasado + after_id → 200", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "or5")
			c := seedCards(t, b, cols[0], 2)
			stale := colRev(t, cols[0])
			moveCard(t, c[1], M{"before_id": c[0]})
			r := moveRaw(t, "/cards/"+c[0]+"/move", M{"after_id": c[1]}, map[string]string{"Akanban-Expected-Order-Revision": stale})
			wantStatus(t, r, 200)
		})),
	}
}
