package app

import (
	"bytes"
	"context"
	"errors"
	"math/rand"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/sig"
)

// delivery é um item da outbox reivindicado pelo worker.
type delivery struct {
	ID, Tenant, SubID, EventID, Type, Board string
	Payload                                 []byte
	Attempt                                 int
	Created                                 time.Time
}

var backoff = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, time.Hour, 6 * time.Hour}

const (
	maxAttempts  = 12
	maxAge       = 24 * time.Hour
	breakerLimit = 20
	leaseSeconds = 60
)

// nextDelay devolve a espera após a tentativa `attempt` (1-based) com jitter de ±20% e escala de teste.
func (s *Server) nextDelay(attempt int) time.Duration {
	i := attempt - 1
	if i >= len(backoff) {
		i = len(backoff) - 1
	}
	d := float64(backoff[i]) * s.cfg.BackoffScale * (0.8 + 0.4*rand.Float64())
	return time.Duration(d)
}

const claimSQL = `WITH due AS (
 SELECT d.tenant_id, d.id FROM deliveries d JOIN webhook_subscriptions w ON w.tenant_id=d.tenant_id AND w.id=d.subscription_id
 WHERE d.state IN ('pending','retrying') AND d.next_attempt_at <= now()
   AND (w.state='active' OR (w.state='paused' AND d.event_type='akanban.v1.webhook.ping'))
 ORDER BY d.next_attempt_at LIMIT $1 FOR UPDATE OF d SKIP LOCKED)
UPDATE deliveries d SET next_attempt_at = now() + make_interval(secs => $2)
FROM due WHERE d.tenant_id=due.tenant_id AND d.id=due.id
RETURNING d.tenant_id,d.id,d.subscription_id,d.event_id,d.event_type,COALESCE(d.board_id,''),d.payload,d.attempt,d.created_at`

// claimDue reivindica até n entregas devidas com lease (SKIP LOCKED): um crash devolve o item após o lease.
func (s *Server) claimDue(ctx context.Context, n int) ([]*delivery, error) {
	db := s.Pool()
	if db == nil {
		return nil, nil
	}
	rows, err := db.Query(ctx, claimSQL, n, float64(leaseSeconds))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*delivery
	for rows.Next() {
		var d delivery
		if err := rows.Scan(&d.Tenant, &d.ID, &d.SubID, &d.EventID, &d.Type, &d.Board, &d.Payload, &d.Attempt, &d.Created); err != nil {
			return nil, err
		}
		out = append(out, &d)
	}
	return out, rows.Err()
}

// RunWorker é o laço do worker de webhook; encerra quando ctx é cancelado (após drenar o em voo).
// O quê: claim -> envio paralelo -> resultado. Onde: goroutine iniciada no boot e nos testes.
func (s *Server) RunWorker(ctx context.Context) {
	for ctx.Err() == nil {
		batch, err := s.claimDue(ctx, 16)
		if err != nil && ctx.Err() == nil {
			s.log.Warn("worker: claim falhou", "err", err.Error())
		}
		var wg sync.WaitGroup
		for _, d := range batch {
			wg.Add(1)
			go func(d *delivery) {
				defer wg.Done()
				s.deliver(context.WithoutCancel(ctx), d)
			}(d)
		}
		wg.Wait()
		if len(batch) == 0 || err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(s.cfg.WorkerPoll):
			}
		}
	}
}

// outcome é o resultado de uma tentativa de envio.
type outcome struct {
	ok         bool
	status     int
	errKind    string
	retryAfter time.Duration
	gone       bool
}

// deliver executa uma tentativa: assina, envia, e persiste o resultado (retry/DLQ/breaker).
func (s *Server) deliver(ctx context.Context, d *delivery) {
	sub, secrets, err := s.loadSubSecrets(ctx, d)
	if err != nil {
		s.log.Warn("worker: subscription indisponível", "delivery", d.ID, "err", err.Error())
		return
	}
	if sub == nil {
		return
	}
	attempt := d.Attempt + 1
	oc := outcome{errKind: "blocked_target"}
	if s.stillAllowed(ctx, d, sub) {
		oc = s.send(ctx, sub.URL, d, attempt, secrets)
	}
	s.finish(ctx, d, sub, attempt, oc)
}

// loadSubSecrets carrega a subscription e decifra os segredos ativos (corrente + anterior em graça).
func (s *Server) loadSubSecrets(ctx context.Context, d *delivery) (*subFull, [][]byte, error) {
	var prev []byte
	var until *time.Time
	x, err := scanSub(s.Pool().QueryRow(ctx, `SELECT `+subCols+` FROM webhook_subscriptions WHERE tenant_id=$1 AND id=$2`, d.Tenant, d.SubID))
	if isNoRows(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if err := s.Pool().QueryRow(ctx, `SELECT secret_previous, previous_until FROM webhook_subscriptions WHERE tenant_id=$1 AND id=$2`, d.Tenant, d.SubID).Scan(&prev, &until); err != nil {
		return nil, nil, err
	}
	cur, err := s.secrets.open(x.secret)
	if err != nil {
		return nil, nil, err
	}
	secrets := [][]byte{cur}
	if prev != nil && until != nil && until.After(time.Now()) {
		if p, err := s.secrets.open(prev); err == nil {
			secrets = append(secrets, p)
		}
	}
	return x, secrets, nil
}

// stillAllowed revalida o grant do cliente ao board do evento no momento da entrega (§6.5.3).
func (s *Server) stillAllowed(ctx context.Context, d *delivery, sub *subFull) bool {
	if d.Board == "" || d.Type == "akanban.v1.webhook.ping" {
		return true
	}
	ac := &authCtx{ClientID: sub.ClientID, Tenant: d.Tenant, Boards: map[string]bool{}, Workspaces: map[string]bool{}}
	if err := loadGrants(ctx, s.Pool(), ac); err != nil {
		return true
	}
	return ac.canBoard(d.Board)
}

// send faz o POST assinado (sem seguir redirects, timeout 10s, destino fixado ao IP validado).
func (s *Server) send(ctx context.Context, target string, d *delivery, attempt int, secrets [][]byte) outcome {
	if err := s.checkTarget(ctx, target); err != nil {
		return outcome{errKind: "blocked_target"}
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rq, err := http.NewRequestWithContext(cctx, http.MethodPost, target, bytes.NewReader(d.Payload))
	if err != nil {
		return outcome{errKind: "blocked_target"}
	}
	t := time.Now().Unix()
	rq.Header.Set("Content-Type", "application/cloudevents+json; charset=utf-8")
	rq.Header.Set("Akanban-Signature", sig.Header(secrets, t, d.Payload))
	rq.Header.Set("Akanban-Delivery-Id", newID())
	rq.Header.Set("Akanban-Event-Id", d.EventID)
	rq.Header.Set("Akanban-Attempt", strconv.Itoa(attempt))
	rq.Header.Set("User-Agent", "akanban-webhook/1")
	cl := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: s.dialPinned, DisableKeepAlives: true}}
	res, err := cl.Do(rq)
	if err != nil {
		return outcome{errKind: classify(err)}
	}
	defer res.Body.Close()
	oc := outcome{status: res.StatusCode}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		oc.ok = true
	case res.StatusCode == 410:
		oc.gone, oc.errKind = true, "http_4xx"
	case res.StatusCode >= 500:
		oc.errKind = "http_5xx"
	default:
		oc.errKind = "http_4xx"
	}
	if ra, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && ra > 0 && (res.StatusCode == 429 || res.StatusCode == 503) {
		oc.retryAfter = min(time.Duration(ra)*time.Second, 6*time.Hour)
	}
	return oc
}

// classify mapeia erro de transporte para a enumeração curta de last_error.
func classify(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, errBlocked) || strings.Contains(err.Error(), "blocked_target"):
		return "blocked_target"
	case errors.As(err, &ne) && ne.Timeout(), errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case strings.Contains(err.Error(), "tls") || strings.Contains(err.Error(), "x509"):
		return "tls"
	case strings.Contains(err.Error(), "no such host") || strings.Contains(err.Error(), "lookup"):
		return "dns"
	}
	return "timeout"
}

// finish persiste o resultado: delivered / retrying (backoff+jitter) / dead (DLQ) e o circuit breaker.
func (s *Server) finish(ctx context.Context, d *delivery, sub *subFull, attempt int, oc outcome) {
	state, next := "delivered", (*time.Time)(nil)
	now := time.Now()
	var delivered *time.Time
	var lerr any
	if oc.ok {
		delivered = &now
	} else {
		lerr = oc.errKind
		state = "retrying"
		if attempt >= maxAttempts || now.Sub(d.Created) > maxAge || oc.gone || oc.errKind == "blocked_target" && attempt >= 3 {
			state = "dead"
		} else {
			w := max(s.nextDelay(attempt), oc.retryAfter)
			t := now.Add(w)
			next = &t
		}
	}
	var status any
	if oc.status != 0 {
		status = oc.status
	}
	tx, err := s.Pool().Begin(ctx)
	if err != nil {
		s.log.Warn("worker: begin", "err", err.Error())
		return
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET attempt=$3,state=$4,last_status=$5,last_error=$6,next_attempt_at=$7,delivered_at=$8 WHERE tenant_id=$1 AND id=$2`,
		d.Tenant, d.ID, attempt, state, status, lerr, next, delivered); err != nil {
		s.log.Warn("worker: update", "err", err.Error())
		return
	}
	if err := s.breaker(ctx, tx, d, sub, oc); err != nil {
		s.log.Warn("worker: breaker", "err", err.Error())
		return
	}
	if err := tx.Commit(ctx); err != nil {
		s.log.Warn("worker: commit", "err", err.Error())
	}
}

// breaker atualiza falhas consecutivas: sucesso zera (e reativa paused por ping); 20 falhas pausam;
// 410 desativa. O alerta sai em log com trace_id (spec/06 §6.7.4).
func (s *Server) breaker(ctx context.Context, tx dbq, d *delivery, sub *subFull, oc outcome) error {
	switch {
	case oc.ok:
		_, err := tx.Exec(ctx, `UPDATE webhook_subscriptions SET failures=0, state=CASE WHEN state='paused' THEN 'active' ELSE state END
			WHERE tenant_id=$1 AND id=$2`, d.Tenant, d.SubID)
		return err
	case oc.gone:
		_, err := tx.Exec(ctx, `UPDATE webhook_subscriptions SET state='disabled', updated_at=now(), version=version+1 WHERE tenant_id=$1 AND id=$2`, d.Tenant, d.SubID)
		return err
	}
	var failures int
	var state string
	if err := tx.QueryRow(ctx, `UPDATE webhook_subscriptions SET failures=failures+1 WHERE tenant_id=$1 AND id=$2 RETURNING failures, state`,
		d.Tenant, d.SubID).Scan(&failures, &state); err != nil {
		return err
	}
	if failures >= breakerLimit && state == "active" {
		s.log.Error("ALERTA circuit breaker: subscription pausada", "trace_id", randHex(16), "subscription", d.SubID, "failures", failures)
		_, err := tx.Exec(ctx, `UPDATE webhook_subscriptions SET state='paused', updated_at=now(), version=version+1 WHERE tenant_id=$1 AND id=$2`, d.Tenant, d.SubID)
		return err
	}
	return nil
}
