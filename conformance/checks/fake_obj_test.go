package checks_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// obj é um recurso persistido no fake.
type obj struct {
	id, kind, tenant, ws, board, parent string
	data                                M
	version, ord                        int
	deleted                             bool
	createdAt, updatedAt, deletedAt     string
}

const alpha = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }

// midRank calcula um rank estritamente entre a e b (b="" = fim).
func midRank(a, b string) string {
	if b != "" {
		n := 0
		for n < len(b) && charAt(a, n) == b[n] {
			n++
		}
		if n > 0 {
			ra := ""
			if n < len(a) {
				ra = a[n:]
			}
			return b[:n] + midRank(ra, b[n:])
		}
	}
	da, db := 0, 62
	if a != "" {
		da = strings.IndexByte(alpha, a[0])
	}
	if b != "" {
		db = strings.IndexByte(alpha, b[0])
	}
	if db-da > 1 {
		return string(alpha[(da+db)/2])
	}
	if len(b) > 1 {
		return b[:1]
	}
	ra := ""
	if len(a) > 1 {
		ra = a[1:]
	}
	return string(alpha[da]) + midRank(ra, "")
}

func charAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return '0'
}

// newObj cria e registra um objeto.
func (f *fake) newObj(kind, tenant, ws, board, parent string, data M) *obj {
	f.ord++
	o := &obj{id: f.newID(kind, f.ord), kind: kind, tenant: tenant, ws: ws, board: board, parent: parent, data: data,
		version: 1, ord: f.ord, createdAt: now(), updatedAt: now()}
	if data["external_refs"] == nil {
		data["external_refs"] = []any{}
	}
	if data["extensions"] == nil {
		data["extensions"] = M{}
	}
	f.objs[o.id] = o
	return o
}

// newID gera ids opacos com '_', '~' e '.' (a suíte jamais pode parsear ids). O mutante
// bad_id_charset usa ':' (fora do charset do protocolo, §1.5.1).
func (f *fake) newID(kind string, n int) string {
	if f.mut["bad_id_charset"] {
		return fmt.Sprintf("%s:%d", kind, n)
	}
	return fmt.Sprintf("%s_%d~v.1", kind, n)
}

// bumpRev marca a mudança de pertença/ordem da coluna (ADENDO 3 C2: a order_revision é derivada na leitura,
// então aqui só avança updated_at no host derived, sem tocar version).
func (f *fake) bumpRev(colID string) {
	if c := f.objs[colID]; c != nil && c.kind == "column" && f.mut["derived"] {
		c.updatedAt = now() // §7.13.4: o servidor polling avança updated_at com a ordem (sem version++)
	}
}

// orderRev calcula a order_revision OPACA da coluna: sha256 truncado (16 bytes, hex) da lista ordenada de ids
// vivos (ADENDO 3 C2). Pode voltar ao mesmo valor se a ordem for restaurada. Mutantes: static_order_rev (nunca muda),
// int_order_rev (devolve inteiro, violando o tipo string).
func (f *fake) orderRev(colID string) any {
	if f.mut["int_order_rev"] {
		return 7
	}
	if f.mut["static_order_rev"] {
		return "0000"
	}
	var cards []*obj
	for _, c := range f.objs {
		if c.kind == "card" && !c.deleted && str(c.data, "column_id") == colID {
			cards = append(cards, c)
		}
	}
	sort.Slice(cards, func(i, j int) bool { return less(byRank(cards[i]), byRank(cards[j])) })
	ids := make([]string, 0, len(cards))
	for _, c := range cards {
		ids = append(ids, c.id)
	}
	sum := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	return hex.EncodeToString(sum[:16])
}

// rep monta a representação de fio do objeto.
func (f *fake) rep(o *obj) M {
	if o.deleted && !f.mut["no_scrub"] {
		return M{"id": o.id, "resource": o.kind, "version": o.version, "deleted_at": o.deletedAt}
	}
	m := M{"id": o.id, "version": o.version, "created_at": o.createdAt, "updated_at": o.updatedAt}
	if o.deleted {
		m["deleted_at"] = o.deletedAt
	}
	for k, v := range o.data {
		m[k] = v
	}
	switch o.kind {
	case "board":
		m["workspace_id"] = o.ws
	case "column", "label":
		m["board_id"] = o.board
		if o.kind == "column" {
			m["order_revision"] = f.orderRev(o.id)
		}
	case "card":
		m["board_id"] = o.board
		if f.mut["plain_only"] {
			m["description_format"] = "plain" // host plain-only: degrada markdown sem erro (ADENDO 3)
		}
	case "checklist", "comment":
		m["card_id"] = o.parent
	case "item":
		m["checklist_id"] = o.parent
	}
	return m
}

// granted informa se o cliente enxerga o board do objeto.
func (f *fake) granted(c claims, o *obj) bool {
	if o.deleted && !f.mut["_never"] {
		return false
	}
	if o.tenant != c.tenant {
		return false
	}
	if c.client == "no_grant" && o.board != "" {
		return false
	}
	return true
}

// load carrega um objeto acessível ou responde 404.
func (cx *ctx) load(kind, id string) *obj {
	o := cx.f.objs[id]
	if o == nil || o.kind != kind || !cx.f.granted(cx.c, o) || (o.board != "" && cx.f.objs[o.board] != nil && cx.f.objs[o.board].deleted) {
		detail := "recurso não encontrado"
		if cx.f.mut["leak_on_404"] && o != nil {
			detail = "recurso " + fmt.Sprint(o.data["name"], o.data["title"]) + " pertence a outro tenant"
		}
		cx.f.prob(cx.w, cx.r, 404, "not-found", detail, nil, nil)
		return nil
	}
	return o
}

// parseBody lê o corpo JSON (415/400 conforme o caso). Devolve false se já respondeu.
func (cx *ctx) parseBody() bool {
	ct := cx.r.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") && !strings.HasPrefix(ct, "application/merge-patch+json") {
		cx.f.prob(cx.w, cx.r, 415, "unsupported-media-type", "Content-Type não suportado", nil, nil)
		return false
	}
	if err := json.Unmarshal(cx.raw, &cx.body); err != nil || cx.body == nil {
		cx.f.prob(cx.w, cx.r, 400, "validation-error", "JSON inválido", nil, nil)
		return false
	}
	return true
}

type kspec struct {
	writable []string
	required []string
	ranked   bool
}

var kinds = map[string]kspec{
	"board":      {[]string{"name", "description", "archived", "external_refs", "extensions"}, []string{"name"}, false},
	"column":     {[]string{"name", "category", "color", "wip_limit", "is_terminal", "role", "external_refs", "extensions"}, []string{"name", "category"}, true},
	"card":       {[]string{"title", "description", "description_format", "priority", "start_at", "due_at", "all_day", "label_ids", "custom_fields", "external_refs", "extensions", "column_id", "assignees", "parent_card_id"}, []string{"title"}, true},
	"label":      {[]string{"name", "color", "external_refs", "extensions"}, []string{"name", "color"}, false},
	"checklist":  {[]string{"title", "external_refs", "extensions"}, nil, true},
	"item":       {[]string{"text", "done", "assignee", "due_at", "external_refs", "extensions"}, []string{"text"}, true},
	"comment":    {[]string{"body", "body_format", "external_refs", "extensions"}, []string{"body"}, false},
	"dependency": {[]string{"depends_on_card_id", "type", "external_refs", "extensions"}, []string{"depends_on_card_id"}, false},
}

var (
	refSys  = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	dateRe  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}:\d{2}(\.\d+)?Z)?$`)
	enumVal = map[string][]string{"priority": {"none", "low", "normal", "high", "urgent"}, "category": {"todo", "doing", "done", "cancelled"},
		"description_format": {"plain", "markdown"}, "body_format": {"plain", "markdown"},
		"role": {"backlog", "in_progress", "review", "done"}, "type": {"finish_to_start", "start_to_start", "finish_to_finish", "start_to_finish"}}
	maxLen = map[string]int{"title": 500, "description": 100000, "body": 20000, "text": 1000, "name": 200}
)

// validate valida o corpo; devolve errors[] (pointer/detail). Campos fora de writable → erro.
func (cx *ctx) validate(kind string, body M, create bool, board string) []any {
	ks := kinds[kind]
	var errs []any
	bad := func(p, d string) { errs = append(errs, M{"pointer": "/" + p, "detail": d}) }
	allowed := map[string]bool{}
	for _, w := range ks.writable {
		allowed[w] = true
	}
	if !create {
		delete(allowed, "column_id")
		delete(allowed, "parent_card_id")
	}
	for k := range body {
		if !allowed[k] {
			if cx.f.mut["mass_assign_ignore"] {
				delete(body, k)
				continue
			}
			bad(k, "campo não permitido ou somente leitura")
		}
	}
	if create {
		for _, r := range ks.required {
			if _, ok := body[r]; !ok {
				bad(r, "obrigatório")
			}
		}
	}
	for k, v := range body {
		if v == nil {
			if k == "role" {
				continue
			}
			if create || contains(ks.required, k) {
				bad(k, "não pode ser nulo")
			}
			continue
		}
		switch k {
		case "title", "name", "description", "body", "text", "color", "category", "priority", "description_format", "body_format", "start_at", "due_at", "role", "type", "depends_on_card_id":
			s, ok := v.(string)
			if !ok {
				bad(k, "deve ser string")
				continue
			}
			if m, has := maxLen[k]; has && len(s) > m {
				bad(k, "excede o tamanho máximo")
			}
			if (k == "title" || k == "name" || k == "text") && s == "" {
				bad(k, "não pode ser vazio")
			}
			if e, has := enumVal[k]; has && !contains(e, s) {
				bad(k, "valor fora do enum")
			}
			if (k == "start_at" || k == "due_at") && !dateRe.MatchString(s) {
				bad(k, "data inválida")
			}
		case "all_day", "done", "archived", "is_terminal":
			if _, ok := v.(bool); !ok {
				bad(k, "deve ser booleano")
			}
		case "external_refs":
			a, ok := v.([]any)
			if !ok {
				bad(k, "deve ser array")
			}
			for _, e := range a {
				em, _ := e.(M)
				if !refSys.MatchString(str(em, "system")) || str(em, "id") == "" {
					bad(k, "external_ref inválido")
				}
			}
		case "label_ids":
			a, _ := v.([]any)
			for _, id := range a {
				if l := cx.f.objs[fmt.Sprint(id)]; l == nil || l.kind != "label" || l.board != board || l.deleted {
					bad(k, "label inexistente")
				}
			}
		}
	}
	return errs
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func (cx *ctx) invalid(errs []any) bool {
	if len(errs) == 0 {
		return false
	}
	cx.f.prob(cx.w, cx.r, 422, "validation-error", "corpo inválido", M{"errors": errs}, nil)
	return true
}

// etagHdr formata o ETag do objeto.
func etagHdr(o *obj) map[string]string {
	return map[string]string{"ETag": `"` + strconv.Itoa(o.version) + `"`}
}

// refConflict verifica unicidade de external_refs no workspace (exceto o próprio objeto).
func (f *fake) refConflict(ws string, self string, refs any) bool {
	a, _ := refs.([]any)
	for _, r := range a {
		rm, _ := r.(M)
		for _, o := range f.objs {
			if o.ws != ws || o.deleted || o.id == self {
				continue
			}
			for _, x := range o.data["external_refs"].([]any) {
				if xm, _ := x.(M); str(xm, "system") == str(rm, "system") && str(xm, "id") == str(rm, "id") {
					return true
				}
			}
		}
	}
	return false
}

// endRank devolve o rank de um novo item no fim do escopo: inteiro crescente no host derived, fracionário no stable.
func (f *fake) endRank(kind, parent, column string) string {
	if kind == "card" && f.mut["derived"] {
		last := f.lastRank(kind, parent, column) // lacunas na origem são aceitas: próximo = maior + 1
		if n, ok := unb62(last); ok && last != "" {
			return b62w8(n + 2)
		}
		return b62w8(1)
	}
	return midRank(f.lastRank(kind, parent, column), "")
}

// lastRank devolve o maior rank entre os irmãos vivos (escopo = pai/coluna).
func (f *fake) lastRank(kind, parent, column string) string {
	best := ""
	for _, o := range f.objs {
		if o.kind == kind && o.parent == parent && !o.deleted && (column == "" || o.data["column_id"] == column) {
			if r := str(o.data, "rank"); r > best {
				best = r
			}
		}
	}
	return best
}

// idemFP calcula a impressão digital do corpo.
func idemFP(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// handleCreate é o POST de criação genérico (com Idempotency-Key).
func (cx *ctx) create(kind string, ws, board, parent string, ensure func(M) (M, bool)) {
	f := cx.f
	key := cx.r.Header.Get("Idempotency-Key")
	ik := cx.c.client + "|" + cx.c.tenant + "|" + cx.r.Method + "|" + cx.r.URL.Path + "|" + key
	if key != "" && !f.mut["no_idem"] {
		if len(key) > 255 {
			f.prob(cx.w, cx.r, 422, "validation-error", "Idempotency-Key longa demais", M{"errors": []any{M{"pointer": "/Idempotency-Key", "detail": "máx. 255"}}}, nil)
			return
		}
		if rec := f.idem[ik]; rec != nil {
			if rec.fp != idemFP(cx.raw) {
				f.prob(cx.w, cx.r, 422, "idempotency-key-reuse", "chave reutilizada com corpo diferente", nil, nil)
				return
			}
			h := map[string]string{"Idempotent-Replayed": "true"}
			for k, v := range rec.hdr {
				h[k] = v
			}
			rawJSON(cx.w, rec.status, rec.body, h)
			return
		}
	}
	if !cx.parseBody() {
		return
	}
	data := M{}
	for k, v := range cx.body {
		data[k] = v
	}
	if b := f.objs[board]; b != nil && b.data["archived"] == true && kind != "board" {
		f.prob(cx.w, cx.r, 409, "conflict", "board arquivado", nil, nil)
		return
	}
	if cx.invalid(cx.validate(kind, cx.body, true, board)) {
		return
	}
	data = M{}
	for k, v := range cx.body {
		data[k] = v
	}
	if ensure != nil {
		var ok bool
		if data, ok = ensure(data); !ok {
			return
		}
	}
	if f.refConflict(ws, "", data["external_refs"]) {
		f.prob(cx.w, cx.r, 409, "conflict", "external_ref já existe no workspace", nil, nil)
		return
	}
	o := f.newObj(kind, cx.c.tenant, ws, board, parent, data)
	if kind == "board" {
		o.board = o.id
		data["columns_mutable"] = true
	}
	if kinds[kind].ranked {
		col := ""
		if kind == "card" {
			col, _ = data["column_id"].(string)
		}
		data["rank"] = f.endRank(kind, parent, col)
		if kind == "card" {
			f.bumpRev(col)
		}
	}
	rep := f.rep(o)
	f.emit(o, "created", nil, cx.origin, "")
	hdr := etagHdr(o)
	hdr["Location"] = "/akanban/v1/" + kind + "s/" + o.id
	b, _ := json.Marshal(rep)
	if key != "" && !f.mut["no_idem"] {
		f.idem[ik] = &idemRec{fp: idemFP(cx.raw), status: 201, body: b, hdr: hdr}
	}
	rawJSON(cx.w, 201, b, hdr)
}

// preconditions aplica If-Match; devolve false se já respondeu.
func (cx *ctx) preconditions(o *obj) bool {
	if cx.f.mut["ignore_if_match"] {
		return true
	}
	im := cx.r.Header.Get("If-Match")
	if im == "" {
		cx.f.prob(cx.w, cx.r, 428, "precondition-required", "If-Match obrigatório", nil, nil)
		return false
	}
	if im != `"`+strconv.Itoa(o.version)+`"` {
		cx.f.prob(cx.w, cx.r, 412, "version-conflict", "versão divergente", M{"current": cx.f.rep(o)}, etagHdr(o))
		return false
	}
	return true
}

// get responde GET de um objeto.
func (cx *ctx) get(kind string) {
	o := cx.load(kind, cx.p["id"])
	if o == nil {
		return
	}
	writeJSON(cx.w, 200, cx.f.rep(o), etagHdr(o))
}

// patch implementa PATCH merge.
func (cx *ctx) patch(kind string) {
	o := cx.load(kind, cx.p["id"])
	if o == nil || !cx.preconditions(o) || !cx.parseBody() {
		return
	}
	if cx.invalid(cx.validate(kind, cx.body, false, o.board)) {
		return
	}
	if r, ok := cx.body["external_refs"]; ok && cx.f.refConflict(o.ws, o.id, r) {
		cx.f.prob(cx.w, cx.r, 409, "conflict", "external_ref já existe no workspace", nil, nil)
		return
	}
	var changed []string
	for k, v := range cx.body {
		changed = append(changed, k)
		switch {
		case v == nil && k == "role":
			o.data[k] = nil
		case v == nil:
			delete(o.data, k)
		case k == "extensions" || k == "custom_fields":
			mm, _ := o.data[k].(M)
			if mm == nil {
				mm = M{}
			}
			for ek, ev := range v.(M) {
				if ev == nil {
					delete(mm, ek)
				} else {
					mm[ek] = ev
				}
			}
			o.data[k] = mm
		default:
			o.data[k] = v
		}
	}
	sort.Strings(changed)
	if kind == "item" {
		if d, ok := cx.body["done"]; ok {
			if d == true {
				o.data["done_at"] = now()
			} else {
				o.data["done_at"] = nil
			}
		}
	}
	if kind == "comment" && cx.body["body"] != nil {
		o.data["edited_at"] = now()
	}
	o.version++
	o.updatedAt = now()
	cx.f.emit(o, "updated", changed, cx.origin, "")
	writeJSON(cx.w, 200, cx.f.rep(o), etagHdr(o))
}

// tombstone marca o objeto (e filhos) como excluído, apagando o conteúdo.
func (f *fake) tombstone(o *obj, origin string) {
	if o.deleted {
		return
	}
	for _, ch := range f.objs {
		if ch.parent == o.id || (o.kind == "board" && ch.board == o.id && ch.id != o.id) {
			f.tombstone(ch, origin)
		}
	}
	o.deleted, o.deletedAt = true, now()
	o.updatedAt = o.deletedAt
	if o.kind == "card" {
		f.bumpRev(str(o.data, "column_id"))
	}
	o.version++
	f.emit(o, "deleted", nil, origin, "")
}

// del implementa DELETE com tombstone idempotente.
func (cx *ctx) del(kind string, pre func(*obj) bool) {
	o := cx.f.objs[cx.p["id"]]
	if o != nil && o.kind == kind && o.deleted && o.tenant == cx.c.tenant {
		cx.w.WriteHeader(204)
		return
	}
	if o = cx.load(kind, cx.p["id"]); o == nil || !cx.preconditions(o) {
		return
	}
	if pre != nil && !pre(o) {
		return
	}
	cx.f.tombstone(o, cx.origin)
	cx.w.WriteHeader(204)
}
