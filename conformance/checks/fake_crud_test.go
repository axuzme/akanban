package checks_test

import (
	"net/http"
	"sort"
	"strings"
)

// extFilter aplica o filtro external_ref=<system>:<id>.
func extFilter(q map[string][]string, items []*obj) []*obj {
	v := ""
	if x := q["external_ref"]; len(x) > 0 {
		v = x[0]
	}
	if v == "" {
		return items
	}
	sys, id, _ := strings.Cut(v, ":")
	var out []*obj
	for _, o := range items {
		for _, x := range o.data["external_refs"].([]any) {
			if xm, _ := x.(M); str(xm, "system") == sys && str(xm, "id") == id {
				out = append(out, o)
			}
		}
	}
	return out
}

// container carrega o pai de uma listagem/criação.
func (cx *ctx) container(kind string) *obj { return cx.load(kind, cx.p["id"]) }

// listKind lista filhos de um pai com filtros genéricos.
func (cx *ctx) listKind(kind string, parent *obj, key func(*obj) []string, extra ...string) {
	q, ok := cx.qparams(append([]string{"updated_since"}, extra...)...)
	if !ok {
		return
	}
	cx.list(extFilter(q, cx.f.children(kind, parent.id)), key, q)
}

func registerCRUD(r func(method, path, scope string, h func(*ctx)), R, W string) {
	// boards
	r("GET", "/workspaces/{id}/boards", R, func(cx *ctx) {
		ws := cx.f.ws[cx.p["id"]]
		if ws == nil || ws.tenant != cx.c.tenant {
			cx.f.prob(cx.w, cx.r, 404, "not-found", "workspace não encontrado", nil, nil)
			return
		}
		q, ok := cx.qparams("archived", "updated_since")
		if !ok {
			return
		}
		var items []*obj
		for _, o := range cx.f.children("board", ws.id) {
			if cx.f.granted(cx.c, &obj{tenant: o.tenant, board: o.id}) {
				items = append(items, o)
			}
		}
		cx.list(extFilter(q, items), byOrd, q)
	})
	r("POST", "/workspaces/{id}/boards", W, func(cx *ctx) {
		ws := cx.f.ws[cx.p["id"]]
		if ws == nil || ws.tenant != cx.c.tenant {
			cx.f.prob(cx.w, cx.r, 404, "not-found", "workspace não encontrado", nil, nil)
			return
		}
		cx.create("board", ws.id, "", ws.id, func(d M) (M, bool) {
			if d["archived"] == nil {
				d["archived"] = false
			}
			return d, true
		})
	})
	r("GET", "/boards/{id}", R, func(cx *ctx) { cx.get("board") })
	r("PATCH", "/boards/{id}", W, func(cx *ctx) { cx.patch("board") })
	r("DELETE", "/boards/{id}", W, func(cx *ctx) { cx.del("board", nil) })
	// columns
	r("GET", "/boards/{id}/columns", R, func(cx *ctx) {
		if b := cx.container("board"); b != nil {
			cx.listKind("column", b, byRank)
		}
	})
	r("POST", "/boards/{id}/columns", W, func(cx *ctx) {
		if b := cx.container("board"); b != nil {
			if b.data["columns_mutable"] == false {
				notImpl(cx)
				return
			}
			cx.create("column", b.ws, b.id, b.id, func(d M) (M, bool) {
				d["implicit"] = false
				d["order_revision"] = 0
				if _, ok := d["is_terminal"]; !ok {
					d["is_terminal"] = false
				}
				if _, ok := d["role"]; !ok {
					d["role"] = nil
				}
				return d, true
			})
		}
	})
	r("GET", "/columns/{id}", R, func(cx *ctx) { cx.get("column") })
	r("PATCH", "/columns/{id}", W, func(cx *ctx) {
		if cx.columnFixed() {
			return
		}
		cx.patch("column")
	})
	r("DELETE", "/columns/{id}", W, func(cx *ctx) {
		if cx.columnFixed() {
			return
		}
		cx.del("column", cx.deleteColumn)
	})
	r("POST", "/columns/{id}/move", W, func(cx *ctx) {
		if cx.columnFixed() {
			return
		}
		cx.move("column")
	})
	// cards
	r("GET", "/boards/{id}/cards", R, func(cx *ctx) {
		b := cx.container("board")
		if b == nil {
			return
		}
		q, ok := cx.qparams("column_id", "assignee", "label_id", "parent_card_id", "updated_since", "q")
		if !ok {
			return
		}
		if q.Get("assignee") != "" {
			notImpl(cx)
			return
		}
		var items []*obj
		for _, c := range extFilter(q, cx.f.children("card", b.id)) {
			if v := q.Get("column_id"); v != "" && str(c.data, "column_id") != v {
				continue
			}
			if v := q.Get("label_id"); v != "" && !strings.Contains(jsonStr(c.data["label_ids"]), `"`+v+`"`) {
				continue
			}
			if v, has := q["parent_card_id"]; has {
				if v[0] == "null" && c.data["parent_card_id"] != nil {
					continue
				}
				if v[0] != "null" && str(c.data, "parent_card_id") != v[0] {
					continue
				}
			}
			items = append(items, c)
		}
		cx.list(items, func(o *obj) []string {
			cr := ""
			if col := cx.f.objs[str(o.data, "column_id")]; col != nil {
				cr = str(col.data, "rank")
			}
			return []string{cr, str(o.data, "rank"), o.id}
		}, q)
	})
	r("POST", "/boards/{id}/cards", W, func(cx *ctx) {
		b := cx.container("board")
		if b == nil {
			return
		}
		cx.create("card", b.ws, b.id, b.id, func(d M) (M, bool) {
			col, _ := d["column_id"].(string)
			if col == "" {
				var first *obj
				for _, c := range cx.f.children("column", b.id) {
					if !c.deleted && (first == nil || str(c.data, "rank") < str(first.data, "rank")) {
						first = c
					}
				}
				if first == nil {
					cx.f.prob(cx.w, cx.r, 422, "validation-error", "board sem coluna", M{"errors": []any{M{"pointer": "/column_id", "detail": "obrigatório"}}}, nil)
					return nil, false
				}
				col = first.id
			} else if co := cx.f.objs[col]; co == nil || co.kind != "column" || co.board != b.id || co.deleted {
				cx.f.prob(cx.w, cx.r, 422, "validation-error", "column_id inválido", M{"errors": []any{M{"pointer": "/column_id", "detail": "inválido"}}}, nil)
				return nil, false
			}
			d["column_id"] = col
			if pid, has := d["parent_card_id"].(string); has {
				if p := cx.f.objs[pid]; p == nil || p.kind != "card" || p.board != b.id || p.deleted {
					cx.f.prob(cx.w, cx.r, 422, "validation-error", "parent_card_id inválido", M{"errors": []any{M{"pointer": "/parent_card_id", "detail": "inválido"}}}, nil)
					return nil, false
				}
			}
			defaults := M{"description_format": "markdown", "priority": "normal", "all_day": false, "assignees": []any{}, "label_ids": []any{},
				"custom_fields": M{}, "completed_at": nil, "parent_card_id": nil, "created_by": "principal-" + cx.c.client}
			for k, v := range defaults {
				if _, has := d[k]; !has {
					d[k] = v
				}
			}
			return d, true
		})
	})
	r("GET", "/cards/{id}", R, func(cx *ctx) { cx.get("card") })
	r("PATCH", "/cards/{id}", W, func(cx *ctx) { cx.patch("card") })
	r("DELETE", "/cards/{id}", W, func(cx *ctx) { cx.del("card", cx.deleteCard) })
	r("POST", "/cards/{id}/move", W, func(cx *ctx) { cx.move("card") })
	// labels
	r("GET", "/boards/{id}/labels", R, func(cx *ctx) {
		if b := cx.container("board"); b != nil {
			cx.listKind("label", b, byOrd)
		}
	})
	r("POST", "/boards/{id}/labels", W, func(cx *ctx) {
		b := cx.container("board")
		if b == nil {
			return
		}
		cx.create("label", b.ws, b.id, b.id, func(d M) (M, bool) {
			for _, l := range cx.f.children("label", b.id) {
				if !l.deleted && strings.EqualFold(str(l.data, "name"), str(d, "name")) {
					cx.f.prob(cx.w, cx.r, 409, "conflict", "label já existe", nil, nil)
					return nil, false
				}
			}
			return d, true
		})
	})
	r("PATCH", "/labels/{id}", W, func(cx *ctx) { cx.patch("label") })
	r("DELETE", "/labels/{id}", W, func(cx *ctx) { cx.del("label", nil) })
	// checklists, items, comments (filhos de card/checklist)
	child := func(path, kind, parentKind string, key func(*obj) []string, defaults func(*ctx, M) M) {
		r("GET", path, R, func(cx *ctx) {
			if p := cx.container(parentKind); p != nil {
				cx.listKind(kind, p, key)
			}
		})
		r("POST", path, W, func(cx *ctx) {
			p := cx.container(parentKind)
			if p == nil {
				return
			}
			cx.create(kind, p.ws, p.board, p.id, func(d M) (M, bool) { return defaults(cx, d), true })
		})
	}
	child("/cards/{id}/checklists", "checklist", "card", byRank, func(_ *ctx, d M) M {
		if _, ok := d["title"]; !ok {
			d["title"] = ""
		}
		return d
	})
	child("/checklists/{id}/items", "item", "checklist", byRank, func(_ *ctx, d M) M {
		d["done_at"] = nil
		if _, ok := d["done"]; !ok {
			d["done"] = false
		}
		return d
	})
	child("/cards/{id}/comments", "comment", "card", byOrd, func(cx *ctx, d M) M {
		d["author"] = M{"principal_id": "principal-" + cx.c.client}
		d["edited_at"] = nil
		if _, ok := d["body_format"]; !ok {
			d["body_format"] = "markdown"
		}
		return d
	})
	r("GET", "/cards/{id}/dependencies", R, func(cx *ctx) {
		if p := cx.container("card"); p != nil {
			cx.listKind("dependency", p, byOrd)
		}
	})
	r("POST", "/cards/{id}/dependencies", W, func(cx *ctx) {
		p := cx.container("card")
		if p == nil {
			return
		}
		cx.create("dependency", p.ws, p.board, p.id, func(d M) (M, bool) {
			tgt := cx.f.objs[str(d, "depends_on_card_id")]
			if tgt == nil || tgt.kind != "card" || tgt.deleted || tgt.ws != p.ws {
				cx.f.prob(cx.w, cx.r, 422, "validation-error", "depends_on_card_id inválido", M{"errors": []any{M{"pointer": "/depends_on_card_id", "detail": "card inexistente"}}}, nil)
				return nil, false
			}
			if cx.f.reaches(tgt.id, p.id) {
				cx.f.prob(cx.w, cx.r, 422, "dependency-cycle", "dependência cria ciclo", nil, nil)
				return nil, false
			}
			if _, ok := d["type"]; !ok {
				d["type"] = "finish_to_start"
			}
			return d, true
		})
	})
	r("DELETE", "/dependencies/{id}", W, func(cx *ctx) { cx.del("dependency", nil) })
	r("PATCH", "/checklists/{id}", W, func(cx *ctx) { cx.patch("checklist") })
	r("DELETE", "/checklists/{id}", W, func(cx *ctx) { cx.del("checklist", nil) })
	r("PATCH", "/items/{id}", W, func(cx *ctx) { cx.patch("item") })
	r("DELETE", "/items/{id}", W, func(cx *ctx) { cx.del("item", nil) })
	r("POST", "/items/{id}/move", W, func(cx *ctx) { cx.move("item") })
	r("PATCH", "/comments/{id}", W, func(cx *ctx) { cx.patch("comment") })
	r("DELETE", "/comments/{id}", W, func(cx *ctx) { cx.del("comment", nil) })
}

var _ = http.StatusOK

// columnFixed responde 501 se o board da coluna tem columns_mutable=false; true se respondeu.
func (cx *ctx) columnFixed() bool {
	if c := cx.f.objs[cx.p["id"]]; c != nil && c.kind == "column" && cx.f.granted(cx.c, c) {
		if b := cx.f.objs[c.board]; b != nil && b.data["columns_mutable"] == false {
			notImpl(cx)
			return true
		}
	}
	return false
}

// deleteColumn é o pré-passo do DELETE de coluna: RESTRICT (column-not-empty) ou ?move_cards_to.
func (cx *ctx) deleteColumn(o *obj) bool {
	var cards []*obj
	for _, c := range cx.f.children("card", o.parent) {
		if !c.deleted && str(c.data, "column_id") == o.id {
			cards = append(cards, c)
		}
	}
	if len(cards) == 0 {
		return true
	}
	if cx.f.mut["col_delete_cascade"] {
		return true
	}
	to := cx.r.URL.Query().Get("move_cards_to")
	if to == "" {
		cx.f.prob(cx.w, cx.r, 409, "column-not-empty", "coluna com cards", nil, nil)
		return false
	}
	dest := cx.f.objs[to]
	if dest == nil || dest.kind != "column" || dest.board != o.board || dest.deleted || dest.id == o.id {
		cx.f.prob(cx.w, cx.r, 422, "validation-error", "move_cards_to inválido", M{"errors": []any{M{"pointer": "?move_cards_to", "detail": "coluna destino inválida"}}}, nil)
		return false
	}
	sort.Slice(cards, func(i, j int) bool { return less(byRank(cards[i]), byRank(cards[j])) })
	for _, c := range cards {
		c.data["column_id"] = to
		c.data["rank"] = cx.f.endRank("card", c.parent, to)
		c.version++
		cx.f.bumpRev(to)
	}
	return true
}

// deleteCard é o pré-passo do DELETE de card: RESTRICT (has-dependents) ou ?cascade=true.
func (cx *ctx) deleteCard(o *obj) bool {
	subs, edges := cx.f.dependents(o)
	if len(subs) == 0 && len(edges) == 0 {
		return true
	}
	if cx.r.URL.Query().Get("cascade") != "true" || cx.f.mut["cascade_ignored"] {
		cx.f.prob(cx.w, cx.r, 409, "has-dependents", "cartão com dependentes", nil, nil)
		return false
	}
	for _, e := range edges {
		cx.f.tombstone(e, cx.origin)
	}
	for _, s := range subs {
		cx.f.cascadeCard(s, cx.origin)
	}
	return true
}

// dependents lista subcards ativos e arestas de dependência que apontam para o card.
func (f *fake) dependents(o *obj) (subs, edges []*obj) {
	for _, x := range f.objs {
		if x.deleted {
			continue
		}
		if x.kind == "card" && str(x.data, "parent_card_id") == o.id {
			subs = append(subs, x)
		}
		if x.kind == "dependency" && str(x.data, "depends_on_card_id") == o.id {
			edges = append(edges, x)
		}
	}
	sort.Slice(subs, func(i, j int) bool { return subs[i].ord < subs[j].ord })
	return subs, edges
}

// cascadeCard tombstona o card, seus subcards (recursivo) e as arestas que apontam para ele.
func (f *fake) cascadeCard(o *obj, origin string) {
	subs, edges := f.dependents(o)
	for _, e := range edges {
		f.tombstone(e, origin)
	}
	for _, s := range subs {
		f.cascadeCard(s, origin)
	}
	f.tombstone(o, origin)
}

// reaches informa se, seguindo arestas depends_on a partir de from, se chega a target (inclui from==target).
func (f *fake) reaches(from, target string) bool {
	seen := map[string]bool{}
	var walk func(id string) bool
	walk = func(id string) bool {
		if id == target {
			return true
		}
		if seen[id] {
			return false
		}
		seen[id] = true
		for _, x := range f.objs {
			if x.kind == "dependency" && !x.deleted && x.parent == id && walk(str(x.data, "depends_on_card_id")) {
				return true
			}
		}
		return false
	}
	return walk(from)
}
