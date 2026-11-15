package checks

import (
	"net/http"
	"strings"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// cardsInCol lista os cards da coluna na ordem do servidor.
func cardsInCol(t *T, board, col string) []M {
	return listAll(t, t.E.RW, "/boards/"+board+"/cards?column_id="+col, 0)
}

// moveCard move e exige 200.
func moveCard(t *T, id string, body M) M {
	r := call(t, t.E.RW, http.MethodPost, "/cards/"+id+"/move", client.Opts{JSON: body})
	if r.Status != 200 {
		t.Fatalf("move %v: status %d (%.200s)", body, r.Status, r.Body)
	}
	return r.Map()
}

// validRank informa se s é um rank base62 canônico (sem '0' final).
func validRank(s string) bool {
	if s == "" || len(s) > 255 || strings.HasSuffix(s, "0") {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune(base62, c) {
			return false
		}
	}
	return true
}

// lcg é um gerador determinístico para o teste baseado em modelo.
type lcg uint64

func (l *lcg) n(m int) int {
	*l = *l*6364136223846793005 + 1442695040888963407
	return int((uint64(*l) >> 33) % uint64(m))
}

// rankChecks cobre ordenação por rank e os endpoints move (spec cap. 4).
func rankChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write", "rank") }
	return []runner.Check{
		w(chk("AK-RANK-001", "rank", 2, "§4.3, §4.5", "Cards anexados em sequência têm ranks estritamente crescentes (bytewise) e a listagem sai por (rank,id)", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "rk1")
			seedCards(t, b, cols[0], 5)
			list := cardsInCol(t, b, cols[0])
			t.Require(len(list) == 5, "esperava 5 cards, veio %d", len(list))
			frac := t.E.Disc.Caps()["rank"] == "fractional-index"
			for i, c := range list {
				rk := str(c, "rank")
				t.Expect(rk != "", "card sem rank")
				if frac {
					t.Expect(validRank(rk), "rank %q inválido (base62 canônico, sem '0' final)", rk)
				}
				if i > 0 {
					p := list[i-1]
					t.Expect(str(p, "rank") < rk || str(p, "rank") == rk && str(p, "id") < str(c, "id"), "ordem quebrada: %q,%q → %q,%q", str(p, "rank"), str(p, "id"), rk, str(c, "id"))
				}
			}
		})),
		w(chk("AK-RANK-002", "rank", 2, "§4.6.2", "move after_id / before_id posiciona exatamente; 200 com card (version+1)", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "rk2")
			c := seedCards(t, b, cols[0], 3) // A B C
			a := moveCard(t, c[0], M{"after_id": c[2]})
			t.Expect(num(a, "version") == 2, "version após move = %v", a["version"])
			t.Expect(jsonOf(ids(cardsInCol(t, b, cols[0]))) == jsonOf([]string{c[1], c[2], c[0]}), "após after_id: %v", ids(cardsInCol(t, b, cols[0])))
			moveCard(t, c[2], M{"before_id": c[1]})
			t.Expect(jsonOf(ids(cardsInCol(t, b, cols[0]))) == jsonOf([]string{c[2], c[1], c[0]}), "após before_id: %v", ids(cardsInCol(t, b, cols[0])))
		})),
		w(chk("AK-RANK-003", "rank", 2, "§4.6.2", "move só com column_id leva ao FIM da coluna destino e atualiza column_id", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "rk3")
			if len(cols) < 2 {
				t.Skipf("board sem 2 colunas")
			}
			c := seedCards(t, b, cols[0], 2)
			other := seedCards(t, b, cols[1], 2)
			m := moveCard(t, c[0], M{"column_id": cols[1]})
			t.Expect(str(m, "column_id") == cols[1], "column_id=%v", m["column_id"])
			t.Expect(jsonOf(ids(cardsInCol(t, b, cols[1]))) == jsonOf([]string{other[0], other[1], c[0]}), "destino: %v", ids(cardsInCol(t, b, cols[1])))
			t.Expect(jsonOf(ids(cardsInCol(t, b, cols[0]))) == jsonOf([]string{c[1]}), "origem: %v", ids(cardsInCol(t, b, cols[0])))
		})),
		w(chk("AK-RANK-004", "rank", 2, "§4.1", "Modelo: 25 moves pseudo-aleatórios; a ordem final do servidor == ordem do modelo", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "rk4")
			model := seedCards(t, b, cols[0], 6)
			g := lcg(42)
			for step := 0; step < 25; step++ {
				i, j := g.n(len(model)), g.n(len(model))
				if i == j {
					continue
				}
				mover, ref, before := model[i], model[j], g.n(2) == 0
				model = append(model[:i], model[i+1:]...)
				k := indexOf(model, ref)
				body := M{"after_id": ref}
				if before {
					body = M{"before_id": ref}
				} else {
					k++
				}
				moveCard(t, mover, body)
				model = append(model[:k], append([]string{mover}, model[k:]...)...)
			}
			got := ids(cardsInCol(t, b, cols[0]))
			t.Expect(jsonOf(got) == jsonOf(model), "ordem do servidor %v != modelo %v", got, model)
		})),
		w(chk("AK-RANK-005", "rank", 2, "§4.6.2", "move inválido (ref inexistente, ref = si mesmo, dois seletores) → 422 (ou 404) problem, sem alterar a ordem", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "rk5")
			c := seedCards(t, b, cols[0], 2)
			before := ids(cardsInCol(t, b, cols[0]))
			for _, body := range []M{{"before_id": "akconf-inexistente"}, {"after_id": c[0]}, {"before_id": c[1], "after_id": c[1]}} {
				r := call(t, t.E.RW, http.MethodPost, "/cards/"+c[0]+"/move", client.Opts{JSON: body})
				t.Expect(r.Status == 422 || r.Status == 404, "move %v: status %d", body, r.Status)
				t.Expect(r.IsProblemJSON(), "move %v: não é problem+json", body)
			}
			t.Expect(jsonOf(ids(cardsInCol(t, b, cols[0]))) == jsonOf(before), "ordem mudou após moves inválidos")
		})),
		w(chk("AK-RANK-006", "rank", 2, "§4.6.2", "move com If-Match defasado → 412 version-conflict", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "rk6")
			c := seedCards(t, b, cols[0], 2)
			moveCard(t, c[0], M{"after_id": c[1]})
			r := call(t, t.E.RW, http.MethodPost, "/cards/"+c[0]+"/move", client.Opts{JSON: M{"before_id": c[1]}, Header: map[string]string{"If-Match": `"1"`}})
			problem(t, r, 412, "version-conflict")
		})),
		needs(w(chk("AK-RANK-007", "rank", 2, "§4.6.3", "POST /columns/{id}/move reordena colunas", func(t *T) {
			t.Fixture()
			b := mkBoard(t, "rk7")
			var cs []string
			for _, cat := range []string{"todo", "doing", "done"} {
				cs = append(cs, str(create(t, t.E.RW, "/boards/"+str(b, "id")+"/columns", M{"name": t.E.Name(cat), "category": cat}), "id"))
			}
			r := call(t, t.E.RW, http.MethodPost, "/columns/"+cs[2]+"/move", client.Opts{JSON: M{"before_id": cs[0]}})
			wantStatus(t, r, 200)
			got := ids(listAll(t, t.E.RW, "/boards/"+str(b, "id")+"/columns", 0))
			t.Expect(len(got) >= 3 && jsonOf(got[len(got)-3:]) == jsonOf([]string{cs[2], cs[0], cs[1]}) || jsonOf(got) == jsonOf([]string{cs[2], cs[0], cs[1]}), "ordem das colunas %v", got)
		})), "columns", "columns_mutable"),
		needs(w(chk("AK-RANK-008", "rank", 2, "§4.6.3", "POST /items/{id}/move reordena itens de checklist", func(t *T) {
			t.Fixture()
			ck := create(t, t.E.RW, cardColl(t, "checklists"), M{"title": t.E.Name("rk8")})
			base := "/checklists/" + str(ck, "id") + "/items"
			var it []string
			for i := 0; i < 3; i++ {
				it = append(it, str(create(t, t.E.RW, base, M{"text": t.E.Name("i" + itoa(i))}), "id"))
			}
			r := call(t, t.E.RW, http.MethodPost, "/items/"+it[2]+"/move", client.Opts{JSON: M{"before_id": it[0]}})
			wantStatus(t, r, 200)
			t.Expect(jsonOf(ids(listAll(t, t.E.RW, base, 0))) == jsonOf([]string{it[2], it[0], it[1]}), "ordem dos itens %v", ids(listAll(t, t.E.RW, base, 0)))
		})), "checklists"),
	}
}

// indexOf devolve o índice de s em l (-1 se ausente).
func indexOf(l []string, s string) int {
	for i, x := range l {
		if x == s {
			return i
		}
	}
	return -1
}
