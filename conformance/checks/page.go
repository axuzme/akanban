package checks

import (
	"net/http"
	"net/url"
	"sort"
	"strconv"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// freshBoard cria um board de teste e devolve (boardID, ids das colunas em ordem de listagem).
// O quê: isola um escopo limpo de ranks/paginação. Onde: checks de page/rank.
func freshBoard(t *T, tag string) (string, []string) {
	b := mkBoard(t, tag)
	id := str(b, "id")
	cols := listAll(t, t.E.RW, "/boards/"+id+"/columns", 0)
	if len(cols) == 0 && t.E.Disc.Has("columns_mutable") {
		for _, cat := range []string{"todo", "doing", "done"} {
			create(t, t.E.RW, "/boards/"+id+"/columns", M{"name": t.E.Name(cat + itoa(next())), "category": cat})
		}
		cols = listAll(t, t.E.RW, "/boards/"+id+"/columns", 0)
	}
	t.Require(len(cols) > 0, "board novo sem coluna")
	return id, ids(cols)
}

// cardIn cria um card no board/coluna.
func cardIn(t *T, board, col, title string) M {
	return create(t, t.E.RW, "/boards/"+board+"/cards", M{"title": t.E.Name(title), "column_id": col})
}

// seedCards cria n cards na coluna e devolve ids em ordem de criação.
func seedCards(t *T, board, col string, n int) []string {
	var out []string
	for i := 0; i < n; i++ {
		out = append(out, str(cardIn(t, board, col, "p"+itoa(i)), "id"))
	}
	return out
}

// page lê uma página de listagem com limit/cursor.
func page(t *T, path string, limit int, cursor string) *client.Resp {
	q := url.Values{}
	if limit != 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	sep := "?"
	if len(path) > 0 && containsQ(path) {
		sep = "&"
	}
	return call(t, t.E.RW, http.MethodGet, path+sep+q.Encode(), client.Opts{})
}

// containsQ informa se o path já tem query.
func containsQ(p string) bool {
	for _, c := range p {
		if c == '?' {
			return true
		}
	}
	return false
}

// pageChecks cobre paginação keyset (spec §5.2-§5.3).
func pageChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write") }
	return []runner.Check{
		w(chk("AK-PAGE-001", "pagination", 1, "§5.2", "Página {items,next_cursor,has_more}, limit respeitado, X-Page-Limit efetivo, sem total", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "pg1")
			seedCards(t, b, cols[0], 5)
			r := page(t, "/boards/"+b+"/cards", 2, "")
			wantStatus(t, r, 200)
			m := r.Map()
			t.Expect(len(r.Items()) == 2, "items=%d, esperado 2", len(r.Items()))
			t.Expect(m["has_more"] == true && str(m, "next_cursor") != "", "has_more/next_cursor: %v / %v", m["has_more"], m["next_cursor"])
			t.Expect(r.Header.Get("X-Page-Limit") == "2", "X-Page-Limit=%q", r.Header.Get("X-Page-Limit"))
			_, hasTotal := m["total"]
			t.Expect(!hasTotal, "resposta expõe total")
		})),
		w(chk("AK-PAGE-002", "pagination", 1, "§5.3.2.5", "Percorrer páginas devolve todos os itens exatamente uma vez, em ordem estável; última página: has_more=false e next_cursor=null", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "pg2")
			want := seedCards(t, b, cols[0], 5)
			var got []string
			cursor := ""
			for i := 0; i < 10; i++ {
				r := page(t, "/boards/"+b+"/cards", 2, cursor)
				wantStatus(t, r, 200)
				got = append(got, ids(r.Items())...)
				m := r.Map()
				if m["has_more"] != true {
					t.Expect(m["next_cursor"] == nil, "última página com next_cursor=%v", m["next_cursor"])
					break
				}
				cursor = str(m, "next_cursor")
				t.Require(cursor != "", "has_more=true sem next_cursor")
			}
			g, w2 := append([]string{}, got...), append([]string{}, want...)
			sort.Strings(g)
			sort.Strings(w2)
			t.Expect(jsonOf(g) == jsonOf(w2), "ids paginados %v != criados %v", got, want)
			t.Expect(jsonOf(got) == jsonOf(want), "ordem de paginação difere da ordem de criação/rank: %v vs %v", got, want)
		})),
		chk("AK-PAGE-003", "pagination", 1, "§5.3.2.1", "limit acima de page_max é clampado (200) e X-Page-Limit informa o efetivo", func(t *T) {
			t.Fixture()
			pm := t.E.Disc.Limit("page_max", 200)
			r := page(t, "/workspaces/"+t.E.WID+"/boards", pm+1000, "")
			wantStatus(t, r, 200)
			t.Expect(r.Header.Get("X-Page-Limit") == strconv.Itoa(pm), "X-Page-Limit=%q, esperado %d", r.Header.Get("X-Page-Limit"), pm)
			t.Expect(len(r.Items()) <= pm, "items=%d > page_max", len(r.Items()))
			d := page(t, "/workspaces/"+t.E.WID+"/boards", 0, "")
			t.Expect(d.Header.Get("X-Page-Limit") == "50", "default X-Page-Limit=%q, esperado 50", d.Header.Get("X-Page-Limit"))
		}),
		chk("AK-PAGE-004", "pagination", 1, "§5.3.2.1", "limit ≤ 0 ou não numérico → 400 validation-error", func(t *T) {
			t.Fixture()
			for _, l := range []string{"0", "-1", "abc", "1.5"} {
				r := call(t, t.E.RW, http.MethodGet, "/workspaces/"+t.E.WID+"/boards?limit="+l, client.Opts{})
				problem(t, r, 400, "validation-error")
			}
		}),
		w(chk("AK-PAGE-005", "pagination", 1, "§5.3.2.3", "Cursor adulterado/lixo/de outra rota → 400 invalid-cursor", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "pg5")
			seedCards(t, b, cols[0], 3)
			r := page(t, "/boards/"+b+"/cards", 1, "")
			cur := str(r.Map(), "next_cursor")
			t.Require(cur != "", "sem next_cursor para adulterar")
			for _, bad := range []string{cur + "x", "x" + cur, cur[:len(cur)/2], "!!!", "AAAA"} {
				problem(t, page(t, "/boards/"+b+"/cards", 1, bad), 400, "invalid-cursor")
			}
			problem(t, page(t, "/workspaces/"+t.E.WID+"/boards", 1, cur), 400, "invalid-cursor")
		})),
		w(chk("AK-PAGE-006", "pagination", 1, "§5.3.2.6", "Inserção concorrente entre páginas: nenhum item original omitido ou duplicado", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "pg6")
			orig := seedCards(t, b, cols[0], 6)
			seen := map[string]int{}
			r := page(t, "/boards/"+b+"/cards", 2, "")
			for _, id := range ids(r.Items()) {
				seen[id]++
			}
			cursor := str(r.Map(), "next_cursor")
			extra := []string{str(cardIn(t, b, cols[0], "novo1"), "id"), str(cardIn(t, b, cols[0], "novo2"), "id")}
			for cursor != "" {
				r = page(t, "/boards/"+b+"/cards", 2, cursor)
				wantStatus(t, r, 200)
				for _, id := range ids(r.Items()) {
					seen[id]++
				}
				cursor = str(r.Map(), "next_cursor")
			}
			for _, id := range orig {
				t.Expect(seen[id] == 1, "item original %s visto %d vezes", id, seen[id])
			}
			for _, id := range extra {
				t.Expect(seen[id] <= 1, "item novo %s duplicado", id)
			}
		})),
		needs(w(chk("AK-PAGE-007", "pagination", 1, "§5.3.2.6", "Item inserido ANTES da chave do cursor não aparece nem desloca as páginas seguintes", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "pg7")
			orig := seedCards(t, b, cols[0], 4)
			r := page(t, "/boards/"+b+"/cards", 2, "")
			cursor := str(r.Map(), "next_cursor")
			first := ids(r.Items())
			n := cardIn(t, b, cols[0], "antes")
			mv := call(t, t.E.RW, http.MethodPost, "/cards/"+str(n, "id")+"/move", client.Opts{JSON: M{"before_id": first[0]}})
			t.Require(mv.Status == 200, "move para o início: status %d", mv.Status)
			rest := page(t, "/boards/"+b+"/cards", 2, cursor)
			wantStatus(t, rest, 200)
			t.Expect(jsonOf(ids(rest.Items())) == jsonOf(orig[2:4]), "páginas seguintes deslocadas: %v, esperado %v", ids(rest.Items()), orig[2:4])
		})), "rank"),
		w(chk("AK-PAGE-008", "pagination", 1, "§5.3.2.4", "Cursor reutilizado com filtros diferentes → 400 invalid-cursor", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "pg8")
			seedCards(t, b, cols[0], 3)
			r := page(t, "/boards/"+b+"/cards?column_id="+cols[0], 1, "")
			cur := str(r.Map(), "next_cursor")
			t.Require(cur != "", "sem next_cursor")
			problem(t, page(t, "/boards/"+b+"/cards?external_ref=akconf:nada", 1, cur), 400, "invalid-cursor")
		})),
		chk("AK-PAGE-009", "pagination", 1, "§5.11.1", "Filtro desconhecido em listagem → 400 validation-error", func(t *T) {
			t.Fixture()
			problem(t, call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?akconf_filtro=1", client.Opts{}), 400, "validation-error")
		}),
		chk("AK-PAGE-010", "pagination", 1, "§5.3.2", "Listagens de L1 respeitam o formato de página (workspaces, boards, colunas, cards)", func(t *T) {
			t.Fixture()
			for _, p := range []string{"/workspaces", "/workspaces/" + t.E.WID + "/boards", "/boards/" + t.E.BoardID + "/columns", "/boards/" + t.E.BoardID + "/cards"} {
				r := call(t, t.E.RW, http.MethodGet, p, client.Opts{})
				wantStatus(t, r, 200)
				m := r.Map()
				_, isArr := m["items"].([]any)
				_, hm := m["has_more"].(bool)
				t.Expect(isArr && hm, "%s: formato de página inválido: %.120s", p, r.Body)
				t.Expect(r.Header.Get("X-Page-Limit") != "", "%s: sem X-Page-Limit", p)
			}
		}),
	}
}
