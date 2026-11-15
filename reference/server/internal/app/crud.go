package app

import (
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// etag formata o ETag forte de uma versão.
func etag(v int) string { return `"` + strconv.Itoa(v) + `"` }

// entityResp monta a resposta 200/201 de um recurso com ETag (e Location na criação).
func entityResp(status int, body map[string]any, version int, loc string) *resp {
	h := map[string]string{"ETag": etag(version)}
	if loc != "" {
		h["Location"] = loc
	}
	return &resp{Status: status, Body: body, Header: h}
}

// repr1 devolve a representação de uma única linha (nomes resolvidos).
func (q *req) repr1(db dbq, r *row) map[string]any {
	return reprMany(q.ctx, db, q.ac.Tenant, []*row{r})[0].(map[string]any)
}

// ifMatch confere o If-Match contra a linha atual: ausente -> 428; divergente -> 412 com `current`.
func (q *req) ifMatch(db dbq, cur *row, required bool) error {
	h := strings.TrimSpace(q.r.Header.Get("If-Match"))
	if h == "" {
		if required {
			return newErr(428, "precondition-required", "If-Match é obrigatório.")
		}
		return nil
	}
	if h == "*" || h == etag(cur.Version) {
		return nil
	}
	e := newErr(412, "version-conflict", "If-Match não corresponde à versão atual.")
	e.Headers = map[string]string{"ETag": etag(cur.Version)}
	e.Extra = map[string]any{"current": q.repr1(db, cur)}
	return e
}

// assertWritable recusa escrita em board arquivado (409 conflict board-archived) ou inexistente.
func (m *mut) assertWritable(boardID string) error {
	b, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, boardID)
	if err != nil {
		return err
	}
	if b == nil || b.DeletedAt != nil || b.Kind != "board" {
		return errNotFound()
	}
	if a, _ := b.Data["archived"].(bool); a {
		return newErr(409, "conflict", "board-archived: o board está arquivado.")
	}
	return nil
}

// hGet devolve o handler GET de um recurso por id (ETag, 304, 404 anti-vazamento).
func (s *Server) hGet(kind string) handler {
	return func(q *req) (*resp, error) {
		r, err := q.visible(s.Pool(), kind, q.params["id"], false)
		if err != nil {
			return nil, err
		}
		// coluna: order_revision muda sem version++, então um 304 por ETag esconderia a revisão nova (spec/04 §4.13)
		if inm := q.r.Header.Get("If-None-Match"); inm == etag(r.Version) && kind != "column" {
			return &resp{Status: http.StatusNotModified, Header: map[string]string{"ETag": etag(r.Version)}}, nil
		}
		return entityResp(200, q.repr1(s.Pool(), r), r.Version, ""), nil
	}
}

// hDelete devolve o handler DELETE: tombstone idempotente, If-Match, cascata e 204.
// O quê: exclusão lógica com esvaziamento de conteúdo. Onde: DELETE /<recurso>/{id}.
func (s *Server) hDelete(kind string, del func(m *mut, r *row) error) handler {
	return func(q *req) (*resp, error) {
		r, err := q.visible(s.Pool(), kind, q.params["id"], true)
		if err != nil {
			return nil, err
		}
		if r.DeletedAt != nil {
			return &resp{Status: http.StatusNoContent}, nil
		}
		if err := q.ifMatch(s.Pool(), r, true); err != nil {
			return nil, err
		}
		return q.tx(func(m *mut) (*resp, error) {
			if err := m.lockWS(r.WS); err != nil {
				return nil, err
			}
			cur, err := getRow(q.ctx, m.tx, q.ac.Tenant, r.ID)
			if err != nil || cur == nil {
				return nil, errNotFound()
			}
			if cur.DeletedAt != nil {
				return &resp{Status: http.StatusNoContent}, nil
			}
			if err := q.ifMatch(m.tx, cur, true); err != nil {
				return nil, err
			}
			if kind != "board" {
				if err := m.assertWritable(cur.Board); err != nil {
					return nil, err
				}
			}
			if err := del(m, cur); err != nil {
				return nil, err
			}
			return &resp{Status: http.StatusNoContent}, nil
		})
	}
}

// delSimple exclui só o recurso (sem filhos).
func delSimple(m *mut, r *row) error { return m.tombstone(r) }

// patchSpec descreve o PATCH de um recurso: schema + gancho de regras específicas.
type patchSpec struct {
	kind   string
	schema schemaT
	prep   func(m *mut, old, nu *row, in map[string]any) (extra []string, verb string, err error)
}

// hPatch devolve o handler PATCH (JSON Merge Patch): If-Match, validação total, no-op sem version++.
// O quê: fluxo único de atualização. Onde: PATCH de todos os recursos.
func (s *Server) hPatch(ps patchSpec) handler {
	return func(q *req) (*resp, error) {
		r, err := q.visible(s.Pool(), ps.kind, q.params["id"], false)
		if err != nil {
			return nil, err
		}
		if err := q.ifMatch(s.Pool(), r, true); err != nil {
			return nil, err
		}
		body, err := q.parseBody()
		if err != nil {
			return nil, err
		}
		in, errs := validate(ps.schema, body, false)
		if len(errs) > 0 {
			return nil, errValidation(errs...)
		}
		return q.tx(func(m *mut) (*resp, error) { return q.patchTx(m, ps, r, in) })
	}
}

// patchTx aplica o patch dentro da transação (relê a linha após travar o workspace).
func (q *req) patchTx(m *mut, ps patchSpec, r *row, in map[string]any) (*resp, error) {
	if err := m.lockWS(r.WS); err != nil {
		return nil, err
	}
	old, err := m.reload(r)
	if err != nil || old.DeletedAt != nil {
		return nil, errNotFound()
	}
	if err := q.ifMatch(m.tx, old, true); err != nil {
		return nil, err
	}
	if ps.kind != "board" || !onlyArchive(in) {
		if err := m.assertWritable(old.Board); err != nil {
			return nil, err
		}
	}
	nu := old.clone()
	var extra []string
	verb := "updated"
	if ps.prep != nil {
		if extra, verb, err = ps.prep(m, old, nu, in); err != nil {
			return nil, err
		}
	}
	applyPlain(nu, in)
	changed := mergeChanged(diffData(old.Data, nu.Data), extra)
	if len(changed) == 0 && old.Rank == nu.Rank && old.Column == nu.Column && old.Parent == nu.Parent {
		return entityResp(200, q.repr1(m.tx, old), old.Version, ""), nil
	}
	if err := m.update(old, nu, changed, verb); err != nil {
		return nil, err
	}
	return entityResp(200, q.repr1(m.tx, nu), nu.Version, ""), nil
}

// onlyArchive informa se o patch de board só mexe em `archived` (permite desarquivar).
func onlyArchive(in map[string]any) bool {
	_, ok := in["archived"]
	return ok && len(in) == 1
}

// applyPlain aplica ao row os campos restantes do patch (nil limpa; extensions mescla por chave).
func applyPlain(nu *row, in map[string]any) {
	for k, v := range in {
		switch {
		case k == "extensions":
			nu.Data[k] = mergeKeys(nu.Data[k], toMap(v))
		case v == nil:
			delete(nu.Data, k)
		default:
			nu.Data[k] = v
		}
	}
}

// toMap converte any em map (nil -> vazio).
func toMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

// diffData lista (ordenado) os campos de data que mudaram entre a e b.
func diffData(a, b map[string]any) []string {
	seen := map[string]bool{}
	var out []string
	for k, v := range a {
		seen[k] = true
		if nv, ok := b[k]; !ok || !reflect.DeepEqual(v, nv) {
			out = append(out, k)
		}
	}
	for k := range b {
		if !seen[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// mergeChanged une listas de campos sem repetição, ordenada.
func mergeChanged(a, b []string) []string {
	set := map[string]bool{}
	for _, x := range append(append([]string{}, a...), b...) {
		set[x] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// createSpec descreve o POST de criação: tipo do pai, schema e construtor da linha.
type createSpec struct {
	kind, parentKind, loc string
	schema                schemaT
	build                 func(m *mut, parent *row, in map[string]any) (*row, error)
}

// hCreate devolve o handler POST de criação: pai visível, validação total, 201 + Location + ETag.
func (s *Server) hCreate(cs createSpec) handler {
	return func(q *req) (*resp, error) {
		parent, err := q.visible(s.Pool(), cs.parentKind, q.params["id"], false)
		if err != nil {
			return nil, err
		}
		body, err := q.parseBody()
		if err != nil {
			return nil, err
		}
		in, errs := validate(cs.schema, body, true)
		if len(errs) > 0 {
			return nil, errValidation(errs...)
		}
		return q.tx(func(m *mut) (*resp, error) {
			if err := m.lockWS(parent.WS); err != nil {
				return nil, err
			}
			p, err := m.reload(parent)
			if err != nil || p.DeletedAt != nil {
				return nil, errNotFound()
			}
			if p.Kind != "workspace" {
				if err := m.assertWritable(boardOf(p)); err != nil {
					return nil, err
				}
			}
			r, err := cs.build(m, p, in)
			if err != nil {
				return nil, err
			}
			if err := m.insert(r); err != nil {
				return nil, err
			}
			if err := m.maybeRebalance(r); err != nil {
				return nil, err
			}
			if r, err = m.reload(r); err != nil {
				return nil, err
			}
			return entityResp(201, q.repr1(m.tx, r), r.Version, "/akanban/v1/"+cs.loc+"/"+r.ID), nil
		})
	}
}

// boardOf devolve o id do board que governa o recurso (o próprio id para boards).
func boardOf(r *row) string {
	if r.Kind == "board" {
		return r.ID
	}
	return r.Board
}

// dataOf copia os campos limpos para Data, ignorando consumidos e nulos, com defaults de refs/ext.
func dataOf(in map[string]any, consumed ...string) map[string]any {
	d := map[string]any{"external_refs": []any{}, "extensions": map[string]any{}}
	skip := map[string]bool{}
	for _, c := range consumed {
		skip[c] = true
	}
	for k, v := range in {
		if skip[k] || v == nil {
			continue
		}
		d[k] = v
	}
	return d
}

// vErr cria um 422 de um único campo.
func vErr(ptr, detail string) error { return errValidation(fieldErr{ptr, detail}) }
