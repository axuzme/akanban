package app

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"
)

// mut é uma transação de escrita. TODA escrita de recurso passa por aqui: serializa por workspace,
// atribui seq, grava a mudança e o outbox (deliveries) na MESMA transação.
type mut struct {
	q      *req
	tx     pgx.Tx
	now    time.Time
	ws     string
	subs   []subRow
	subsOK bool
	grant  map[string]*authCtx
	dirty  map[string]bool // colunas cuja pertença/ordem de cards mudou nesta transação (order_revision++)
	shift  map[string]bool // colunas em que o rank de irmãos mudou sem version++ (derived)
	moved  map[string]bool // colunas que ganharam/perderam cards por mudança de coluna (PATCH/move): reorder p/ origem e destino
	moveOp bool            // a operação é um POST .../move de card (habilita Akanban-Reordered-Columns)
}

// tx executa fn numa transação; com Idempotency-Key grava a resposta na mesma transação (atomicidade).
// O quê: begin/commit + idempotência + gancho de crash de teste. Onde: todo handler que escreve.
func (q *req) tx(fn func(m *mut) (*resp, error)) (*resp, error) {
	db := q.s.Pool()
	if db == nil {
		return nil, errUnavailable("Serviço indisponível.")
	}
	tx, err := db.Begin(q.ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	m := &mut{q: q, tx: tx, now: nowUS(), grant: map[string]*authCtx{}, dirty: map[string]bool{}, shift: map[string]bool{}, moved: map[string]bool{}}
	res, err := fn(m)
	if err != nil {
		return nil, err
	}
	if err := m.settle(res); err != nil {
		return nil, err
	}
	res.raw = marshalJSON(res.Body)
	if res.Body == nil {
		res.raw = nil
	}
	if q.idem != nil {
		if err := q.s.idemComplete(q, tx, res); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(q.ctx); err != nil {
		return nil, err
	}
	if q.s.hookAfter != nil {
		q.s.hookAfter(q)
	}
	return res, nil
}

// lockWS serializa escritores do workspace (SELECT FOR UPDATE da linha de seq) — evita deadlocks e
// garante seq em ordem de commit. Workspace inexistente -> 404.
func (m *mut) lockWS(ws string) error {
	m.ws = ws
	var last int64
	err := m.tx.QueryRow(m.q.ctx, `SELECT last FROM workspace_seq WHERE tenant_id=$1 AND workspace_id=$2 FOR UPDATE`,
		m.q.ac.Tenant, ws).Scan(&last)
	if isNoRows(err) {
		return errNotFound()
	}
	return err
}

// nextSeq incrementa e devolve o seq do workspace (linha já travada por lockWS).
func (m *mut) nextSeq() (int64, error) {
	var n int64
	err := m.tx.QueryRow(m.q.ctx, `UPDATE workspace_seq SET last=last+1 WHERE tenant_id=$1 AND workspace_id=$2 RETURNING last`,
		m.q.ac.Tenant, m.ws).Scan(&n)
	return n, err
}

// reload relê uma linha dentro da transação (estado após lockWS).
func (m *mut) reload(r *row) (*row, error) {
	n, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, r.ID)
	if err != nil {
		return nil, err
	}
	if n == nil || n.DeletedAt != nil && r.DeletedAt == nil {
		return nil, errNotFound()
	}
	return n, nil
}

const insertSQL = `INSERT INTO resources (tenant_id,kind,id,workspace_id,board_id,parent_id,column_id,scope,rank,ck,origin,created_by,version,seq,created_at,updated_at,deleted_at,data)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`

// insert cria o recurso (versão 1), sincroniza external_refs e emite <kind>.created.
func (m *mut) insert(r *row) error {
	if r.ID == "" {
		r.ID = newID()
	}
	r.WS, r.Version = m.ws, 1
	if r.Kind == "board" {
		r.Board = r.ID
	}
	r.CreatedAt, r.UpdatedAt, r.CK, r.Origin = m.now, m.now, ckOf(m.now), m.q.origin
	if r.CreatedBy == "" {
		r.CreatedBy = m.q.ac.Principal
	}
	seq, err := m.nextSeq()
	if err != nil {
		return err
	}
	r.Seq = seq
	if _, err := m.tx.Exec(m.q.ctx, insertSQL, m.q.ac.Tenant, r.Kind, r.ID, r.WS, nilIfEmpty(r.Board), nilIfEmpty(r.Parent),
		nilIfEmpty(r.Column), r.Scope, r.Rank, r.CK, nilIfEmpty(r.Origin), r.CreatedBy, r.Version, r.Seq, r.CreatedAt,
		r.UpdatedAt, nil, r.Data); err != nil {
		return err
	}
	if err := m.syncRefs(r); err != nil {
		return err
	}
	if r.Kind == "board" {
		if _, err := m.tx.Exec(m.q.ctx, `INSERT INTO client_grants (client_id, tenant_id, board_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`,
			m.q.ac.ClientID, m.q.ac.Tenant, r.ID); err != nil {
			return err
		}
	}
	if r.Kind == "workspace" {
		return nil
	}
	if r.Kind == "card" {
		m.touch(r.Column)
	}
	return m.emit(r, "created", nil, nil, 0)
}

const updateSQL = `UPDATE resources SET board_id=$3,parent_id=$4,column_id=$5,scope=$6,rank=$7,origin=$8,version=$9,seq=$10,updated_at=$11,deleted_at=$12,data=$13
WHERE tenant_id=$1 AND id=$2`

// update persiste nu (cópia modificada de old), faz version++ e emite updated|moved.
// O quê: única via de mudança de recurso vivo. Onde: PATCH, move, cascatas, rebalanceamento.
func (m *mut) update(old, nu *row, changed []string, verb string) error {
	nu.Version, nu.UpdatedAt, nu.Origin = old.Version+1, m.now, m.q.origin
	seq, err := m.nextSeq()
	if err != nil {
		return err
	}
	nu.Seq = seq
	if _, err := m.tx.Exec(m.q.ctx, updateSQL, m.q.ac.Tenant, nu.ID, nilIfEmpty(nu.Board), nilIfEmpty(nu.Parent),
		nilIfEmpty(nu.Column), nu.Scope, nu.Rank, nilIfEmpty(nu.Origin), nu.Version, nu.Seq, nu.UpdatedAt, nil, nu.Data); err != nil {
		return err
	}
	if !reflect.DeepEqual(old.Data["external_refs"], nu.Data["external_refs"]) {
		if err := m.syncRefs(nu); err != nil {
			return err
		}
	}
	if nu.Kind == "card" {
		if old.Column != nu.Column {
			m.touch(old.Column)
			m.touch(nu.Column)
			m.moved[old.Column], m.moved[nu.Column] = true, true
		} else if old.Rank != nu.Rank {
			m.touch(nu.Column)
		}
	}
	extra := map[string]any{}
	if verb == "moved" {
		extra["from_column_id"], extra["to_column_id"] = old.Column, nu.Column
	}
	return m.emit(nu, verb, changed, extra, old.Version)
}

// tombstone exclui logicamente: esvazia o conteúdo (privacidade), version++, emite deleted.
func (m *mut) tombstone(r *row) error {
	old := r.Version
	r.Version, r.UpdatedAt, r.Origin = old+1, m.now, m.q.origin
	dt := m.now
	r.DeletedAt, r.Data, r.Rank = &dt, map[string]any{}, ""
	seq, err := m.nextSeq()
	if err != nil {
		return err
	}
	r.Seq = seq
	if _, err := m.tx.Exec(m.q.ctx, updateSQL, m.q.ac.Tenant, r.ID, nilIfEmpty(r.Board), nilIfEmpty(r.Parent),
		nilIfEmpty(r.Column), r.Scope, r.Rank, nilIfEmpty(r.Origin), r.Version, r.Seq, r.UpdatedAt, r.DeletedAt, r.Data); err != nil {
		return err
	}
	if r.Kind == "card" {
		m.touch(r.Column)
	}
	return m.emit(r, "deleted", nil, nil, old)
}

// syncRefs reescreve as linhas de unicidade de external_refs do recurso (índice único = atômico).
func (m *mut) syncRefs(r *row) error {
	if _, err := m.tx.Exec(m.q.ctx, `DELETE FROM ext_refs WHERE tenant_id=$1 AND resource_id=$2`, m.q.ac.Tenant, r.ID); err != nil {
		return err
	}
	for _, e := range asList(r.Data["external_refs"]) {
		ref, _ := e.(map[string]any)
		sys, _ := ref["system"].(string)
		id, _ := ref["id"].(string)
		if _, err := m.tx.Exec(m.q.ctx, `INSERT INTO ext_refs (tenant_id,workspace_id,kind,system,ref_id,resource_id) VALUES ($1,$2,$3,$4,$5,$6)`,
			m.q.ac.Tenant, r.WS, r.Kind, sys, id, r.ID); err != nil {
			return err
		}
	}
	return nil
}

// emit gera o CloudEvent do recurso e o enfileira (outbox) para cada subscription elegível.
// O quê: persiste o evento na mesma transação da mudança. Onde: insert/update/tombstone.
func (m *mut) emit(r *row, verb string, changed []string, extra map[string]any, prior int) error {
	subs, err := m.loadSubs()
	if err != nil || len(subs) == 0 {
		return err
	}
	typ := "akanban.v1." + r.Kind + "." + verb
	data := map[string]any{"resource": r.Kind, "id": r.ID, "version": r.Version, "prior_version": nil,
		"changed_fields": []string{}, "board_id": nilIfEmpty(r.Board), "snapshot": nil}
	if prior > 0 {
		data["prior_version"] = prior
	}
	if changed != nil {
		data["changed_fields"] = changed
	}
	if verb != "deleted" {
		data["snapshot"] = reprMany(m.q.ctx, m.tx, m.q.ac.Tenant, []*row{r})[0]
	}
	for k, v := range extra {
		data[k] = v
	}
	return m.fanout(m.envelope(r, typ, r.Seq, data), typ, r)
}

// envelope monta o CloudEvent (structured mode) de um recurso: id novo, akanbanseq e akanbanorigin.
// O quê: envelope único dos eventos. Onde: emit (created/updated/moved/deleted) e emitReorder.
func (m *mut) envelope(r *row, typ string, seq int64, data map[string]any) map[string]any {
	ev := map[string]any{"specversion": "1.0", "id": newID(), "source": m.q.s.cfg.BaseURL + "/akanban/v1/workspaces/" + r.WS,
		"type": typ, "time": tsOut(m.now), "subject": r.ID, "datacontenttype": "application/json",
		"akanbanworkspace": r.WS, "akanbanseq": seq, "data": data}
	if m.q.origin != "" {
		ev["akanbanorigin"] = m.q.origin
	}
	return ev
}

// fanout insere uma delivery pendente por subscription cujo filtro e grant aceitam o evento.
func (m *mut) fanout(ev map[string]any, typ string, r *row) error {
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	for _, sb := range m.subs {
		if !sb.wants(typ, r.Board) {
			continue
		}
		ok, err := m.clientSees(sb.ClientID, r)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := m.enqueue(sb.ID, ev["id"].(string), typ, r.Board, body); err != nil {
			return err
		}
	}
	return nil
}

// enqueue grava uma delivery 'pending' devida agora (outbox durável).
func (m *mut) enqueue(subID, eventID, typ, board string, body []byte) error {
	_, err := m.tx.Exec(m.q.ctx, `INSERT INTO deliveries (tenant_id,id,subscription_id,event_id,event_type,board_id,payload,state,attempt,next_attempt_at,created_at,ck)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'pending',0,$8,$8,$9)`,
		m.q.ac.Tenant, newID(), subID, eventID, typ, nilIfEmpty(board), body, m.now, ckOf(m.now))
	return err
}

// clientSees informa se o cliente dono da subscription tem grant ao recurso agora.
func (m *mut) clientSees(client string, r *row) (bool, error) {
	ac := m.grant[client]
	if ac == nil {
		ac = &authCtx{ClientID: client, Tenant: m.q.ac.Tenant, Boards: map[string]bool{}, Workspaces: map[string]bool{}}
		if err := loadGrants(m.q.ctx, m.tx, ac); err != nil {
			return false, err
		}
		m.grant[client] = ac
	}
	return ac.canSee(r), nil
}
