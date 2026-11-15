package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5"
)

const idemRetentionHours = 24
const idemStaleSeconds = 60

// idemCtx liga a requisição a uma chave de idempotência reservada.
type idemCtx struct{ key, fp string }

// idemFingerprint é o hash de método+path+query+corpo JSON canonicalizado (§5.7.1.5).
func idemFingerprint(q *req) string {
	var canon any
	b := q.body
	if json.Unmarshal(q.body, &canon) == nil {
		if cb, err := json.Marshal(canon); err == nil {
			b = cb
		}
	}
	h := sha256.New()
	h.Write([]byte(q.r.Method + "\n" + q.r.URL.Path + "\n" + q.r.URL.RawQuery + "\n"))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// validKey confere 1..255 ASCII imprimível.
func validKey(k string) bool {
	if k == "" || len(k) > 255 {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < 0x20 || k[i] > 0x7e {
			return false
		}
	}
	return true
}

// idemBegin reserva a chave (escopo client,tenant,método,path). Devolve done=true se respondeu com replay.
// O quê: máquina de estados §5.7.2 — nova / replay / reuse (422) / em voo (409). Onde: run() em POSTs.
func (s *Server) idemBegin(q *req) (bool, *apiErr) {
	key := q.r.Header.Get("Idempotency-Key")
	if key == "" {
		return false, nil
	}
	if !validKey(key) {
		return false, errBadRequest("Idempotency-Key deve ter 1..255 caracteres ASCII imprimíveis.", "Idempotency-Key")
	}
	fp := idemFingerprint(q)
	for tries := 0; tries < 3; tries++ {
		tag, err := s.Pool().Exec(q.ctx, `INSERT INTO idempotency (tenant_id,client_id,method,path,key,fingerprint,state)
			VALUES ($1,$2,$3,$4,$5,$6,'in_flight') ON CONFLICT DO NOTHING`,
			q.ac.Tenant, q.ac.ClientID, q.r.Method, q.r.URL.Path, key, fp)
		if err != nil {
			return false, s.mapErr(q, err)
		}
		if tag.RowsAffected() == 1 {
			q.idem = &idemCtx{key: key, fp: fp}
			return false, nil
		}
		done, retry, e := s.idemExisting(q, key, fp)
		if e != nil || done {
			return done, e
		}
		if !retry {
			break
		}
	}
	return false, newErr(409, "idempotency-in-progress", "Operação com esta chave está em andamento.")
}

// idemExisting trata uma chave já presente: replay, reuse, em voo (ou reclama reserva velha/expirada).
func (s *Server) idemExisting(q *req, key, fp string) (done, retry bool, e *apiErr) {
	var state, ofp string
	var status *int
	var hdr []byte
	var body []byte
	var age float64
	err := s.Pool().QueryRow(q.ctx, `SELECT state, fingerprint, status, headers, body, extract(epoch FROM now()-created_at)
		FROM idempotency WHERE tenant_id=$1 AND client_id=$2 AND method=$3 AND path=$4 AND key=$5`,
		q.ac.Tenant, q.ac.ClientID, q.r.Method, q.r.URL.Path, key).Scan(&state, &ofp, &status, &hdr, &body, &age)
	if isNoRows(err) {
		return false, true, nil
	}
	if err != nil {
		return false, false, s.mapErr(q, err)
	}
	if age > idemRetentionHours*3600 || (state == "in_flight" && age > idemStaleSeconds) {
		_, derr := s.Pool().Exec(q.ctx, `DELETE FROM idempotency WHERE tenant_id=$1 AND client_id=$2 AND method=$3 AND path=$4 AND key=$5 AND state=$6`,
			q.ac.Tenant, q.ac.ClientID, q.r.Method, q.r.URL.Path, key, state)
		return false, true, s.mapOpt(q, derr)
	}
	if ofp != fp {
		return false, false, newErr(422, "idempotency-key-reuse", "Idempotency-Key reutilizada com corpo diferente.")
	}
	if state == "in_flight" {
		e := newErr(409, "idempotency-in-progress", "Operação com esta chave está em andamento.")
		e.Headers = map[string]string{"Retry-After": "1"}
		return false, false, e
	}
	s.replay(q, *status, hdr, body)
	return true, false, nil
}

// mapOpt converte err (possivelmente nil) em *apiErr.
func (s *Server) mapOpt(q *req, err error) *apiErr {
	if err == nil {
		return nil
	}
	return s.mapErr(q, err)
}

// replay reescreve a resposta original (status, Location/ETag, corpo) com Idempotent-Replayed.
func (s *Server) replay(q *req, status int, hdr, body []byte) {
	var h map[string]string
	_ = json.Unmarshal(hdr, &h)
	for k, v := range h {
		q.w.Header().Set(k, v)
	}
	q.w.Header().Set("Idempotent-Replayed", "true")
	if len(body) > 0 {
		q.w.Header().Set("Content-Type", "application/json")
	}
	q.w.WriteHeader(status)
	_, _ = q.w.Write(body)
}

// idemComplete grava a resposta na MESMA transação do efeito (atomicidade §5.7.3.1).
func (s *Server) idemComplete(q *req, tx pgx.Tx, res *resp) error {
	h := map[string]string{}
	for _, k := range []string{"Location", "ETag", "Akanban-Reordered-Columns"} {
		if v, ok := res.Header[k]; ok {
			h[k] = v
		}
	}
	hb, _ := json.Marshal(h)
	_, err := tx.Exec(q.ctx, `UPDATE idempotency SET state='done', status=$6, headers=$7, body=$8
		WHERE tenant_id=$1 AND client_id=$2 AND method=$3 AND path=$4 AND key=$5`,
		q.ac.Tenant, q.ac.ClientID, q.r.Method, q.r.URL.Path, q.idem.key, res.Status, hb, res.raw)
	return err
}

// idemRelease libera a reserva quando a operação falhou (erro antes do efeito).
func (s *Server) idemRelease(q *req) {
	if q.idem == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5e9)
	defer cancel()
	_, _ = s.Pool().Exec(ctx, `DELETE FROM idempotency WHERE tenant_id=$1 AND client_id=$2 AND method=$3 AND path=$4 AND key=$5 AND state='in_flight'`,
		q.ac.Tenant, q.ac.ClientID, q.r.Method, q.r.URL.Path, q.idem.key)
}

var _ = http.StatusOK
