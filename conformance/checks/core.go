package checks

import (
	"net/http"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

var (
	categories = map[string]bool{"todo": true, "doing": true, "done": true, "cancelled": true}
	priorities = map[string]bool{"none": true, "low": true, "normal": true, "high": true, "urgent": true}
)

// firstCard devolve um card existente do board (ou pula o check).
func firstCard(t *T) M {
	r := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?limit=1", client.Opts{})
	if r.Status != 200 || len(r.Items()) == 0 {
		if t.E.Disc.Has("write") {
			return mkCard(t, nil)
		}
		t.Skipf("board de teste sem cards para ler")
	}
	return r.Items()[0]
}

// coreChecks cobre a leitura de L1: workspaces, boards, colunas e cards.
func coreChecks() []runner.Check {
	return []runner.Check{
		chk("AK-CORE-001", "core", 1, "§2.1", "GET /workspaces: página de workspaces {id,name,version,created_at,updated_at}", func(t *T) {
			t.Fixture()
			r := call(t, t.E.RW, http.MethodGet, "/workspaces", client.Opts{})
			wantStatus(t, r, 200)
			t.Require(len(r.Items()) > 0, "sem workspaces")
			for _, w := range r.Items() {
				t.Expect(str(w, "id") != "" && str(w, "name") != "" && num(w, "version") >= 1 && str(w, "created_at") != "", "workspace: %.200s", jsonOf(w))
			}
		}),
		chk("AK-CORE-002", "core", 1, "§5.4.1", "GET /workspaces/{wid}: 200 com ETag \"<version>\"; id inexistente → 404 problem", func(t *T) {
			t.Fixture()
			m, r := getOK(t, t.E.RW, "/workspaces/"+t.E.WID)
			t.Expect(str(m, "id") == t.E.WID && r.ETag() == etagOf(num(m, "version")), "id/ETag: %q %q", str(m, "id"), r.ETag())
			problem(t, call(t, t.E.RW, http.MethodGet, "/workspaces/akconf-inexistente", client.Opts{}), 404, "not-found")
		}),
		chk("AK-CORE-003", "core", 1, "§2.2", "Board: {id,workspace_id,name,archived(bool),version} e presente na listagem do workspace", func(t *T) {
			t.Fixture()
			m, r := getOK(t, t.E.RW, "/boards/"+t.E.BoardID)
			_, isBool := m["archived"].(bool)
			t.Expect(str(m, "id") == t.E.BoardID && str(m, "workspace_id") == t.E.WID && str(m, "name") != "" && isBool, "board: %.250s", jsonOf(m))
			t.Expect(r.ETag() == etagOf(num(m, "version")), "ETag %q", r.ETag())
			t.Expect(has(listAll(t, t.E.RW, "/workspaces/"+t.E.WID+"/boards", 0), t.E.BoardID), "board fora da listagem")
		}),
		chk("AK-CORE-004", "core", 1, "§2.3, §2.4", "Colunas: {id,board_id,name,rank,category∈enum,implicit}; sem colunas declaradas = uma implícita", func(t *T) {
			t.Fixture()
			cols := listAll(t, t.E.RW, "/boards/"+t.E.BoardID+"/columns", 0)
			t.Require(len(cols) > 0, "board sem colunas (nem implícita)")
			for _, c := range cols {
				_, imp := c["implicit"].(bool)
				t.Expect(str(c, "id") != "" && str(c, "board_id") == t.E.BoardID && str(c, "name") != "" && categories[str(c, "category")] && imp, "coluna: %.250s", jsonOf(c))
			}
			if !t.E.Disc.Has("columns") {
				t.Expect(len(cols) == 1 && cols[0]["implicit"] == true, "columns=false exige exatamente 1 coluna implicit:true")
			}
		}),
		chk("AK-CORE-005", "core", 1, "§2.5", "Card: campos obrigatórios e tipos (title, column_id, rank, priority∈enum, description_format, all_day, assignees[], label_ids[], custom_fields{})", func(t *T) {
			t.Fixture()
			c := firstCard(t)
			m, r := getOK(t, t.E.RW, "/cards/"+str(c, "id"))
			t.Expect(r.ETag() == etagOf(num(m, "version")), "ETag %q", r.ETag())
			t.Expect(str(m, "title") != "" && str(m, "board_id") == t.E.BoardID && str(m, "column_id") != "", "card: %.250s", jsonOf(m))
			t.Expect(priorities[str(m, "priority")], "priority=%q", str(m, "priority"))
			t.Expect(str(m, "description_format") == "plain" || str(m, "description_format") == "markdown", "description_format=%q", str(m, "description_format"))
			_, ad := m["all_day"].(bool)
			_, as := m["assignees"].([]any)
			_, ls := m["label_ids"].([]any)
			_, cf := m["custom_fields"].(M)
			t.Expect(ad && as && ls && cf, "tipos de all_day/assignees/label_ids/custom_fields incorretos")
			t.Expect(str(m, "rank") != "", "card sem rank")
		}),
		chk("AK-CORE-006", "core", 1, "§5.11", "Filtros de cards: column_id (e updated_since, com polling) restringem; id inexistente → lista vazia (não 404)", func(t *T) {
			t.Fixture()
			c := firstCard(t)
			r := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?column_id="+str(c, "column_id"), client.Opts{})
			wantStatus(t, r, 200)
			for _, it := range r.Items() {
				t.Expect(str(it, "column_id") == str(c, "column_id"), "filtro column_id devolveu outra coluna")
			}
			e := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?column_id=akconf-inexistente", client.Opts{})
			t.Expect(e.Status == 200 && len(e.Items()) == 0, "column_id inexistente: status %d itens %d", e.Status, len(e.Items()))
			if t.E.Disc.Has("polling") {
				f := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?updated_since=2999-01-01T00:00:00Z", client.Opts{})
				t.Expect(f.Status == 200 && len(f.Items()) == 0, "updated_since futuro: status %d itens %d", f.Status, len(f.Items()))
			}
		}),
	}
}
