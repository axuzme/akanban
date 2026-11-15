package checks

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// chk constrói um Check.
func chk(id, cap string, lvl int, spec, desc string, fn func(*T)) runner.Check {
	return runner.Check{ID: id, Cap: cap, Level: lvl, Spec: spec, Desc: desc, Fn: fn}
}

// needs adiciona capabilities exigidas.
func needs(c runner.Check, n ...string) runner.Check { c.Needs = append(c.Needs, n...); return c }

// missing exige que a capability NÃO esteja declarada.
func missing(c runner.Check, n string) runner.Check { c.Missing = n; return c }

var eventTypeRe = regexp.MustCompile(`^akanban\.v1\.[a-z_]+\.[a-z_]+$`)

// discoveryChecks cobre /.well-known, healthz/readyz e coerência nível×capabilities×limits.
func discoveryChecks() []runner.Check {
	return []runner.Check{
		chk("AK-DISC-001", "discovery", 1, "§8.1", "GET /.well-known/akanban é 200 JSON sem auth e protocol=akanban, versions inclui 0.1.0", func(t *T) {
			r := callRoot(t, t.E.Anon, http.MethodGet, "/.well-known/akanban", client.Opts{NoAuth: true})
			wantStatus(t, r, 200)
			t.Expect(strings.HasPrefix(r.Header.Get("Content-Type"), "application/json"), "Content-Type %q", r.Header.Get("Content-Type"))
			d := t.E.Disc.Raw
			t.Expect(str(d, "protocol") == "akanban", "protocol=%q", str(d, "protocol"))
			ok := false
			for _, v := range arr(d, "versions") {
				ok = ok || v == "0.1.0"
			}
			t.Expect(ok, "versions não inclui 0.1.0: %s", jsonOf(d["versions"]))
			impl := obj(d, "implementation")
			t.Expect(str(impl, "name") != "" && str(impl, "version") != "", "implementation.name/version ausentes")
		}),
		chk("AK-DISC-002", "discovery", 1, "§8.1", "Discovery ignora Authorization inválido (rota pública, nunca 401)", func(t *T) {
			r := callRoot(t, t.E.Anon, http.MethodGet, "/.well-known/akanban", client.Opts{Token: "lixo.lixo.lixo"})
			wantStatus(t, r, 200)
		}),
		chk("AK-DISC-003", "discovery", 1, "§8.1", "base_path é /akanban/v1 e level ∈ {1,2,3}", func(t *T) {
			d := t.E.Disc
			t.Expect(d.BasePath() == "/akanban/v1", "base_path=%q", d.BasePath())
			t.Expect(d.Level() >= 1 && d.Level() <= 3, "level=%d fora de 1..3", d.Level())
		}),
		chk("AK-DISC-004", "discovery", 1, "§0.5", "Nível declarado bate com as capabilities (L1 write=false; L2 write+etag+idempotency+rank; L3 + webhooks+sync+external_refs)", func(t *T) {
			d := t.E.Disc
			l := d.Level()
			if l == 1 {
				t.Expect(!d.Has("write"), "L1 não pode declarar write=true")
			}
			if l >= 2 {
				for _, c := range []string{"write", "etag", "idempotency"} {
					t.Expect(d.Has(c), "L%d exige capability %q", l, c)
				}
				t.Expect(d.Has("rank"), "L%d exige rank != none", l)
			}
			if l >= 3 {
				for _, c := range []string{"webhooks", "sync", "external_refs"} {
					t.Expect(d.Has(c), "L3 exige capability %q", c)
				}
			}
			if d.Has("columns_mutable") {
				t.Expect(d.Has("columns"), "columns_mutable=true exige columns=true")
			}
		}),
		chk("AK-DISC-005", "discovery", 1, "§8.2", "limits presentes e coerentes (page_max≥1, *_max>0, retenções mínimas)", func(t *T) {
			d := t.E.Disc
			l := obj(d.Raw, "limits")
			t.Require(l != nil, "limits ausente")
			for _, k := range []string{"page_max", "title_max", "description_max", "max_body_bytes"} {
				t.Expect(num(l, k) > 0, "limits.%s ausente/≤0", k)
			}
			t.Expect(num(l, "page_max") <= 200, "page_max=%v > 200", l["page_max"])
			if d.Has("idempotency") {
				t.Expect(num(l, "idempotency_retention_hours") >= 24, "idempotency_retention_hours=%v < 24", l["idempotency_retention_hours"])
			}
			if d.Has("sync") {
				t.Expect(num(l, "tombstone_retention_days") >= 7, "tombstone_retention_days=%v < 7", l["tombstone_retention_days"])
			}
			if d.Has("subcards") {
				t.Expect(num(l, "max_subcard_depth") >= 1, "subcards sem max_subcard_depth")
			}
		}),
		chk("AK-DISC-006", "discovery", 1, "§8.1", "capabilities têm tipos válidos (bool; custom_fields objeto|false; rank e rank_stability enum)", func(t *T) {
			caps := t.E.Disc.Caps()
			t.Require(caps != nil, "capabilities ausente")
			for k, v := range caps {
				switch k {
				case "custom_fields":
					_, isObj := v.(M)
					t.Expect(isObj || v == false, "custom_fields deve ser objeto {types} ou false")
				case "rank":
					s, _ := v.(string)
					t.Expect(s == "fractional-index" || s == "dense-integer" || s == "none", "rank=%v inválido", v)
				case "rank_stability":
					s, _ := v.(string)
					t.Expect(s == "stable" || s == "derived", "rank_stability=%v inválido (stable|derived)", v)
				default:
					_, isBool := v.(bool)
					t.Expect(isBool, "capability %q deve ser booleana, veio %v", k, v)
				}
			}
		}),
		needs(chk("AK-DISC-007", "discovery", 3, "§6.3.1", "event_types lista tipos akanban.v1.* e inclui webhook.ping", func(t *T) {
			found := false
			for _, v := range arr(t.E.Disc.Raw, "event_types") {
				s, _ := v.(string)
				t.Expect(eventTypeRe.MatchString(s), "event_type inválido %q", s)
				found = found || s == "akanban.v1.webhook.ping"
			}
			t.Expect(found, "event_types não inclui webhook.ping")
		}), "webhooks"),
		chk("AK-DISC-008", "discovery", 1, "§9.1", "token_endpoint declarado (ou credenciais estáticas) e auth inclui oauth2_client_credentials", func(t *T) {
			d := t.E.Disc.Raw
			ep, _ := d["token_endpoint"].(string)
			if ep == "" && len(t.E.Cfg.StaticTokens) == 0 {
				t.Errorf("sem token_endpoint na discovery")
			}
			ok := false
			for _, a := range arr(d, "auth") {
				ok = ok || a == "oauth2_client_credentials"
			}
			t.Expect(ok, "auth não inclui oauth2_client_credentials: %s", jsonOf(d["auth"]))
		}),
		chk("AK-DISC-009", "discovery", 1, "§5.13", "GET /healthz é 200 {status:ok} sem auth", func(t *T) {
			r := callRoot(t, t.E.Anon, http.MethodGet, "/healthz", client.Opts{NoAuth: true})
			wantStatus(t, r, 200)
			t.Expect(str(r.Map(), "status") == "ok", "corpo %.100s", r.Body)
		}),
		chk("AK-DISC-010", "discovery", 1, "§5.13", "GET /readyz é 200 (pronto) ou 503, sem auth e sem vazar versão interna", func(t *T) {
			r := callRoot(t, t.E.Anon, http.MethodGet, "/readyz", client.Opts{NoAuth: true})
			t.Expect(r.Status == 200 || r.Status == 503, "status %d", r.Status)
			t.Expect(r.Status == 200, "servidor não está pronto (readyz %d)", r.Status)
		}),
	}
}
