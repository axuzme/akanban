package checks

import (
	"net/http"
	"strconv"
	"time"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// feedResult é o resultado de percorrer o feed até o fim.
type feedResult struct {
	items  []M
	cursor string // next_cursor da última página ("" se nulo)
	hw     float64
}

// changesPath monta o caminho do feed.
func changesPath(t *T, limit int, cursor string) string {
	p := "/workspaces/" + t.E.WID + "/changes?limit=" + strconv.Itoa(limit)
	if cursor != "" {
		p += "&cursor=" + cursor
	}
	return p
}

// walkFeed percorre /changes a partir do cursor até has_more=false.
func walkFeed(t *T, cursor string, limit int) feedResult {
	var fr feedResult
	for i := 0; i < 500; i++ {
		r := call(t, t.E.RW, http.MethodGet, changesPath(t, limit, cursor), client.Opts{})
		if r.Status != 200 {
			t.Fatalf("GET changes: status %d (%.200s)", r.Status, r.Body)
		}
		m := r.Map()
		fr.items = append(fr.items, r.Items()...)
		fr.hw = num(m, "high_watermark")
		fr.cursor = str(m, "next_cursor")
		if m["has_more"] != true {
			return fr
		}
		t.Require(fr.cursor != "", "has_more=true sem next_cursor")
		cursor = fr.cursor
	}
	t.Fatalf("feed não terminou em 500 páginas")
	return fr
}

// lastItem devolve o último item do feed para o id do recurso.
func lastItem(items []M, id string) M {
	var out M
	for _, it := range items {
		if str(it, "id") == id {
			out = it
		}
	}
	return out
}

// syncChecks cobre o feed de mudanças, external_refs e Akanban-Origin (spec cap. 7).
func syncChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "sync", "write") }
	return []runner.Check{
		w(chk("AK-SYNC-001", "sync", 3, "§7.7.1", "Feed: página {items,next_cursor,has_more,high_watermark} com itens {seq,resource,id,op,version,at,origin,data}", func(t *T) {
			t.Fixture()
			mkCard(t, nil)
			r := call(t, t.E.RW, http.MethodGet, changesPath(t, 5, ""), client.Opts{})
			wantStatus(t, r, 200)
			m := r.Map()
			_, hm := m["has_more"].(bool)
			_, hw := m["high_watermark"].(float64)
			t.Expect(hm && hw, "has_more/high_watermark ausentes: %.200s", r.Body)
			t.Expect(r.Header.Get("X-Page-Limit") == "5", "X-Page-Limit=%q", r.Header.Get("X-Page-Limit"))
			t.Require(len(r.Items()) > 0, "feed vazio")
			for _, it := range r.Items() {
				for _, k := range []string{"seq", "resource", "id", "op", "version", "at", "data"} {
					t.Expect(it[k] != nil || (k == "version" && str(it, "op") == "reorder"), "item sem %q: %.150s", k, jsonOf(it))
				}
				t.Expect(str(it, "op") == "upsert" || str(it, "op") == "delete" || (str(it, "op") == "reorder" && t.E.Disc.Str("rank_stability", "stable") == "derived"), "op=%q", str(it, "op"))
				_, hasOrigin := it["origin"]
				t.Expect(hasOrigin, "item sem chave origin (null permitido)")
			}
		})),
		w(chk("AK-SYNC-002", "sync", 3, "§7.7.2.1", "seq estritamente crescente, sem repetição, atravessando páginas; high_watermark ≥ todo seq", func(t *T) {
			t.Fixture()
			for i := 0; i < 3; i++ {
				mkCard(t, nil)
			}
			fr := walkFeed(t, "", 4)
			var last float64
			for _, it := range fr.items {
				t.Expect(num(it, "seq") > last, "seq %v não > %v", it["seq"], last)
				last = num(it, "seq")
			}
			t.Expect(fr.hw >= last, "high_watermark %v < último seq %v", fr.hw, last)
		})),
		w(chk("AK-SYNC-003", "sync", 3, "§7.7.2.4", "Criação aparece como upsert com a representação COMPLETA e version", func(t *T) {
			t.Fixture()
			c := mkCard(t, M{"description": "completo"})
			it := lastItem(walkFeed(t, "", 50).items, str(c, "id"))
			t.Require(it != nil, "card criado ausente do feed")
			t.Expect(str(it, "op") == "upsert" && str(it, "resource") == "card" && num(it, "version") == 1, "item: %.200s", jsonOf(it))
			d := obj(it, "data")
			t.Expect(str(d, "title") == str(c, "title") && str(d, "description") == "completo" && str(d, "board_id") == t.E.BoardID, "data incompleto: %.250s", jsonOf(d))
		})),
		w(chk("AK-SYNC-004", "sync", 3, "§7.7.3.1", "Cursor retomável: do fim do feed, novas mudanças aparecem sem perda, sem repetir o que veio antes", func(t *T) {
			t.Fixture()
			fr := walkFeed(t, "", 3)
			if fr.cursor == "" {
				t.Skipf("servidor devolve next_cursor=null no fim do feed (sem cursor de continuação): não verificável")
			}
			var lastSeq float64
			for _, it := range fr.items {
				lastSeq = num(it, "seq")
			}
			a, b := str(mkCard(t, nil), "id"), str(mkCard(t, nil), "id")
			got := walkFeed(t, fr.cursor, 2)
			t.Expect(lastItem(got.items, a) != nil && lastItem(got.items, b) != nil, "novas mudanças perdidas após o cursor")
			for _, it := range got.items {
				t.Expect(num(it, "seq") > lastSeq, "item antigo repetido após o cursor (seq %v ≤ %v)", it["seq"], lastSeq)
			}
		})),
		w(chk("AK-SYNC-005", "sync", 3, "§7.6, §5.9", "DELETE vira op:delete com data {id, deleted_at} e SEM conteúdo; version incrementada", func(t *T) {
			t.Fixture()
			c := mkCard(t, M{"description": "pessoal-sync-akconf"})
			id := str(c, "id")
			del(t, t.E.RW, "/cards/"+id, `"1"`)
			it := lastItem(walkFeed(t, "", 50).items, id)
			t.Require(it != nil && str(it, "op") == "delete", "tombstone ausente/sem op delete: %.200s", jsonOf(it))
			d := obj(it, "data")
			t.Expect(str(d, "id") == id && str(d, "deleted_at") != "", "data do delete: %s", jsonOf(d))
			t.Expect(num(it, "version") == 2, "version do delete = %v", it["version"])
			for _, k := range []string{"title", "description"} {
				t.Expect(d[k] == nil, "tombstone do feed mantém %q", k)
			}
		})),
		w(chk("AK-SYNC-006", "sync", 3, "§7.7.3", "Ressincronização completa (sem cursor): board antes de colunas/cards, upserts do estado + tombstones, e continua com cursor sem perda", func(t *T) {
			t.Fixture()
			keep := mkCard(t, nil)
			gone := mkCard(t, nil)
			del(t, t.E.RW, "/cards/"+str(gone, "id"), `"1"`)
			fr := walkFeed(t, "", 7)
			idx := func(res, id string) int {
				for i, it := range fr.items {
					if str(it, "resource") == res && str(it, "id") == id {
						return i
					}
				}
				return -1
			}
			bi, ci, ki := idx("board", t.E.BoardID), idx("card", str(keep, "id")), idx("card", str(gone, "id"))
			t.Expect(bi >= 0 && ci >= 0 && ki >= 0, "snapshot incompleto: board@%d card@%d tombstone@%d", bi, ci, ki)
			t.Expect(bi < ci, "pai (board@%d) deve vir antes do filho (card@%d)", bi, ci)
			if len(t.E.ColIDs) > 0 && t.E.Disc.Has("columns_mutable") {
				ki := idx("column", t.E.ColIDs[0])
				t.Expect(ki >= 0 && ki < ci, "coluna@%d deve vir antes do card@%d", ki, ci)
			}
			t.Expect(str(lastItem(fr.items, str(gone, "id")), "op") == "delete", "estado final do card excluído no feed não é op delete")
		})),
		chk("AK-SYNC-007", "sync", 3, "§7.7.4", "Cursor adulterado → 400 invalid-cursor; cursor expirado (config) → 410 cursor-expired", func(t *T) {
			t.Fixture()
			problem(t, call(t, t.E.RW, http.MethodGet, changesPath(t, 5, "lixo-adulterado"), client.Opts{}), 400, "invalid-cursor")
			if c := t.E.Cfg.ExpiredChangesCursor; c != "" {
				problem(t, call(t, t.E.RW, http.MethodGet, changesPath(t, 5, c), client.Opts{}), 410, "cursor-expired")
			}
		}),
		w(chk("AK-SYNC-008", "sync", 3, "§7.5.3", "Conflito: 412 → re-GET → merge campo a campo → 200; nenhuma mudança perdida", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			id := "/cards/" + str(c, "id")
			a := map[string]string{"Akanban-Origin": "akconf-a"}
			b := map[string]string{"Akanban-Origin": "akconf-b", "If-Match": `"1"`}
			ra := call(t, t.E.RW, http.MethodPatch, id, client.Opts{JSON: M{"title": t.E.Name("de-a")}, Header: map[string]string{"Akanban-Origin": a["Akanban-Origin"], "If-Match": `"1"`}})
			wantStatus(t, ra, 200)
			rb := call(t, t.E.RW, http.MethodPatch, id, client.Opts{JSON: M{"description": "de-b"}, Header: b})
			problem(t, rb, 412, "version-conflict")
			cur := obj(rb.Map(), "current")
			t.Require(cur != nil && str(cur, "title") == t.E.Name("de-a"), "current não reflete a escrita de A")
			rb2 := call(t, t.E.RW, http.MethodPatch, id, client.Opts{JSON: M{"description": "de-b"}, Header: map[string]string{"Akanban-Origin": "akconf-b", "If-Match": rb.ETag()}})
			wantStatus(t, rb2, 200)
			m := rb2.Map()
			t.Expect(str(m, "title") == t.E.Name("de-a") && str(m, "description") == "de-b" && num(m, "version") == 3, "merge final: %.200s", jsonOf(m))
		})),
		w(chk("AK-SYNC-009", "sync", 3, "§7.9", "Akanban-Origin → origin do feed; valor inválido é tratado como ausente (escrita prossegue, origin null); não afeta authz", func(t *T) {
			t.Fixture()
			ok := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: cardBody(t, "org1"), Header: map[string]string{"Akanban-Origin": "akconf-sync"}})
			bad := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: cardBody(t, "org2"), Header: map[string]string{"Akanban-Origin": "Origem Inválida!!"}})
			plain := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: cardBody(t, "org3")})
			t.Require(ok.Status == 201 && bad.Status == 201 && plain.Status == 201, "POST: %d/%d/%d", ok.Status, bad.Status, plain.Status)
			items := walkFeed(t, "", 50).items
			t.Expect(str(lastItem(items, str(ok.Map(), "id")), "origin") == "akconf-sync", "origin=%v", lastItem(items, str(ok.Map(), "id"))["origin"])
			t.Expect(lastItem(items, str(bad.Map(), "id"))["origin"] == nil, "origin inválido virou %v (esperado null)", lastItem(items, str(bad.Map(), "id"))["origin"])
			t.Expect(lastItem(items, str(plain.Map(), "id"))["origin"] == nil, "sem Akanban-Origin, origin deveria ser null")
			if ro := t.E.RO; ro != nil {
				r := call(t, ro, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: cardBody(t, "org4"), Header: map[string]string{"Akanban-Origin": "akconf-sync"}})
				problem(t, r, 403, "insufficient-scope")
			}
		})),
		needs(w(chk("AK-SYNC-010", "sync", 3, "§7.9.2, §6.2.1", "Akanban-Origin propaga em akanbanorigin do evento de webhook; akanbanseq do evento == seq do feed", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			c := create(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", cardBody(t, "org5"), map[string]string{"Akanban-Origin": "akconf-sync"})
			ev, _ := waitEvent(t, s, 20*time.Second, evOf("card.created", str(c, "id")))
			t.Expect(str(ev, "akanbanorigin") == "akconf-sync", "akanbanorigin=%v", ev["akanbanorigin"])
			it := lastItem(walkFeed(t, "", 50).items, str(c, "id"))
			t.Require(it != nil, "card ausente do feed")
			t.Expect(num(ev, "akanbanseq") == num(it, "seq"), "akanbanseq %v != seq do feed %v", ev["akanbanseq"], it["seq"])
		})), "webhooks"),
		w(chk("AK-SYNC-011", "sync", 3, "§7.7.2.7", "Cliente sem grant ao board: feed não contém os recursos do board (nem vaza título)", func(t *T) {
			t.Fixture()
			ng := t.NeedClient(t.E.NG, "no_grant")
			c := mkCard(t, nil)
			r := call(t, ng, http.MethodGet, changesPath(t, 200, ""), client.Opts{})
			if r.Status == 200 {
				t.Expect(lastItem(r.Items(), str(c, "id")) == nil && lastItem(r.Items(), t.E.BoardID) == nil, "feed do cliente sem grant contém recursos do board")
				noLeak(t, r, t.E.Name("fixture"), str(c, "title"))
			} else {
				t.Expect(r.Status == 404 || r.Status == 403, "status %d", r.Status)
			}
		})),
		w(chk("AK-SYNC-012", "sync", 3, "§7.7.1", "limit do feed acima de page_max é clampado", func(t *T) {
			t.Fixture()
			pm := t.E.Disc.Limit("page_max", 200)
			r := call(t, t.E.RW, http.MethodGet, changesPath(t, pm+500, ""), client.Opts{})
			wantStatus(t, r, 200)
			t.Expect(r.Header.Get("X-Page-Limit") == strconv.Itoa(pm) && len(r.Items()) <= pm, "X-Page-Limit=%q items=%d", r.Header.Get("X-Page-Limit"), len(r.Items()))
		})),
	}
}

// externalRefChecks cobre external_refs: gravação, filtro e unicidade (spec cap. 3).
func externalRefChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "external_refs", "write") }
	ref := func(sys, id string) []any { return []any{M{"system": sys, "id": id}} }
	return []runner.Check{
		w(chk("AK-XREF-001", "external_refs", 3, "§3.5", "external_refs gravados na criação, devolvidos e filtráveis por external_ref=<system>:<id>", func(t *T) {
			t.Fixture()
			x := "x" + t.E.Tag + itoa(next())
			c := mkCard(t, M{"external_refs": ref("akconf", x)})
			t.Expect(jsonOf(c["external_refs"]) == jsonOf(ref("akconf", x)), "external_refs=%s", jsonOf(c["external_refs"]))
			r := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?external_ref=akconf:"+x, client.Opts{})
			wantStatus(t, r, 200)
			t.Expect(len(r.Items()) == 1 && str(r.Items()[0], "id") == str(c, "id"), "filtro devolveu %v", ids(r.Items()))
			e := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?external_ref=akconf:nao-existe-"+x, client.Opts{})
			wantStatus(t, e, 200)
			t.Expect(len(e.Items()) == 0, "filtro sem match devolveu itens")
		})),
		w(chk("AK-XREF-002", "external_refs", 3, "§3.3", "Unicidade de (system,id) no workspace: duplicata em POST/PATCH → 409 conflict", func(t *T) {
			t.Fixture()
			x := "u" + t.E.Tag + itoa(next())
			mkCard(t, M{"external_refs": ref("akconf", x)})
			b := cardBody(t, "dup")
			b["external_refs"] = ref("akconf", x)
			problem(t, call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: b}), 409, "conflict")
			other := mkCard(t, nil)
			r := mergePatch(t, "/cards/"+str(other, "id"), `"1"`, M{"external_refs": ref("akconf", x)})
			problem(t, r, 409, "conflict")
		})),
		w(chk("AK-XREF-003", "external_refs", 3, "§3.2", "Formato inválido (system maiúsculo/vazio, id vazio) → 422 validation-error", func(t *T) {
			t.Fixture()
			for _, bad := range [][]any{ref("AKConf", "1"), ref("", "1"), ref("akconf", ""), {M{"system": "akconf"}}} {
				b := cardBody(t, "xref3")
				b["external_refs"] = bad
				r := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: b})
				t.Expect(r.Status == 422 && r.IsProblemJSON(), "external_refs %s: status %d", jsonOf(bad), r.Status)
			}
		})),
		w(chk("AK-XREF-004", "external_refs", 3, "§5.6.2", "PATCH substitui o array external_refs (ler-mesclar-enviar) e preserva o par vinculado", func(t *T) {
			t.Fixture()
			x := "a" + t.E.Tag + itoa(next())
			c := mkCard(t, M{"external_refs": ref("akconf", x)})
			both := append(ref("akconf", x), M{"system": "outra-ferramenta", "id": "id-" + x})
			got, _ := patchOK(t, t.E.RW, "/cards/"+str(c, "id"), `"1"`, M{"external_refs": both})
			t.Expect(len(arr(got, "external_refs")) == 2, "external_refs=%s", jsonOf(got["external_refs"]))
			r := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?external_ref=outra-ferramenta:id-"+x, client.Opts{})
			t.Expect(len(r.Items()) == 1, "filtro pelo segundo par não encontra o card")
		})),
	}
}
