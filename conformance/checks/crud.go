package checks

import (
	"net/http"
	"strings"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// rspec descreve um recurso para o harness genérico de CRUD.
type rspec struct {
	grp, id  string   // grupo do relatório e prefixo do ID (AK-<id>-NNN)
	needs    []string // capabilities exigidas
	itemPath string   // prefixo do item ("/cards/")
	hasGet   bool     // existe GET /<item>/{id}
	noPatch  bool
	// parent devolve o caminho da coleção (criando pais) e a função de corpo.
	parent func(t *T) (collection string, body M)
	patch  func(t *T) M // corpo do PATCH (inclui extensions)
	field  string       // campo alterado pelo patch (texto) para conferir
}

// newCard devolve o caminho de coleção de um card recém-criado.
func cardColl(t *T, sub string) string { return "/cards/" + str(mkCard(t, nil), "id") + "/" + sub }

// resources é o catálogo dos recursos escritos.
func resources() []rspec {
	ext := M{"x-akconf": M{"k": 1}}
	return []rspec{
		{grp: "boards", id: "BOARD", needs: []string{"write"}, itemPath: "/boards/", hasGet: true,
			parent: func(t *T) (string, M) {
				return "/workspaces/" + t.E.WID + "/boards", M{"name": t.E.Name("b" + itoa(next()))}
			},
			patch: func(t *T) M { return M{"description": "akconf-desc", "extensions": ext} }, field: "description"},
		{grp: "columns", id: "COLUMN", needs: []string{"columns", "columns_mutable"}, itemPath: "/columns/", hasGet: true,
			parent: func(t *T) (string, M) {
				return "/boards/" + t.E.BoardID + "/columns", M{"name": t.E.Name("col" + itoa(next())), "category": "doing"}
			},
			patch: func(t *T) M { return M{"name": t.E.Name("col-renomeada"), "extensions": ext} }, field: "name"},
		{grp: "cards", id: "CARD", needs: []string{"write"}, itemPath: "/cards/", hasGet: true,
			parent: func(t *T) (string, M) { return "/boards/" + t.E.BoardID + "/cards", cardBody(t, "c"+itoa(next())) },
			patch:  func(t *T) M { return M{"title": t.E.Name("card-novo"), "description": "d", "extensions": ext} }, field: "title"},
		{grp: "labels", id: "LABEL", needs: []string{"labels", "write"}, itemPath: "/labels/",
			parent: func(t *T) (string, M) {
				return "/boards/" + t.E.BoardID + "/labels", M{"name": t.E.Name("l" + itoa(next())), "color": "#FF0000"}
			},
			patch: func(t *T) M { return M{"name": t.E.Name("l-novo" + itoa(next())), "extensions": ext} }, field: "name"},
		{grp: "checklists", id: "CHECKLIST", needs: []string{"checklists", "write"}, itemPath: "/checklists/",
			parent: func(t *T) (string, M) { return cardColl(t, "checklists"), M{"title": t.E.Name("ck")} },
			patch:  func(t *T) M { return M{"title": t.E.Name("ck-novo"), "extensions": ext} }, field: "title"},
		{grp: "checklist_items", id: "ITEM", needs: []string{"checklists", "write"}, itemPath: "/items/",
			parent: func(t *T) (string, M) {
				ck := create(t, t.E.RW, cardColl(t, "checklists"), M{"title": t.E.Name("ck")})
				return "/checklists/" + str(ck, "id") + "/items", M{"text": t.E.Name("item")}
			},
			patch: func(t *T) M { return M{"text": t.E.Name("item-novo"), "done": true, "extensions": ext} }, field: "text"},
		{grp: "comments", id: "COMMENT", needs: []string{"comments", "write"}, itemPath: "/comments/",
			parent: func(t *T) (string, M) { return cardColl(t, "comments"), M{"body": t.E.Name("comentario")} },
			patch:  func(t *T) M { return M{"body": t.E.Name("comentario-editado"), "extensions": ext} }, field: "body"},
		{grp: "attachments", id: "ATTACH", needs: []string{"attachments", "write"}, itemPath: "/attachments/", noPatch: true,
			parent: func(t *T) (string, M) {
				return cardColl(t, "attachments"), M{"name": t.E.Name("a.pdf"), "media_type": "application/pdf", "url": "https://files.example.test/a.pdf"}
			}},
		{grp: "dependencies", id: "DEP", needs: []string{"dependencies", "write"}, itemPath: "/dependencies/", noPatch: true,
			parent: func(t *T) (string, M) {
				other := str(mkCard(t, nil), "id")
				return cardColl(t, "dependencies"), M{"depends_on_card_id": other}
			}},
		{grp: "custom_fields", id: "CFIELD", needs: []string{"custom_fields", "write"}, itemPath: "/custom-fields/",
			parent: func(t *T) (string, M) {
				return "/boards/" + t.E.BoardID + "/custom-fields", M{"name": t.E.Name("cf" + itoa(next())), "type": "text"}
			},
			patch: func(t *T) M { return M{"name": t.E.Name("cf-novo" + itoa(next())), "extensions": ext} }, field: "name"},
	}
}

// itoa converte int em string.
func itoa(n int) string { return strings.TrimSpace(strings.Replace(jsonOf(n), "\"", "", -1)) }

// listOf devolve a listagem onde o recurso deve aparecer (a coleção de criação).
func listOf(t *T, coll string) []M { return listAll(t, t.E.RW, coll, 0) }

// crudChecks gera 4 checks por recurso: criar, ler, atualizar, excluir.
func crudChecks() []runner.Check {
	var out []runner.Check
	for _, r := range resources() {
		r := r
		mk := func(n, desc string, lvl int, fn func(*T)) runner.Check {
			return needs(chk("AK-"+r.id+"-"+n, r.grp, lvl, "§5.5-§5.9", desc, fn), r.needs...)
		}
		out = append(out, mk("001", "Criar: 201 + Location + ETag \"1\" + id/version/created_at/updated_at/external_refs/extensions", 2, func(t *T) { crudCreate(t, r) }))
		out = append(out, mk("002", "Ler: item aparece na listagem (e GET por id com ETag == version, quando existe)", 2, func(t *T) { crudRead(t, r) }))
		if !r.noPatch {
			out = append(out, mk("003", "Atualizar (merge patch): 200, version+1, ETag novo, campo alterado, extensions preservadas", 2, func(t *T) { crudUpdate(t, r) }))
		}
		out = append(out, mk("004", "Excluir: 204 sem corpo; some da listagem/GET→404; DELETE repetido 204; id inexistente 404", 2, func(t *T) { crudDelete(t, r) }))
	}
	return out
}

// made cria um item e devolve (coleção, item, resposta).
func made(t *T, r rspec) (string, M, *client.Resp) {
	t.Fixture()
	coll, body := r.parent(t)
	resp := call(t, t.E.RW, http.MethodPost, coll, client.Opts{JSON: body})
	if resp.Status != 201 {
		t.Fatalf("POST %s: status %d (corpo %.200s)", coll, resp.Status, resp.Body)
	}
	return coll, resp.Map(), resp
}

// crudCreate valida o contrato de criação.
func crudCreate(t *T, r rspec) {
	_, m, resp := made(t, r)
	id := str(m, "id")
	t.Expect(id != "", "sem id")
	t.Expect(num(m, "version") == 1, "version=%v, esperado 1", m["version"])
	t.Expect(resp.ETag() == `"1"`, "ETag=%q, esperado \"1\"", resp.ETag())
	t.Expect(resp.Header.Get("Location") != "", "sem Location")
	t.Expect(strings.Contains(resp.Header.Get("Content-Type"), "application/json"), "Content-Type=%q", resp.Header.Get("Content-Type"))
	for _, k := range []string{"created_at", "updated_at"} {
		t.Expect(strings.HasSuffix(str(m, k), "Z"), "%s=%q não é RFC 3339 UTC", k, str(m, k))
	}
	_, isArr := m["external_refs"].([]any)
	t.Expect(isArr, "external_refs deve ser array (veio %v)", m["external_refs"])
	_, isObj := m["extensions"].(M)
	t.Expect(isObj, "extensions deve ser objeto (veio %v)", m["extensions"])
	if r.hasGet {
		g, gr := getOK(t, t.E.RW, r.itemPath+id)
		t.Expect(gr.ETag() == resp.ETag(), "ETag do GET %q difere do POST %q", gr.ETag(), resp.ETag())
		t.Expect(str(g, "id") == id, "GET devolveu outro id")
	}
}

// crudRead valida leitura e presença na listagem.
func crudRead(t *T, r rspec) {
	coll, m, resp := made(t, r)
	id := str(m, "id")
	items := listOf(t, coll)
	t.Require(has(items, id), "item %s ausente da listagem %s", id, coll)
	for _, it := range items {
		if str(it, "id") == id {
			t.Expect(num(it, "version") == num(m, "version"), "version da listagem difere")
		}
	}
	if r.hasGet {
		g, gr := getOK(t, t.E.RW, r.itemPath+id)
		t.Expect(gr.ETag() == etagOf(num(g, "version")), "ETag %q != \"version\" %v", gr.ETag(), g["version"])
		t.Expect(gr.ETag() == resp.ETag(), "ETag mudou sem escrita")
		hr := call(t, t.E.RW, http.MethodHead, r.itemPath+id, client.Opts{})
		t.Expect(hr.Status == 200 && len(hr.Body) == 0 && hr.ETag() == gr.ETag(), "HEAD: status %d, corpo %d bytes, ETag %q", hr.Status, len(hr.Body), hr.ETag())
	}
}

// crudUpdate valida PATCH com If-Match.
func crudUpdate(t *T, r rspec) {
	coll, m, resp := made(t, r)
	id, p := str(m, "id"), r.patch(t)
	got, pr := patchOK(t, t.E.RW, r.itemPath+id, resp.ETag(), p)
	t.Expect(num(got, "version") == 2, "version=%v, esperado 2", got["version"])
	t.Expect(pr.ETag() == `"2"`, "ETag=%q, esperado \"2\"", pr.ETag())
	t.Expect(str(got, r.field) == p[r.field] || r.field == "", "campo %s não aplicado: %v", r.field, got[r.field])
	t.Expect(str(got, "id") == id, "id mudou")
	t.Expect(str(got, "created_at") == str(m, "created_at"), "created_at mudou")
	t.Expect(str(got, "updated_at") >= str(m, "updated_at"), "updated_at regrediu")
	t.Expect(jsonOf(obj(got, "extensions")["x-akconf"]) == `{"k":1}`, "extensions x-akconf não preservada: %s", jsonOf(got["extensions"]))
	if r.hasGet {
		g, _ := getOK(t, t.E.RW, r.itemPath+id)
		t.Expect(num(g, "version") == 2 && str(g, r.field) == p[r.field], "GET após PATCH diverge")
	} else {
		for _, it := range listOf(t, coll) {
			if str(it, "id") == id {
				t.Expect(num(it, "version") == 2, "listagem após PATCH com version=%v", it["version"])
			}
		}
	}
}

// crudDelete valida exclusão, tombstone e idempotência.
func crudDelete(t *T, r rspec) {
	coll, m, resp := made(t, r)
	id := str(m, "id")
	d := del(t, t.E.RW, r.itemPath+id, resp.ETag())
	t.Expect(d.Status == 204 && len(d.Body) == 0, "DELETE: status %d corpo %d bytes (esperado 204 vazio)", d.Status, len(d.Body))
	if r.hasGet {
		problem(t, call(t, t.E.RW, http.MethodGet, r.itemPath+id, client.Opts{}), 404, "not-found")
	}
	t.Expect(!has(listOf(t, coll), id), "tombstone ainda aparece na listagem")
	d2 := del(t, t.E.RW, r.itemPath+id, "")
	t.Expect(d2.Status == 204, "DELETE de tombstone: status %d, esperado 204 idempotente", d2.Status)
	problem(t, del(t, t.E.RW, r.itemPath+"akconf-inexistente", `"1"`), 404, "not-found")
}
