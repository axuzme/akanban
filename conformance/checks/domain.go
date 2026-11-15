package checks

import (
	"net/http"
	"strings"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// domainChecks cobre regras de domínio dos recursos (defaults, derivados, invariantes).
func domainChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write") }
	return []runner.Check{
		w(chk("AK-CARD-010", "cards", 2, "§2.5", "Defaults: priority=normal, description_format=markdown (ou plain, se o host é plain-only: degradação aceita), all_day=false; datas all-day (YYYY-MM-DD) e instantes RFC 3339 preservados", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			t.Expect((str(c, "priority") == "normal" || !t.E.Disc.Has("priority")) && (str(c, "description_format") == "markdown" || str(c, "description_format") == "plain") && c["all_day"] == false, "defaults: %.200s", jsonOf(c))
			if t.E.Disc.Has("dates") {
				d := mkCard(t, M{"all_day": true, "due_at": "2026-11-20", "start_at": "2026-11-18"})
				t.Expect(str(d, "due_at") == "2026-11-20" && str(d, "start_at") == "2026-11-18", "all-day alterado: due=%v start=%v", d["due_at"], d["start_at"])
				e := mkCard(t, M{"all_day": false, "due_at": "2026-11-20T15:30:00Z"})
				t.Expect(str(e, "due_at") == "2026-11-20T15:30:00Z", "instante alterado: %v", e["due_at"])
			}
		})),
		w(chk("AK-CARD-015", "cards", 2, "§2.5, §5.5", "Host plain-only: description enviada como markdown é aceita; description_format devolvido é markdown OU plain (degradação, NÃO erro) e o texto chega literal; o formato devolvido persiste no GET", func(t *T) {
			t.Fixture()
			const md = "# titulo **negrito** [x](https://example.test)"
			b := cardBody(t, "fmt")
			b["description"], b["description_format"] = md, "markdown"
			c := create(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", b)
			f := str(c, "description_format")
			t.Expect(f == "markdown" || f == "plain", "description_format=%q (aceito: markdown ou plain)", f)
			t.Expect(str(c, "description") == md, "description alterada (conversão proibida; texto literal): %.120q", str(c, "description"))
			g, _ := getOK(t, t.E.RW, "/cards/"+str(c, "id"))
			t.Expect(str(g, "description_format") == f && str(g, "description") == md, "GET diverge do POST: formato %q→%q", f, str(g, "description_format"))
		})),
		w(chk("AK-CARD-011", "cards", 2, "§2.5", "Valor inválido (priority fora do enum, due_at não-data) → 422 validation-error", func(t *T) {
			t.Fixture()
			for _, extra := range []M{{"priority": "gigante"}, {"due_at": "amanhã"}, {"description_format": "html"}} {
				b := cardBody(t, "inv")
				for k, v := range extra {
					b[k] = v
				}
				r := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: b})
				t.Expect(r.Status == 422 && r.IsProblemJSON(), "%s: status %d", jsonOf(extra), r.Status)
			}
		})),
		needs(w(chk("AK-CARD-012", "cards", 2, "§2.5", "completed_at é derivado: setado ao entrar em coluna done e LIMPO ao sair (move sem seletor → fim da coluna)", func(t *T) {
			t.Fixture()
			b, cols := freshBoard(t, "cmp")
			if !t.E.Disc.Has("columns") || len(cols) < 2 {
				t.Skipf("sem colunas distintas")
			}
			list := listAll(t, t.E.RW, "/boards/"+b+"/columns", 0)
			done, other := "", ""
			for _, c := range list {
				if str(c, "category") == "done" && done == "" {
					done = str(c, "id")
				} else if str(c, "category") != "done" && other == "" {
					other = str(c, "id")
				}
			}
			if done == "" || other == "" {
				t.Skipf("board sem coluna done e não-done")
			}
			c := cardIn(t, b, other, "cmp")
			t.Expect(c["completed_at"] == nil, "completed_at já setado")
			m := moveCard(t, str(c, "id"), M{"column_id": done})
			t.Expect(str(m, "completed_at") != "", "completed_at não setado ao entrar em done")
			m2 := moveCard(t, str(c, "id"), M{"column_id": other})
			t.Expect(m2["completed_at"] == nil, "completed_at não limpo ao sair de done")
			g, _ := getOK(t, t.E.RW, "/cards/"+str(c, "id"))
			t.Expect(g["completed_at"] == nil && str(g, "column_id") == other, "GET após sair de done: completed_at deve estar limpo (move sem seletor → fim): %.200s", jsonOf(g))
			m3 := moveCard(t, str(c, "id"), M{"column_id": done})
			t.Expect(str(m3, "completed_at") != "", "completed_at não re-setado ao voltar a done")
		})), "rank"),
		w(chk("AK-CARD-013", "cards", 2, "§5.5.5", "Board arquivado recusa escrita: POST card → 409 conflict", func(t *T) {
			t.Fixture()
			b := mkBoard(t, "arq")
			patchOK(t, t.E.RW, "/boards/"+str(b, "id"), `"1"`, M{"archived": true})
			problem(t, call(t, t.E.RW, http.MethodPost, "/boards/"+str(b, "id")+"/cards", client.Opts{JSON: M{"title": t.E.Name("arq")}}), 409, "conflict")
		})),
		needs(w(chk("AK-CARD-014", "cards", 2, "§2.5", "Subcards: parent_card_id liga filho; filtro parent_card_id retorna o filho; raízes (=null) o excluem", func(t *T) {
			t.Fixture()
			p := mkCard(t, nil)
			ch := mkCard(t, M{"parent_card_id": str(p, "id")})
			t.Expect(str(ch, "parent_card_id") == str(p, "id"), "parent_card_id=%v", ch["parent_card_id"])
			r := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?parent_card_id="+str(p, "id"), client.Opts{})
			t.Expect(r.Status == 200 && has(r.Items(), str(ch, "id")), "filtro por pai não achou o filho")
			roots := listAll(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards?parent_card_id=null", 0)
			t.Expect(has(roots, str(p, "id")) && !has(roots, str(ch, "id")), "parent_card_id=null deve listar só raízes")
		})), "subcards"),
		needs(w(chk("AK-LABEL-010", "labels", 2, "§2.8", "Label: nome único por board (case-insensitive) → 409 conflict; label_ids no card; filtro label_id; id desconhecido → 422", func(t *T) {
			t.Fixture()
			name := t.E.Name("lbl" + itoa(next()))
			l := create(t, t.E.RW, "/boards/"+t.E.BoardID+"/labels", M{"name": name, "color": "#00AA00"})
			problem(t, call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/labels", client.Opts{JSON: M{"name": strings.ToUpper(name), "color": "#00AA00"}}), 409, "conflict")
			c := mkCard(t, M{"label_ids": []any{str(l, "id")}})
			t.Expect(jsonOf(c["label_ids"]) == jsonOf([]any{str(l, "id")}), "label_ids=%s", jsonOf(c["label_ids"]))
			r := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?label_id="+str(l, "id"), client.Opts{})
			t.Expect(r.Status == 200 && len(r.Items()) == 1 && str(r.Items()[0], "id") == str(c, "id"), "filtro label_id: %v", ids(r.Items()))
			bad := cardBody(t, "lbl")
			bad["label_ids"] = []any{"akconf-inexistente"}
			rr := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: bad})
			t.Expect(rr.Status == 422 && rr.IsProblemJSON(), "label desconhecida: status %d", rr.Status)
		})), "labels"),
		needs(w(chk("AK-DEP-010", "dependencies", 2, "§2.11", "Dependência: auto-laço e ciclo → 422 dependency-cycle", func(t *T) {
			t.Fixture()
			a, b := str(mkCard(t, nil), "id"), str(mkCard(t, nil), "id")
			problem(t, call(t, t.E.RW, http.MethodPost, "/cards/"+a+"/dependencies", client.Opts{JSON: M{"depends_on_card_id": a}}), 422, "dependency-cycle")
			create(t, t.E.RW, "/cards/"+a+"/dependencies", M{"depends_on_card_id": b})
			problem(t, call(t, t.E.RW, http.MethodPost, "/cards/"+b+"/dependencies", client.Opts{JSON: M{"depends_on_card_id": a}}), 422, "dependency-cycle")
		})), "dependencies"),
		needs(w(chk("AK-CFIELD-010", "custom_fields", 2, "§2.12", "Valores tipados: number aceita número, rejeita string (422); null limpa a chave", func(t *T) {
			t.Fixture()
			if !strings.Contains(jsonOf(obj(t.E.Disc.Caps(), "custom_fields")["types"]), "number") {
				t.Skipf("tipo number não declarado")
			}
			f := create(t, t.E.RW, "/boards/"+t.E.BoardID+"/custom-fields", M{"name": t.E.Name("num" + itoa(next())), "type": "number"})
			fid := str(f, "id")
			c := mkCard(t, M{"custom_fields": M{fid: 42}})
			t.Expect(num(obj(c, "custom_fields"), fid) == 42, "custom_fields=%s", jsonOf(c["custom_fields"]))
			r := mergePatch(t, "/cards/"+str(c, "id"), `"1"`, M{"custom_fields": M{fid: "quarenta"}})
			t.Expect(pointers(problem(t, r, 422, "validation-error")) != nil, "422 sem errors[]")
			got, _ := patchOK(t, t.E.RW, "/cards/"+str(c, "id"), `"1"`, M{"custom_fields": M{fid: nil}})
			_, still := obj(got, "custom_fields")[fid]
			t.Expect(!still, "null não limpou a chave: %s", jsonOf(got["custom_fields"]))
		})), "custom_fields"),
		needs(w(chk("AK-COLUMN-010", "columns", 2, "§5.9.8", "DELETE de coluna com cards → 409 column-not-empty; com ?move_cards_to= → 204 e cards movidos", func(t *T) {
			t.Fixture()
			b := mkBoard(t, "col10")
			bid := str(b, "id")
			c1 := create(t, t.E.RW, "/boards/"+bid+"/columns", M{"name": t.E.Name("c1"), "category": "todo"})
			c2 := create(t, t.E.RW, "/boards/"+bid+"/columns", M{"name": t.E.Name("c2"), "category": "doing"})
			card := cardIn(t, bid, str(c1, "id"), "k")
			problem(t, del(t, t.E.RW, "/columns/"+str(c1, "id"), `"1"`), 409, "column-not-empty")
			r := call(t, t.E.RW, http.MethodDelete, "/columns/"+str(c1, "id")+"?move_cards_to="+str(c2, "id"), client.Opts{Header: map[string]string{"If-Match": `"1"`}})
			t.Expect(r.Status == 204, "DELETE com move_cards_to: status %d", r.Status)
			g, _ := getOK(t, t.E.RW, "/cards/"+str(card, "id"))
			t.Expect(str(g, "column_id") == str(c2, "id"), "card não foi movido: %v", g["column_id"])
		})), "columns", "columns_mutable"),
		needs(w(chk("AK-ITEM-010", "checklist_items", 2, "§2.9", "Item: done=true define done_at e done=false limpa", func(t *T) {
			t.Fixture()
			ck := create(t, t.E.RW, cardColl(t, "checklists"), M{"title": t.E.Name("it10")})
			it := create(t, t.E.RW, "/checklists/"+str(ck, "id")+"/items", M{"text": t.E.Name("x")})
			t.Expect(it["done"] == false && it["done_at"] == nil, "item novo: %.150s", jsonOf(it))
			d, r := patchOK(t, t.E.RW, "/items/"+str(it, "id"), `"1"`, M{"done": true})
			t.Expect(d["done"] == true && str(d, "done_at") != "", "done_at não definido: %.150s", jsonOf(d))
			u, _ := patchOK(t, t.E.RW, "/items/"+str(it, "id"), r.ETag(), M{"done": false})
			t.Expect(u["done"] == false && u["done_at"] == nil, "done_at não limpo: %.150s", jsonOf(u))
		})), "checklists"),
		needs(w(chk("AK-COMMENT-010", "comments", 2, "§2.10", "Comentário editado define edited_at; author é o principal do cliente (somente leitura)", func(t *T) {
			t.Fixture()
			coll := cardColl(t, "comments")
			c := create(t, t.E.RW, coll, M{"body": t.E.Name("c")})
			t.Expect(c["edited_at"] == nil && obj(c, "author") != nil && str(obj(c, "author"), "principal_id") != "", "comentário novo: %.200s", jsonOf(c))
			u, _ := patchOK(t, t.E.RW, "/comments/"+str(c, "id"), `"1"`, M{"body": t.E.Name("editado")})
			t.Expect(str(u, "edited_at") != "", "edited_at não definido")
			t.Expect(jsonOf(u["author"]) == jsonOf(c["author"]), "author mudou na edição")
		})), "comments"),
		needs(w(chk("AK-PRINC-010", "principals", 2, "§2.14", "Assignees: principal da listagem atribuível ao card; filtro assignee o encontra; principal inexistente → 422", func(t *T) {
			t.Fixture()
			ps := listAll(t, t.E.RW, "/workspaces/"+t.E.WID+"/principals", 0)
			if len(ps) == 0 {
				t.Skipf("workspace sem principals")
			}
			pid := str(ps[0], "id")
			t.Expect(pid != "" && (str(ps[0], "kind") == "user" || str(ps[0], "kind") == "bot" || str(ps[0], "kind") == "external"), "principal: %.150s", jsonOf(ps[0]))
			c := mkCard(t, M{"assignees": []any{M{"principal_id": pid}}})
			t.Expect(len(arr(c, "assignees")) == 1, "assignees=%s", jsonOf(c["assignees"]))
			r := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?assignee="+pid, client.Opts{})
			t.Expect(r.Status == 200 && has(r.Items(), str(c, "id")), "filtro assignee não achou o card")
			bad := cardBody(t, "as")
			bad["assignees"] = []any{M{"principal_id": "akconf-fantasma"}}
			rr := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: bad})
			t.Expect(rr.Status == 422 && rr.IsProblemJSON(), "principal inexistente: status %d", rr.Status)
		})), "principals", "assignees"),
	}
}
