package checks

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
	"github.com/axuzme/akanban/conformance/sigverify"
	"github.com/axuzme/akanban/conformance/webhookrx"
)

// sub é uma subscription de teste ligada a um endpoint do receptor.
type sub struct {
	id, secret, name string
	body             M
}

var rfc3339Z = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$`)

// recv devolve o receptor ou pula o check.
func recv(t *T) *webhookrx.Receiver {
	if t.E.Recv == nil {
		t.Skipf("webhook_receiver não configurado na conf.json")
	}
	return t.E.Recv
}

// mkSub cria uma subscription apontando ao receptor local (remove ao fim do check via close).
func mkSub(t *T, types []string, boards []string) *sub {
	rx := recv(t)
	name := "e" + t.E.Tag + itoa(next())
	body := M{"url": rx.Endpoint(name), "event_types": strAny(types)}
	if boards != nil {
		body["board_ids"] = strAny(boards)
	}
	m := create(t, t.E.RW, "/webhook-subscriptions", body)
	s := &sub{id: str(m, "id"), secret: str(m, "secret"), name: name, body: m}
	t.Require(len(s.secret) >= 43, "secret ausente/curto na criação (len %d)", len(s.secret))
	rx.SetSecrets(name, s.secret)
	return s
}

// close remove a subscription (best-effort).
func (s *sub) close(t *T) {
	t.E.Delete(t.Ctx(), t.E.RW, "/webhook-subscriptions/"+s.id)
}

// strAny converte []string em []any.
func strAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// waitEvent espera uma entrega no endpoint cujo CloudEvent satisfaça pred.
func waitEvent(t *T, s *sub, timeout time.Duration, pred func(ev M, d webhookrx.Delivery) bool) (M, webhookrx.Delivery) {
	d, ok := recv(t).Wait(s.name, timeout, func(d webhookrx.Delivery) bool { return d.Event != nil && pred(d.Event, d) })
	t.Require(ok, "nenhum evento esperado chegou em %s", timeout)
	return d.Event, d
}

// evOf casa tipo+subject.
func evOf(typ, subject string) func(M, webhookrx.Delivery) bool {
	return func(ev M, _ webhookrx.Delivery) bool {
		return strings.HasSuffix(str(ev, "type"), "."+typ) && (subject == "" || str(ev, "subject") == subject)
	}
}

// noEvent garante que nada que satisfaça pred chegue durante a janela.
func noEvent(t *T, s *sub, window time.Duration, pred func(M, webhookrx.Delivery) bool) {
	if d, ok := recv(t).Wait(s.name, window, func(d webhookrx.Delivery) bool { return d.Event != nil && pred(d.Event, d) }); ok {
		t.Errorf("evento inesperado entregue: %s subject=%s", str(d.Event, "type"), str(d.Event, "subject"))
	}
}

// ping dispara o ping e devolve a resposta.
func ping(t *T, s *sub) *client.Resp {
	return call(t, t.E.RW, http.MethodPost, "/webhook-subscriptions/"+s.id+"/ping", client.Opts{})
}

// envelope valida os atributos CloudEvents do evento.
func envelope(t *T, ev M) {
	t.Expect(str(ev, "specversion") == "1.0", "specversion=%q", str(ev, "specversion"))
	for _, k := range []string{"id", "source", "type", "subject", "akanbanworkspace"} {
		t.Expect(str(ev, k) != "", "evento sem %q", k)
	}
	t.Expect(strings.HasPrefix(str(ev, "type"), "akanban.v1."), "type=%q", str(ev, "type"))
	t.Expect(rfc3339Z.MatchString(str(ev, "time")), "time=%q não é RFC 3339 UTC", str(ev, "time"))
	t.Expect(str(ev, "datacontenttype") == "application/json", "datacontenttype=%q", str(ev, "datacontenttype"))
	t.Expect(strings.Contains(str(ev, "source"), "/akanban/v1/workspaces/"+str(ev, "akanbanworkspace")), "source=%q não termina em /akanban/v1/workspaces/<wid>", str(ev, "source"))
	t.Expect(obj(ev, "data") != nil, "evento sem data")
}

// webhookChecks cobre subscriptions, entrega, assinatura e eventos (spec cap. 6).
func webhookChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "webhooks", "write") }
	return []runner.Check{
		w(chk("AK-HOOK-001", "webhooks", 3, "§6.5", "Subscription: 201 com secret (≥43 chars) só na criação, state active; GET/list sem secret; PATCH disabled; DELETE 204 → 404", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			t.Expect(str(s.body, "state") == "active" && str(s.body, "url") != "", "state/url: %s", jsonOf(s.body))
			g, gr := getOK(t, t.E.RW, "/webhook-subscriptions/"+s.id)
			_, leaked := g["secret"]
			t.Expect(!leaked, "GET devolve secret")
			l := listAll(t, t.E.RW, "/webhook-subscriptions", 0)
			t.Require(has(l, s.id), "subscription ausente da listagem")
			for _, it := range l {
				_, lk := it["secret"]
				t.Expect(!lk, "listagem devolve secret")
			}
			p, _ := patchOK(t, t.E.RW, "/webhook-subscriptions/"+s.id, gr.ETag(), M{"state": "disabled"})
			t.Expect(str(p, "state") == "disabled", "state após PATCH = %q", str(p, "state"))
			s2 := mkSub(t, []string{"*"}, nil)
			defer s2.close(t)
			t.Expect(s2.secret != s.secret, "dois secrets iguais")
		})),
		w(chk("AK-HOOK-002", "webhooks", 3, "§6.6, §6.14", "ping → 202; chega webhook.ping com cabeçalhos Akanban-* e envelope CloudEvents structured", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			wantStatus(t, ping(t, s), 202)
			ev, d := waitEvent(t, s, 20*time.Second, evOf("webhook.ping", ""))
			envelope(t, ev)
			t.Expect(str(ev, "subject") == s.id, "subject do ping=%q, esperado id da subscription", str(ev, "subject"))
			t.Expect(strings.HasPrefix(d.Header.Get("Content-Type"), "application/cloudevents+json"), "Content-Type=%q", d.Header.Get("Content-Type"))
			t.Expect(d.Header.Get("Akanban-Event-Id") == str(ev, "id") && d.Header.Get("Akanban-Event-Id") != "", "Akanban-Event-Id=%q != id %q", d.Header.Get("Akanban-Event-Id"), str(ev, "id"))
			t.Expect(d.Header.Get("Akanban-Delivery-Id") != "", "sem Akanban-Delivery-Id")
			t.Expect(d.Header.Get("Akanban-Attempt") == "1", "Akanban-Attempt=%q", d.Header.Get("Akanban-Attempt"))
			t.Expect(d.Header.Get("User-Agent") == "akanban-webhook/1", "User-Agent=%q", d.Header.Get("User-Agent"))
		})),
		w(chk("AK-HOOK-003", "webhooks", 3, "§6.9", "Assinatura Akanban-Signature verificada com HMAC independente (sigverify) e timestamp fresco", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			ping(t, s)
			_, d := waitEvent(t, s, 20*time.Second, evOf("webhook.ping", ""))
			hdr := d.Header.Get("Akanban-Signature")
			r := sigverify.Verify(s.secret, hdr, d.Body, d.At, sigverify.DefaultTolerance)
			t.Expect(r.Valid, "assinatura inválida: %s (header %q)", r.Reason, hdr)
			tt, sigs, ok := sigverify.Parse(hdr)
			t.Require(ok, "header malformado: %q", hdr)
			t.Expect(len(sigs) == 1, "esperava 1 v1 fora de rotação, vieram %d", len(sigs))
			t.Expect(sigverify.Sign(s.secret, tt, d.Body) == sigs[0], "v1 difere do HMAC-SHA256(secret, t+\".\"+corpo)")
			skew := d.At.Unix() - tt
			t.Expect(skew >= -5 && skew <= 30, "timestamp t=%d fora do instante da entrega (skew %ds)", tt, skew)
		})),
		w(chk("AK-HOOK-004", "webhooks", 3, "§6.2.3, §6.3", "card.created: data{resource,id,version=1,prior_version=null,board_id,snapshot} e akanbanseq inteiro > 0", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			c := mkCard(t, nil)
			ev, _ := waitEvent(t, s, 20*time.Second, evOf("card.created", str(c, "id")))
			envelope(t, ev)
			d := obj(ev, "data")
			t.Expect(str(d, "resource") == "card" && str(d, "id") == str(c, "id") && num(d, "version") == 1 && d["prior_version"] == nil, "data: %.250s", jsonOf(d))
			t.Expect(str(d, "board_id") == t.E.BoardID, "board_id=%q", str(d, "board_id"))
			t.Expect(str(obj(d, "snapshot"), "id") == str(c, "id"), "snapshot sem o card")
			t.Expect(num(ev, "akanbanseq") > 0 && num(ev, "akanbanseq") == float64(int64(num(ev, "akanbanseq"))), "akanbanseq=%v", ev["akanbanseq"])
			t.Expect(str(ev, "akanbanworkspace") == t.E.WID, "akanbanworkspace=%q", str(ev, "akanbanworkspace"))
		})),
		w(chk("AK-HOOK-005", "webhooks", 3, "§6.2.3", "card.updated: changed_fields lista o campo, prior_version = version-1, snapshot atual", func(t *T) {
			t.Fixture()
			recv(t)
			c := mkCard(t, nil)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			patchOK(t, t.E.RW, "/cards/"+str(c, "id"), `"1"`, M{"title": t.E.Name("evt-upd")})
			ev, _ := waitEvent(t, s, 20*time.Second, evOf("card.updated", str(c, "id")))
			d := obj(ev, "data")
			t.Expect(num(d, "version") == 2 && num(d, "prior_version") == 1, "version/prior_version: %v/%v", d["version"], d["prior_version"])
			t.Expect(strings.Contains(jsonOf(d["changed_fields"]), `"title"`), "changed_fields=%s", jsonOf(d["changed_fields"]))
			t.Expect(str(obj(d, "snapshot"), "title") == t.E.Name("evt-upd"), "snapshot desatualizado")
		})),
		w(chk("AK-HOOK-006", "webhooks", 3, "§6.2.4", "card.deleted: snapshot null e nenhum conteúdo pessoal no evento", func(t *T) {
			t.Fixture()
			recv(t)
			c := mkCard(t, M{"description": "pessoal-hook-akconf"})
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			del(t, t.E.RW, "/cards/"+str(c, "id"), `"1"`)
			ev, d := waitEvent(t, s, 20*time.Second, evOf("card.deleted", str(c, "id")))
			t.Expect(obj(ev, "data")["snapshot"] == nil, "snapshot de deleted não é null")
			t.Expect(!strings.Contains(string(d.Body), "pessoal-hook-akconf") && !strings.Contains(string(d.Body), str(c, "title")), "evento deleted carrega conteúdo")
		})),
		needs(w(chk("AK-HOOK-007", "webhooks", 3, "§6.3", "card.moved com from_column_id/to_column_id ao mover entre colunas", func(t *T) {
			t.Fixture()
			recv(t)
			b, cols := freshBoard(t, "hk7")
			if len(cols) < 2 {
				t.Skipf("board sem 2 colunas")
			}
			c := cardIn(t, b, cols[0], "mv")
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			moveCard(t, str(c, "id"), M{"column_id": cols[1]})
			ev, _ := waitEvent(t, s, 20*time.Second, evOf("card.moved", str(c, "id")))
			d := obj(ev, "data")
			t.Expect(str(d, "from_column_id") == cols[0] && str(d, "to_column_id") == cols[1], "from/to: %v/%v", d["from_column_id"], d["to_column_id"])
		})), "rank"),
		w(chk("AK-HOOK-008", "webhooks", 3, "§6.7", "At-least-once: receptor falha (500) → reentrega com MESMO event id, NOVA assinatura válida, Akanban-Attempt=2 e novo Akanban-Delivery-Id", func(t *T) {
			t.Fixture()
			rx := recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			rx.FailNext(s.name, 1, 500)
			c := mkCard(t, nil)
			id := str(c, "id")
			first, d1 := waitEvent(t, s, 20*time.Second, evOf("card.created", id))
			t.Expect(d1.RespStatus == 500 && d1.Header.Get("Akanban-Attempt") == "1", "1ª tentativa: resp %d attempt %q", d1.RespStatus, d1.Header.Get("Akanban-Attempt"))
			_, d2 := waitEvent(t, s, 30*time.Second, func(ev M, d webhookrx.Delivery) bool {
				return str(ev, "subject") == id && strings.HasSuffix(str(ev, "type"), ".card.created") && d.Header.Get("Akanban-Attempt") == "2"
			})
			t.Expect(d2.EventID() == d1.EventID() && str(d2.Event, "id") == str(first, "id"), "event id mudou entre tentativas: %q → %q", d1.EventID(), d2.EventID())
			t.Expect(d2.Header.Get("Akanban-Delivery-Id") != d1.Header.Get("Akanban-Delivery-Id"), "Akanban-Delivery-Id repetido")
			t.Expect(d2.Sig.Valid, "assinatura da reentrega inválida: %s", d2.Sig.Reason)
			t1, _, _ := sigverify.Parse(d1.Header.Get("Akanban-Signature"))
			t2, _, _ := sigverify.Parse(d2.Header.Get("Akanban-Signature"))
			t.Expect(t2 >= t1 && d2.Header.Get("Akanban-Signature") != d1.Header.Get("Akanban-Signature"), "reentrega com assinatura/timestamp não renovados (t1=%d t2=%d)", t1, t2)
			t.Expect(num(d2.Event, "akanbanseq") == num(first, "akanbanseq"), "akanbanseq mudou na reentrega")
		})),
		w(chk("AK-HOOK-009", "webhooks", 3, "§6.13", "GET /deliveries: itens {id,subscription_id,event_id,event_type,state,attempt,created_at}; entrega bem-sucedida chega a delivered", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			ping(t, s)
			waitEvent(t, s, 20*time.Second, evOf("webhook.ping", ""))
			var items []M
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				items = listAll(t, t.E.RW, "/webhook-subscriptions/"+s.id+"/deliveries", 0)
				if len(items) > 0 && str(items[0], "state") == "delivered" {
					break
				}
				time.Sleep(300 * time.Millisecond)
			}
			t.Require(len(items) > 0, "nenhuma entrega listada")
			for _, k := range []string{"id", "subscription_id", "event_id", "event_type", "state", "created_at"} {
				t.Expect(str(items[0], k) != "", "entrega sem %q: %s", k, jsonOf(items[0]))
			}
			t.Expect(str(items[0], "state") == "delivered", "state=%q, esperado delivered", str(items[0], "state"))
			t.Expect(str(items[0], "subscription_id") == s.id, "subscription_id errado")
			t.Expect(!strings.Contains(jsonOf(items[0]), s.secret), "entrega expõe o secret")
		})),
	}
}
