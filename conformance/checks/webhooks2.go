package checks

import (
	"net/http"
	"time"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
	"github.com/axuzme/akanban/conformance/sigverify"
	"github.com/axuzme/akanban/conformance/webhookrx"
)

// webhookChecks2 cobre filtros, validação, rotação, autorização, ordem e anti-replay.
func webhookChecks2() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "webhooks", "write") }
	return []runner.Check{
		w(chk("AK-HOOK-010", "webhooks", 3, "§6.5", "board_ids filtra: evento de outro board não chega; do board filtrado chega", func(t *T) {
			t.Fixture()
			recv(t)
			b2, cols2 := freshBoard(t, "hk10")
			s := mkSub(t, []string{"*"}, []string{b2})
			defer s.close(t)
			other := mkCard(t, nil)
			mine := cardIn(t, b2, cols2[0], "filtrado")
			waitEvent(t, s, 20*time.Second, evOf("card.created", str(mine, "id")))
			noEvent(t, s, 2*time.Second, evOf("card.created", str(other, "id")))
		})),
		w(chk("AK-HOOK-011", "webhooks", 3, "§6.3.2", "event_types filtra: assinatura só de card.deleted não recebe card.created", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"akanban.v1.card.deleted"}, nil)
			defer s.close(t)
			c := mkCard(t, nil)
			del(t, t.E.RW, "/cards/"+str(c, "id"), `"1"`)
			waitEvent(t, s, 20*time.Second, evOf("card.deleted", str(c, "id")))
			noEvent(t, s, 1500*time.Millisecond, evOf("card.created", ""))
		})),
		w(chk("AK-HOOK-012", "webhooks", 3, "§6.3.2, §6.5.1", "Criação inválida → 422: tipo de evento desconhecido, esquema ftp, url ausente, secret escolhido pelo cliente", func(t *T) {
			t.Fixture()
			rx := recv(t)
			u := rx.Endpoint("invalido" + itoa(next()))
			for name, body := range map[string]M{
				"tipo desconhecido": {"url": u, "event_types": []any{"akanban.v1.coisa.inexistente"}},
				"esquema ftp":       {"url": "ftp://x.example.test/h", "event_types": []any{"*"}},
				"sem url":           {"event_types": []any{"*"}},
				"secret do cliente": {"url": u, "event_types": []any{"*"}, "secret": "cliente-escolheu-este-segredo-aleatorio-1234567890"},
			} {
				r := call(t, t.E.RW, http.MethodPost, "/webhook-subscriptions", client.Opts{JSON: body})
				t.Expect(r.Status == 422 && r.IsProblemJSON(), "%s: status %d (esperado 422 problem)", name, r.Status)
			}
		})),
		w(chk("AK-HOOK-013", "webhooks", 3, "§6.11", "rotate-secret: devolve novo secret; entregas seguintes levam 2 v1 e ambos os segredos verificam", func(t *T) {
			t.Fixture()
			rx := recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			r := call(t, t.E.RW, http.MethodPost, "/webhook-subscriptions/"+s.id+"/rotate-secret", client.Opts{})
			t.Require(r.Status >= 200 && r.Status < 300, "rotate-secret: status %d", r.Status)
			ns := str(r.Map(), "secret")
			t.Require(len(ns) >= 43 && ns != s.secret, "novo secret ausente/igual")
			rx.SetSecrets(s.name, ns, s.secret)
			ping(t, s)
			_, d := waitEvent(t, s, 20*time.Second, evOf("webhook.ping", ""))
			_, sigs, ok := sigverify.Parse(d.Header.Get("Akanban-Signature"))
			t.Require(ok, "header malformado")
			t.Expect(len(sigs) == 2, "durante a rotação esperava 2 v1, vieram %d", len(sigs))
			now := d.At
			t.Expect(sigverify.Verify(ns, d.Header.Get("Akanban-Signature"), d.Body, now, sigverify.DefaultTolerance).Valid, "segredo novo não verifica")
			t.Expect(sigverify.Verify(s.secret, d.Header.Get("Akanban-Signature"), d.Body, now, sigverify.DefaultTolerance).Valid, "segredo antigo não verifica na janela de graça")
		})),
		w(chk("AK-HOOK-014", "webhooks", 3, "§6.5.4", "state=disabled interrompe entregas", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			g, gr := getOK(t, t.E.RW, "/webhook-subscriptions/"+s.id)
			_ = g
			patchOK(t, t.E.RW, "/webhook-subscriptions/"+s.id, gr.ETag(), M{"state": "disabled"})
			c := mkCard(t, nil)
			noEvent(t, s, 2500*time.Millisecond, evOf("card.created", str(c, "id")))
		})),
		w(chk("AK-HOOK-015", "webhooks", 3, "§6.5.3, §5.12.5", "Autorização: ro não cria (403); outro tenant não vê a subscription (404); board sem grant → 422", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			if ro := t.E.RO; ro != nil {
				r := call(t, ro, http.MethodPost, "/webhook-subscriptions", client.Opts{JSON: M{"url": t.E.Recv.Endpoint("ro"), "event_types": []any{"*"}}})
				problem(t, r, 403, "insufficient-scope")
			}
			if o := t.E.Other; o != nil {
				r := call(t, o, http.MethodGet, "/webhook-subscriptions/"+s.id, client.Opts{})
				problem(t, r, 404, "not-found")
				noLeak(t, r, s.secret, s.body["url"].(string))
			}
			if ng := t.E.NG; ng != nil {
				r := call(t, ng, http.MethodPost, "/webhook-subscriptions", client.Opts{JSON: M{"url": t.E.Recv.Endpoint("ng"), "event_types": []any{"*"}, "board_ids": []any{t.E.BoardID}}})
				t.Expect(r.Status == 422 && r.IsProblemJSON(), "board sem grant em board_ids: status %d (esperado 422)", r.Status)
				if r.Status == 201 {
					t.E.Delete(t.Ctx(), ng, "/webhook-subscriptions/"+str(r.Map(), "id"))
				}
			}
		})),
		w(chk("AK-HOOK-016", "webhooks", 3, "§6.4.2", "akanbanseq estritamente crescente entre mudanças sequenciais no workspace", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			var cs []string
			for i := 0; i < 3; i++ {
				cs = append(cs, str(mkCard(t, nil), "id"))
			}
			var last float64
			for _, id := range cs {
				ev, _ := waitEvent(t, s, 20*time.Second, evOf("card.created", id))
				t.Expect(num(ev, "akanbanseq") > last, "akanbanseq %v não > %v", ev["akanbanseq"], last)
				last = num(ev, "akanbanseq")
			}
		})),
		w(chk("AK-HOOK-017", "webhooks", 3, "§6.7.3", "redeliver de entrega inexistente → 404 not-found", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			r := call(t, t.E.RW, http.MethodPost, "/webhook-subscriptions/"+s.id+"/deliveries/akconf-inexistente/redeliver", client.Opts{})
			problem(t, r, 404, "not-found")
		})),
		w(chk("AK-REPLAY-001", "anti_replay", 3, "§6.9.2, §6.10", "Sobre entrega REAL: replay (+301s/-301s), corpo adulterado, segredo errado, t adulterado e cabeçalho malformado são rejeitados pelo Verify; íntegra é aceita", func(t *T) {
			t.Fixture()
			recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			ping(t, s)
			_, d := waitEvent(t, s, 20*time.Second, evOf("webhook.ping", ""))
			h, body, now, tol := d.Header.Get("Akanban-Signature"), d.Body, d.At, sigverify.DefaultTolerance
			tt, sigs, _ := sigverify.Parse(h)
			cases := []struct {
				name string
				got  sigverify.Result
				want sigverify.Reason
			}{
				{"íntegra", sigverify.Verify(s.secret, h, body, now, tol), sigverify.ReasonOK},
				{"replay +301s", sigverify.Verify(s.secret, h, body, time.Unix(tt, 0).Add(301*time.Second), tol), sigverify.ReasonTimestamp},
				{"relógio -301s", sigverify.Verify(s.secret, h, body, time.Unix(tt, 0).Add(-301*time.Second), tol), sigverify.ReasonTimestamp},
				{"corpo adulterado", sigverify.Verify(s.secret, h, append([]byte{' '}, body...), now, tol), sigverify.ReasonMismatch},
				{"segredo errado", sigverify.Verify(s.secret+"x", h, body, now, tol), sigverify.ReasonMismatch},
				{"t adulterado", sigverify.Verify(s.secret, sigverify.Header(tt+1, sigs[0]), body, now, tol), sigverify.ReasonMismatch},
				{"malformado", sigverify.Verify(s.secret, "v1="+sigs[0], body, now, tol), sigverify.ReasonMalformedHeader},
			}
			for _, c := range cases {
				t.Expect(c.got.Reason == c.want, "%s: reason=%s, esperado %s", c.name, c.got.Reason, c.want)
			}
		})),
		w(chk("AK-REPLAY-002", "anti_replay", 3, "§6.10.2", "Receptor deduplica por Akanban-Event-Id: reentrega de evento já processado é marcada duplicata e respondida 2xx", func(t *T) {
			t.Fixture()
			rx := recv(t)
			s := mkSub(t, []string{"*"}, nil)
			defer s.close(t)
			ping(t, s)
			_, d := waitEvent(t, s, 20*time.Second, evOf("webhook.ping", ""))
			t.Require(d.Sig.Valid, "assinatura da entrega original inválida: %s", d.Sig.Reason)
			// Reenvia a MESMA entrega (replay capturado) ao receptor: deve ser detectada como duplicata e aceita (2xx).
			req, _ := http.NewRequestWithContext(t.Ctx(), http.MethodPost, rx.Endpoint(s.name), bytesReader(d.Body))
			for k, v := range d.Header {
				req.Header[k] = v
			}
			resp, err := http.DefaultClient.Do(req)
			t.Require(err == nil, "replay ao receptor: %v", err)
			resp.Body.Close()
			t.Expect(resp.StatusCode/100 == 2, "receptor respondeu %d à duplicata", resp.StatusCode)
			dup, ok := rx.Wait(s.name, 2*time.Second, func(x webhookrx.Delivery) bool { return x.Duplicate })
			t.Expect(ok && dup.EventID() == d.EventID(), "duplicata não detectada pelo Akanban-Event-Id")
		})),
	}
}
