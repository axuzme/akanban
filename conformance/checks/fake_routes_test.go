package checks_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// qparams valida os parâmetros de query permitidos; responde 400 se houver desconhecido.
func (cx *ctx) qparams(allowed ...string) (url.Values, bool) {
	q := cx.r.URL.Query()
	ok := map[string]bool{"limit": true, "cursor": true, "include_deleted": true, "external_ref": true}
	for _, a := range allowed {
		ok[a] = true
	}
	for k := range q {
		if !ok[k] {
			cx.f.prob(cx.w, cx.r, 400, "validation-error", "filtro desconhecido", M{"errors": []any{M{"pointer": "?" + k, "detail": "desconhecido"}}}, nil)
			return nil, false
		}
	}
	if cx.f.mut["no_polling"] && q.Get("updated_since") != "" {
		notImpl(cx)
		return nil, false
	}
	return q, true
}

func cursorSig(payload string) string {
	m := hmac.New(sha256.New, []byte("cursor-key"))
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// less compara tuplas de chave.
func less(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// list pagina itens já filtrados por escopo, aplicando limit/cursor/include_deleted.
func (cx *ctx) list(items []*obj, key func(*obj) []string, q url.Values) {
	f := cx.f
	limit := 50
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			f.prob(cx.w, cx.r, 400, "validation-error", "limit inválido", M{"errors": []any{M{"pointer": "?limit", "detail": "inteiro ≥ 1"}}}, nil)
			return
		}
		limit = n
	}
	if limit > 200 {
		limit = 200
	}
	var scope []string
	for k, v := range q {
		if k != "limit" && k != "cursor" {
			scope = append(scope, k+"="+strings.Join(v, ","))
		}
	}
	sort.Strings(scope)
	sc := cx.r.URL.Path + "?" + strings.Join(scope, "&")
	var after []string
	curID := ""
	if c := q.Get("cursor"); c != "" && !f.mut["cursor_unchecked"] {
		parts := strings.SplitN(c, ".", 2)
		raw, err := base64.RawURLEncoding.DecodeString(parts[0])
		var cur struct {
			S string   `json:"s"`
			K []string `json:"k"`
			I string   `json:"i"`
		}
		if len(parts) != 2 || err != nil || parts[1] != cursorSig(parts[0]) || json.Unmarshal(raw, &cur) != nil || cur.S != sc {
			f.prob(cx.w, cx.r, 400, "invalid-cursor", "cursor inválido", nil, nil)
			return
		}
		after, curID = cur.K, cur.I
	}
	incl := q.Get("include_deleted") == "true"
	var live []*obj
	for _, o := range items {
		if o.deleted && !incl {
			continue
		}
		live = append(live, o)
	}
	if us := q.Get("updated_since"); us != "" {
		var kept []*obj
		for _, o := range live {
			if o.updatedAt > us || (f.mut["poll_nonstrict"] && o.updatedAt == us) {
				kept = append(kept, o)
			}
		}
		live = kept
		key = func(o *obj) []string { return []string{o.updatedAt, o.id} }
		if f.mut["poll_order_wrong"] {
			key = func(o *obj) []string { return []string{o.id} }
		}
	}
	sort.Slice(live, func(i, j int) bool { return less(key(live[i]), key(live[j])) })
	if o := f.objs[curID]; f.mut["derived"] && o != nil && !o.deleted {
		after = key(o) // host derived: o cursor ancora na identidade do último item, não no rank (que é reescrito)
	}
	var out []any
	has := false
	var last []string
	lastID := ""
	for _, o := range live {
		if after != nil && !less(after, key(o)) {
			continue
		}
		if len(out) == limit {
			has = true
			break
		}
		out = append(out, f.rep(o))
		last, lastID = key(o), o.id
	}
	var next any
	if has {
		pb, _ := json.Marshal(M{"s": sc, "k": last, "i": lastID})
		enc := base64.RawURLEncoding.EncodeToString(pb)
		next = enc + "." + cursorSig(enc)
	}
	if out == nil {
		out = []any{}
	}
	writeJSON(cx.w, 200, M{"items": out, "next_cursor": next, "has_more": has}, map[string]string{"X-Page-Limit": strconv.Itoa(limit)})
}

// byOrd/byRank são as chaves de ordenação.
func byOrd(o *obj) []string  { return []string{leftPad(o.ord), o.id} }
func byRank(o *obj) []string { return []string{str(o.data, "rank"), o.id} }
func leftPad(n int) string   { s := strconv.Itoa(n); return strings.Repeat("0", 12-len(s)) + s }

// children filtra objetos por tipo/pai (e board).
func (f *fake) children(kind, parent string) []*obj {
	var out []*obj
	for _, o := range f.objs {
		if o.kind == kind && o.parent == parent {
			out = append(out, o)
		}
	}
	return out
}

// notImpl responde 501 capability-unsupported.
func notImpl(cx *ctx) {
	if cx.f.mut["cap_404"] {
		cx.f.prob(cx.w, cx.r, 404, "not-found", "rota inexistente", nil, nil)
		return
	}
	cx.f.prob(cx.w, cx.r, 501, "capability-unsupported", "capability não suportada", nil, nil)
}

func lastOf(l []*obj) *obj {
	if len(l) == 0 {
		return &obj{data: M{"rank": ""}}
	}
	return l[len(l)-1]
}

// selector devolve a posição de inserção (índice em list = irmãos sem o item) conforme o corpo do move.
// O quê: exige exatamente um seletor (before_id|after_id|position); nenhum = fim. ok=false se já respondeu.
func (cx *ctx) selector(list []*obj, body M) (int, bool) {
	_, hb := body["before_id"]
	_, ha := body["after_id"]
	_, hp := body["position"]
	n := 0
	for _, h := range []bool{hb, ha, hp} {
		if h {
			n++
		}
	}
	bad := func(ptr, msg string) (int, bool) {
		cx.f.prob(cx.w, cx.r, 422, "validation-error", msg, M{"errors": []any{M{"pointer": ptr, "detail": msg}}}, nil)
		return 0, false
	}
	if n > 1 && !cx.f.mut["two_selectors"] {
		return bad("/before_id", "informe exatamente um de before_id, after_id, position")
	}
	idx := func(id string) int {
		for i, s := range list {
			if s.id == id {
				return i
			}
		}
		return -1
	}
	if cx.f.mut["move_ignores_ref"] && (hb || ha) {
		return len(list), true
	}
	switch {
	case hb:
		bid, _ := body["before_id"].(string)
		if i := idx(bid); i >= 0 {
			return i, true
		}
		return bad("/before_id", "before_id inválido")
	case ha:
		aid, _ := body["after_id"].(string)
		if i := idx(aid); i >= 0 {
			return i + 1, true
		}
		return bad("/after_id", "after_id inválido")
	case hp:
		if cx.f.mut["no_position"] {
			notImpl(cx)
			return 0, false
		}
		p, isNum := body["position"].(float64)
		if !isNum || p < 0 || p != float64(int(p)) {
			return bad("/position", "position deve ser inteiro ≥ 0")
		}
		if int(p) > len(list) {
			return len(list), true
		}
		return int(p), true
	}
	return len(list), true
}

// siblings devolve os irmãos vivos de self (mesmo escopo de ordem) sem ele, ordenados por rank.
func (cx *ctx) siblings(kind string, self *obj, col string) []*obj {
	var out []*obj
	for _, s := range cx.f.children(kind, self.parent) {
		if s.deleted || s.id == self.id {
			continue
		}
		if kind == "card" && str(s.data, "column_id") != col {
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return less(byRank(out[i]), byRank(out[j])) })
	return out
}

// rankAt calcula o rank fracionário para inserir no índice i da lista de irmãos.
func rankAt(list []*obj, i int) string {
	lo, hi := "", ""
	if i > 0 {
		lo = str(list[i-1].data, "rank")
	}
	if i < len(list) {
		hi = str(list[i].data, "rank")
	}
	return midRank(lo, hi)
}

// cardDest resolve a coluna destino do move de card (column_id, ou a do before_id/after_id, ou a atual).
func (cx *ctx) cardDest(o *obj) (string, bool) {
	if c, _ := cx.body["column_id"].(string); c != "" {
		if co := cx.f.objs[c]; co == nil || co.kind != "column" || co.board != o.board || co.deleted {
			cx.f.prob(cx.w, cx.r, 422, "validation-error", "column_id inválido", M{"errors": []any{M{"pointer": "/column_id", "detail": "inválido"}}}, nil)
			return "", false
		}
		return c, true
	}
	for _, k := range []string{"before_id", "after_id"} {
		if ref, _ := cx.body[k].(string); ref != "" && cx.f.objs[ref] != nil && cx.f.objs[ref].kind == "card" {
			return str(cx.f.objs[ref].data, "column_id"), true
		}
	}
	return str(o.data, "column_id"), true
}

// b62w8 codifica x em base62 (0-9A-Za-z) com largura fixa 8 (rank de fio dense-integer, spec 04 §4.9.1).
func b62w8(x int) string {
	b := make([]byte, 8)
	for i := 7; i >= 0; i-- {
		b[i] = alpha[x%62]
		x /= 62
	}
	return string(b)
}

// unb62 decodifica base62 de largura fixa; ok=false se houver símbolo fora do alfabeto.
func unb62(s string) (int, bool) {
	n := 0
	for _, c := range s {
		i := strings.IndexRune(alpha, c)
		if i < 0 {
			return 0, false
		}
		n = n*62 + i
	}
	return n, true
}

// dense reescreve os ranks de uma coluna como inteiros densos 0..n-1 (host derived); devolve se algum irmão mudou.
func (f *fake) dense(ordered []*obj, mover *obj) bool {
	changed := false
	for i, s := range ordered {
		r := b62w8(2*i + 1) // spec 04 §4.9.1
		if s.id != mover.id && str(s.data, "rank") != r {
			changed = true
		}
		s.data["rank"] = r
	}
	return changed
}

// move implementa os endpoints /move (card, column, item).
func (cx *ctx) move(kind string) {
	o := cx.load(kind, cx.p["id"])
	if o == nil || !cx.parseBody() {
		return
	}
	if im := cx.r.Header.Get("If-Match"); im != "" && im != `"`+strconv.Itoa(o.version)+`"` {
		cx.f.prob(cx.w, cx.r, 412, "version-conflict", "versão divergente", M{"current": cx.f.rep(o)}, etagHdr(o))
		return
	}
	ik := cx.c.client + "|" + cx.r.URL.Path + "|" + cx.r.Header.Get("Idempotency-Key")
	if k := cx.r.Header.Get("Idempotency-Key"); k != "" {
		if rec := cx.f.idem[ik]; rec != nil {
			rawJSON(cx.w, rec.status, rec.body, map[string]string{"Idempotent-Replayed": "true"})
			return
		}
	}
	from, col := str(o.data, "column_id"), str(o.data, "column_id")
	if kind == "card" {
		var ok bool
		if col, ok = cx.cardDest(o); !ok {
			return
		}
	}
	list := cx.siblings(kind, o, col)
	if kind == "column" || kind == "item" {
		if kind == "column" && cx.f.objs[o.board] != nil && cx.f.objs[o.board].data["columns_mutable"] == false {
			notImpl(cx)
			return
		}
	}
	at, ok := cx.selector(list, cx.body)
	if !ok {
		return
	}
	if _, usesPos := cx.body["position"]; usesPos && kind == "card" && !cx.f.mut["ignore_order_rev"] {
		if h := cx.r.Header.Get("Akanban-Expected-Order-Revision"); h != "" {
			cur := cx.f.orderRev(col)
			if h != cur {
				cx.f.prob(cx.w, cx.r, 409, "order-conflict", "order_revision divergente", M{"current_order_revision": cur}, nil)
				return
			}
		}
	}
	hdr := etagHdr(o)
	var reordered []string
	if kind == "card" {
		reordered = cx.applyCardMove(o, from, col, list, at)
		if len(reordered) > 0 {
			hdr["Akanban-Reordered-Columns"] = strings.Join(reordered, ",")
		}
	} else {
		o.data["rank"] = rankAt(list, at)
	}
	o.version++
	o.updatedAt = now()
	extra := ""
	if kind == "card" {
		extra = from + ">" + col
	}
	cx.f.emit(o, "moved", []string{"rank", "column_id"}, cx.origin, extra)
	for _, rc := range reordered {
		cx.f.emitReorder(o, rc, cx.origin)
	}
	b, _ := json.Marshal(cx.f.rep(o))
	if k := cx.r.Header.Get("Idempotency-Key"); k != "" {
		cx.f.idem[ik] = &idemRec{fp: "", status: 200, body: b}
	}
	rawJSON(cx.w, 200, b, hdr)
}

// applyCardMove aplica o move de card: rank, coluna, completed_at, order_revision e (derived) reescrita densa só no destino.
// Devolve as colunas de Akanban-Reordered-Columns: destino e origem (só no host derived).
func (cx *ctx) applyCardMove(o *obj, from, col string, list []*obj, at int) []string {
	f := cx.f
	o.data["column_id"] = col
	if co := f.objs[col]; co != nil && str(co.data, "category") == "done" {
		o.data["completed_at"] = now()
	} else if !f.mut["completed_not_cleared"] {
		o.data["completed_at"] = nil
	}
	f.bumpRev(col)
	if from != col {
		f.bumpRev(from)
	}
	if !f.mut["derived"] {
		o.data["rank"] = rankAt(list, at)
		if f.mut["stable_rewrites"] {
			f.dense(append(append(append([]*obj{}, list[:at]...), o), list[at:]...), o)
		}
		return nil
	}
	ordered := append(append(append([]*obj{}, list[:at]...), o), list[at:]...)
	f.dense(ordered, o) // ADENDO 3 C1: reescreve 0..n-1 SÓ no destino
	out := []string{col}
	if from != col {
		if f.mut["derived_rewrites_origin"] {
			f.dense(cx.siblings("card", o, from), o) // mutante: reescreve (compacta) a origem
		}
		if !f.mut["omit_origin_reordered"] {
			out = append(out, from) // a origem entra: pertença/order_revision mudou
		}
	}
	if f.mut["no_reordered_header"] {
		return nil
	}
	return out
}

var routes []route

func init() {
	r := func(method, path, scope string, h func(*ctx)) {
		routes = append(routes, route{method, strings.Split(strings.Trim(path, "/"), "/"), h, scope})
	}
	const R, W = "board:read", "board:write"
	r("GET", "/workspaces", R, func(cx *ctx) {
		var out []any
		for _, ws := range cx.f.ws {
			if ws.tenant == cx.c.tenant {
				out = append(out, wsRep(ws))
			}
		}
		writeJSON(cx.w, 200, M{"items": out, "next_cursor": nil, "has_more": false}, map[string]string{"X-Page-Limit": "50"})
	})
	r("POST", "/workspaces", W, notImpl)
	r("GET", "/workspaces/{id}", R, func(cx *ctx) {
		if ws := cx.f.ws[cx.p["id"]]; ws != nil && ws.tenant == cx.c.tenant {
			writeJSON(cx.w, 200, wsRep(ws), map[string]string{"ETag": `"1"`})
			return
		}
		cx.f.prob(cx.w, cx.r, 404, "not-found", "workspace não encontrado", nil, nil)
	})
	r("GET", "/workspaces/{id}/principals", R, notImpl)
	registerCRUD(r, R, W)
	registerHooks(r, R, W)
	for _, p := range []string{"/cards/{id}/attachments", "/boards/{id}/custom-fields"} {
		r("GET", p, R, notImpl)
		r("POST", p, W, notImpl)
	}
	r("DELETE", "/attachments/{id}", W, notImpl)
	r("PATCH", "/custom-fields/{id}", W, notImpl)
	r("DELETE", "/custom-fields/{id}", W, notImpl)
}

func wsRep(ws *wsState) M {
	return M{"id": ws.id, "version": 1, "name": "akconf workspace " + ws.tenant, "created_at": "2026-01-01T00:00:00Z", "updated_at": "2026-01-01T00:00:00Z", "external_refs": []any{}, "extensions": M{}}
}

var _ = http.StatusOK
