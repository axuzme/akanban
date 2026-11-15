package app

import (
	"context"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

const rowCols = `kind,id,workspace_id,board_id,parent_id,column_id,scope,rank,ck,origin,created_by,version,seq,created_at,updated_at,deleted_at,data`

// row é a linha genérica de resources (todos os recursos do modelo, exceto subscriptions).
type row struct {
	Kind, ID, WS, Board, Parent, Column, Scope, Rank, CK, Origin, CreatedBy string
	Version                                                                 int
	Seq                                                                     int64
	CreatedAt, UpdatedAt                                                    time.Time
	DeletedAt                                                               *time.Time
	Data                                                                    map[string]any
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,128}$`)

// str devolve "" para ponteiro nulo.
func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// nilIfEmpty converte "" em nil para colunas anuláveis.
func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// scanRow lê uma linha com as colunas de rowCols.
func scanRow(r pgx.Row) (*row, error) {
	var x row
	var board, parent, column, origin *string
	err := r.Scan(&x.Kind, &x.ID, &x.WS, &board, &parent, &column, &x.Scope, &x.Rank, &x.CK, &origin, &x.CreatedBy,
		&x.Version, &x.Seq, &x.CreatedAt, &x.UpdatedAt, &x.DeletedAt, &x.Data)
	if err != nil {
		return nil, err
	}
	x.Board, x.Parent, x.Column, x.Origin = str(board), str(parent), str(column), str(origin)
	x.CreatedAt, x.UpdatedAt = x.CreatedAt.UTC(), x.UpdatedAt.UTC()
	if x.DeletedAt != nil {
		t := x.DeletedAt.UTC()
		x.DeletedAt = &t
	}
	if x.Data == nil {
		x.Data = map[string]any{}
	}
	return &x, nil
}

// getRow busca um recurso por id no tenant (qualquer kind, inclusive tombstone); nil se não existir.
func getRow(ctx context.Context, db dbq, tenant, id string) (*row, error) {
	r, err := scanRow(db.QueryRow(ctx, `SELECT `+rowCols+` FROM resources WHERE tenant_id=$1 AND id=$2`, tenant, id))
	if isNoRows(err) {
		return nil, nil
	}
	return r, err
}

// canSee aplica o grant ao recurso (workspace: visibilidade; demais: board).
func (a *authCtx) canSee(r *row) bool {
	if r.Kind == "workspace" {
		return a.canWorkspace(r.WS)
	}
	return a.canBoard(r.Board)
}

// visible busca o recurso do tipo kind respeitando tenant e grants; tudo que falhar é 404.
// O quê: ponto único de autorização por objeto (anti-IDOR/BOLA). Onde: todos os handlers de {id}.
func (q *req) visible(db dbq, kind, id string, tomb bool) (*row, error) {
	if !idRe.MatchString(id) {
		return nil, errNotFound()
	}
	r, err := getRow(q.ctx, db, q.ac.Tenant, id)
	if err != nil {
		return nil, err
	}
	if r == nil || r.Kind != kind || (r.DeletedAt != nil && !tomb) || !q.ac.canSee(r) {
		return nil, errNotFound()
	}
	return r, nil
}

// copyRow faz cópia profunda rasa dos dados (para comparar antes/depois).
func (r *row) clone() *row {
	c := *r
	c.Data = make(map[string]any, len(r.Data))
	for k, v := range r.Data {
		c.Data[k] = v
	}
	return &c
}

// tsOut formata instantes em RFC 3339 UTC com sufixo Z.
func tsOut(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// tombstoneRepr é a representação mínima de um recurso excluído.
func tombstoneRepr(r *row) map[string]any {
	return map[string]any{"id": r.ID, "resource": r.Kind, "version": r.Version, "deleted_at": tsOut(*r.DeletedAt)}
}

// principalNames resolve display_name por id de principal (uma consulta por lote).
func principalNames(ctx context.Context, db dbq, tenant, ws string, ids []string) map[string]string {
	out := map[string]string{}
	if len(ids) == 0 {
		return out
	}
	rows, err := db.Query(ctx, `SELECT id, display_name FROM principals WHERE tenant_id=$1 AND workspace_id=$2 AND id = ANY($3)`, tenant, ws, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, n string
		if rows.Scan(&id, &n) == nil {
			out[id] = n
		}
	}
	return out
}

// reprMany devolve as representações de uma lista de linhas (resolvendo nomes em lote).
func reprMany(ctx context.Context, db dbq, tenant string, rs []*row) []any {
	byWS := map[string][]string{}
	for _, r := range rs {
		if r.DeletedAt != nil {
			continue
		}
		byWS[r.WS] = append(byWS[r.WS], principalIDs(r)...)
	}
	names := map[string]map[string]string{}
	for ws, ids := range byWS {
		names[ws] = principalNames(ctx, db, tenant, ws, ids)
	}
	revs := columnRevisions(ctx, db, tenant, rs)
	out := make([]any, 0, len(rs))
	for _, r := range rs {
		x := repr(r, names[r.WS])
		if v, ok := revs[r.ID]; ok && r.DeletedAt == nil {
			x["order_revision"] = v
		}
		out = append(out, x)
	}
	return out
}

// principalIDs lista os ids de principal citados por um recurso (assignees, autor).
func principalIDs(r *row) []string {
	var ids []string
	switch r.Kind {
	case "card":
		for _, a := range asList(r.Data["assignees"]) {
			if s, ok := a.(string); ok {
				ids = append(ids, s)
			}
		}
	case "comment":
		ids = append(ids, r.CreatedBy)
	}
	return ids
}

// asList converte any em []any (nil -> vazio).
func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// repr monta a representação JSON pública de um recurso (ou o tombstone mínimo).
// O quê: une colunas e data, aplica defaults e campos derivados. Onde: respostas, eventos, feed.
func repr(r *row, names map[string]string) map[string]any {
	if r.DeletedAt != nil {
		return tombstoneRepr(r)
	}
	out := map[string]any{"id": r.ID, "version": r.Version, "created_at": tsOut(r.CreatedAt),
		"updated_at": tsOut(r.UpdatedAt), "external_refs": []any{}, "extensions": map[string]any{}}
	for k, v := range r.Data {
		out[k] = v
	}
	reprKind(r, out, names)
	return out
}

// reprKind aplica os campos específicos de cada tipo de recurso.
func reprKind(r *row, out map[string]any, names map[string]string) {
	switch r.Kind {
	case "workspace":
	case "board":
		out["workspace_id"] = r.WS
		def(out, "archived", false)
		def(out, "columns_mutable", true)
	case "column":
		out["board_id"], out["rank"], out["implicit"] = r.Board, r.Rank, false
		def(out, "is_terminal", false)
		def(out, "role", nil)
	case "card":
		reprCard(r, out, names)
	case "checklist":
		out["card_id"], out["rank"] = r.Parent, r.Rank
		def(out, "title", "")
	case "checklist_item":
		out["checklist_id"], out["rank"] = r.Parent, r.Rank
		def(out, "done", false)
		def(out, "done_at", nil)
		def(out, "assignee", nil)
		def(out, "due_at", nil)
	case "label":
		out["board_id"] = r.Board
	case "custom_field":
		out["board_id"], out["rank"] = r.Board, r.Rank
	case "comment":
		a := map[string]any{"principal_id": r.CreatedBy}
		if n, ok := names[r.CreatedBy]; ok {
			a["display_name"] = n
		}
		out["card_id"], out["author"] = r.Parent, a
		def(out, "body_format", "markdown")
		def(out, "edited_at", nil)
	case "attachment":
		out["card_id"] = r.Parent
	case "dependency":
		out["card_id"] = r.Parent
		def(out, "type", "finish_to_start")
	}
}

// reprCard completa os campos do card (defaults, assignees expandidos, parent).
func reprCard(r *row, out map[string]any, names map[string]string) {
	out["board_id"], out["column_id"], out["rank"], out["created_by"] = r.Board, r.Column, r.Rank, r.CreatedBy
	out["parent_card_id"] = nilIfEmpty(r.Parent)
	def(out, "description", nil)
	def(out, "description_format", "markdown")
	def(out, "priority", "normal")
	def(out, "start_at", nil)
	def(out, "due_at", nil)
	def(out, "all_day", false)
	def(out, "completed_at", nil)
	def(out, "label_ids", []any{})
	def(out, "custom_fields", map[string]any{})
	as := []any{}
	for _, a := range asList(r.Data["assignees"]) {
		id, _ := a.(string)
		ref := map[string]any{"principal_id": id}
		if n, ok := names[id]; ok {
			ref["display_name"] = n
		}
		as = append(as, ref)
	}
	out["assignees"] = as
}

// def define out[k]=v quando ausente.
func def(out map[string]any, k string, v any) {
	if _, ok := out[k]; !ok {
		out[k] = v
	}
}
