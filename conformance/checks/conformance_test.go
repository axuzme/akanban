package checks_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/axuzme/akanban/conformance/checks"
	"github.com/axuzme/akanban/conformance/runner"
)

// suite roda a suíte contra o fake com os filtros dados.
func suite(t *testing.T, f *fake, strict bool, only ...string) *runner.Report {
	t.Helper()
	cfg := &runner.Config{BaseURL: f.srv.URL, Clients: map[string]runner.ClientCfg{
		"rw": {ClientID: "rw", ClientSecret: "s-rw"}, "ro": {ClientID: "ro", ClientSecret: "s-ro"},
		"other_tenant": {ClientID: "other", ClientSecret: "s-other"}, "no_grant": {ClientID: "no_grant", ClientSecret: "s-ng"}}}
	cfg.WebhookReceiver.Listen = "127.0.0.1:0"
	return runner.Run(context.Background(), cfg, checks.All(), runner.Options{Only: only, Strict: strict, Timeout: 60})
}

// TestCorrectFakePassesEverything: o fake correto não pode ter NENHUM FAIL; SKIPs são só de capability não declarada ou não verificável.
func TestCorrectFakePassesEverything(t *testing.T) {
	f := newFake()
	defer f.close()
	rep := suite(t, f, false)
	if rep.SetupError != "" {
		t.Fatalf("setup: %s", rep.SetupError)
	}
	for _, r := range rep.Results {
		if r.Status == runner.Fail {
			t.Errorf("FAIL %s %s: %v", r.ID, r.Desc, r.Messages)
		}
		if r.Status == runner.Skip && r.SkipKind == runner.SkipRuntime {
			t.Logf("SKIP(runtime) %s: %s", r.ID, r.Reason)
		}
	}
	if rep.Summary.Pass < 100 {
		t.Errorf("poucos checks passaram: %+v", rep.Summary)
	}
	t.Logf("fake correto: %+v", rep.Summary)
	if rep.ExitCode() != 0 {
		t.Errorf("exit code %d, esperado 0", rep.ExitCode())
	}
	md := rep.Markdown()
	if !strings.Contains(md, "## webhooks") || strings.Contains(md, "akconf-secret") {
		t.Errorf("markdown inesperado")
	}
}

// TestStrictFailsOnUndeclaredCapabilitySkips: -strict reprova SKIP de capability não declarada dentro do nível.
func TestStrictFailsOnUndeclaredCapabilitySkips(t *testing.T) {
	f := newFake()
	defer f.close()
	rep := suite(t, f, true, "attachments", "dependencies")
	if rep.Summary.Fail != 0 || rep.Summary.Skip == 0 {
		t.Fatalf("esperava só SKIPs: %+v", rep.Summary)
	}
	if rep.ExitCode() != 1 {
		t.Errorf("-strict deveria sair 1 com SKIP not-declared; exit=%d", rep.ExitCode())
	}
	rep.Strict = false
	if rep.ExitCode() != 0 {
		t.Errorf("sem -strict exit deveria ser 0")
	}
}

// TestMutantsAreRejected: cada mutante viola UM invariante e a suíte DEVE reprovar com o check certo.
func TestMutantsAreRejected(t *testing.T) {
	cases := []struct {
		mut    string
		only   []string
		expect string   // ID do check ou grupo
		extra  []string // configuração base do fake (ex.: derived)
	}{
		{"ignore_if_match", []string{"AK-ETAG"}, "AK-ETAG-001", nil},
		{"leak_on_404", []string{"AK-AUTHZ-008"}, "AK-AUTHZ-008", nil},
		{"accept_alg_none", []string{"AK-AUTHZ-003"}, "AK-AUTHZ-003", nil},
		{"no_idem", []string{"AK-IDEM"}, "AK-IDEM-001", nil},
		{"mass_assign_ignore", []string{"AK-MASS"}, "AK-MASS-001", nil},
		{"no_scrub", []string{"AK-PRIV-001", "AK-SYNC-005"}, "AK-PRIV-001", nil},
		{"sig_no_timestamp", []string{"AK-HOOK-003"}, "AK-HOOK-003", nil},
		{"no_retry", []string{"AK-HOOK-008"}, "AK-HOOK-008", nil},
		{"event_id_changes", []string{"AK-HOOK-008"}, "AK-HOOK-008", nil},
		{"seq_repeat", []string{"AK-SYNC-002"}, "AK-SYNC-002", nil},
		{"honor_tenant_header", []string{"AK-AUTHZ-012"}, "AK-AUTHZ-012", nil},
		{"wrong_method_404", []string{"AK-AUTHZ-013"}, "AK-AUTHZ-013", nil},
		{"cursor_unchecked", []string{"AK-PAGE-005"}, "AK-PAGE-005", nil},
		{"move_ignores_ref", []string{"AK-RANK-002"}, "AK-RANK-002", nil},
		{"ignore_origin", []string{"AK-SYNC-009"}, "AK-SYNC-009", nil},
		{"scope_not_enforced", []string{"AK-AUTHZ-006"}, "AK-AUTHZ-006", nil},
		{"secret_on_get", []string{"AK-HOOK-001"}, "AK-HOOK-001", nil},
		{"cap_404", []string{"capabilities"}, "capabilities", nil},
		// Delta do ADENDO 2: cada mutante deve ser reprovado pelo check certo.
		{"ignore_order_rev", []string{"AK-ORDER-002"}, "AK-ORDER-002", nil},
		{"two_selectors", []string{"AK-MOVE-001"}, "AK-MOVE-001", nil},
		{"no_reorder_emit", []string{"AK-STAB-003", "AK-STAB-004"}, "AK-STAB-003", []string{"derived"}},
		{"no_reorder_emit", []string{"AK-STAB-004"}, "AK-STAB-004", []string{"derived"}},
		{"no_reordered_header", []string{"AK-STAB-002"}, "AK-STAB-002", []string{"derived"}},
		// Delta do ADENDO 3: order_revision opaca, lacunas aceitas na origem, plain-only.
		{"static_order_rev", []string{"AK-ORDER-001", "AK-ORDER-004"}, "AK-ORDER-001", nil},
		{"static_order_rev", []string{"AK-ORDER-004"}, "AK-ORDER-004", nil},
		{"derived_rewrites_origin", []string{"AK-STAB-006"}, "AK-STAB-006", []string{"derived"}},
		{"omit_origin_reordered", []string{"AK-STAB-002"}, "AK-STAB-002", []string{"derived"}},
		{"omit_origin_reordered", []string{"AK-STAB-006"}, "AK-STAB-006", []string{"derived"}},
		{"int_order_rev", []string{"AK-ORDER-001", "AK-CORE-007"}, "AK-CORE-007", nil},
		{"completed_not_cleared", []string{"AK-CARD-012"}, "AK-CARD-012", nil},
		{"stable_rewrites", []string{"AK-STAB-001"}, "AK-STAB-001", nil},
		{"poll_nonstrict", []string{"AK-POLL-001"}, "AK-POLL-001", nil},
		{"poll_order_wrong", []string{"AK-POLL-001"}, "AK-POLL-001", nil},
		{"cascade_ignored", []string{"AK-DEL-004", "AK-DEL-005"}, "AK-DEL-004", nil},
		{"col_delete_cascade", []string{"AK-DEL-001"}, "AK-DEL-001", nil},
		{"bad_id_charset", []string{"AK-ID-001"}, "AK-ID-001", nil},
	}
	for _, c := range cases {
		c := c
		t.Run(c.mut+"/"+c.expect, func(t *testing.T) {
			f := newFake(append([]string{c.mut}, c.extra...)...)
			defer f.close()
			rep := suite(t, f, false, c.only...)
			if rep.SetupError != "" {
				t.Fatalf("setup: %s", rep.SetupError)
			}
			caught := false
			for _, r := range rep.Results {
				if r.Status == runner.Fail && (r.ID == c.expect || r.Cap == c.expect) {
					caught = true
				}
			}
			if !caught {
				t.Errorf("mutante %q NÃO foi reprovado por %s; resumo %+v", c.mut, c.expect, rep.Summary)
			}
			if rep.ExitCode() == 0 {
				t.Errorf("exit code 0 com mutante %q", c.mut)
			}
		})
	}
}

// passed devolve os IDs com PASS do relatório.
func passed(rep *runner.Report) map[string]bool {
	out := map[string]bool{}
	for _, r := range rep.Results {
		if r.Status == runner.Pass {
			out[r.ID] = true
		}
	}
	return out
}

// TestDeltaChecksRunAndPass: no fake correto os checks do ADENDO 2 PASSAM (não ficam silenciosamente pulados).
func TestDeltaChecksRunAndPass(t *testing.T) {
	f := newFake()
	defer f.close()
	rep := suite(t, f, false)
	got := passed(rep)
	for _, id := range []string{"AK-DISC-011", "AK-DISC-012", "AK-CORE-007", "AK-ID-001", "AK-COLUMN-011", "AK-COLUMN-012", "AK-COLUMN-013",
		"AK-MOVE-001", "AK-MOVE-002", "AK-MOVE-003", "AK-MOVE-005", "AK-MOVE-006", "AK-MOVE-007",
		"AK-ORDER-001", "AK-ORDER-002", "AK-ORDER-003", "AK-ORDER-004", "AK-ORDER-005", "AK-STAB-001", "AK-STAB-005", "AK-CARD-012", "AK-CARD-015",
		"AK-POLL-001", "AK-POLL-002", "AK-POLL-003", "AK-POLL-004", "AK-POLL-005", "AK-POLL-006", "AK-POLL-007", "AK-POLL-008",
		"AK-DEL-001", "AK-DEL-002", "AK-DEL-003", "AK-DEL-004", "AK-DEL-005", "AK-DEL-006"} {
		if !got[id] {
			t.Errorf("%s não passou no fake correto (stable/fractional)", id)
		}
	}
}

// TestVariantsPass: variantes de configuração do fake (derived, sem polling, sem position) não têm FAIL; checks de ausência rodam.
func TestVariantsPass(t *testing.T) {
	cases := []struct {
		name string
		cfg  []string
		want []string
	}{
		{"derived", []string{"derived"}, []string{"AK-STAB-002", "AK-STAB-003", "AK-STAB-004", "AK-POLL-010", "AK-DISC-011", "AK-ORDER-002", "AK-MOVE-003", "AK-STAB-006"}},
		{"plain_only", []string{"plain_only"}, []string{"AK-CARD-010", "AK-CARD-015"}},
		{"no_polling", []string{"no_polling"}, []string{"AK-POLL-009"}},
		{"no_position", []string{"no_position"}, []string{"AK-MOVE-004"}},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			f := newFake(c.cfg...)
			defer f.close()
			rep := suite(t, f, false)
			if rep.SetupError != "" {
				t.Fatalf("setup: %s", rep.SetupError)
			}
			for _, r := range rep.Results {
				if r.Status == runner.Fail {
					t.Errorf("FAIL %s %s: %v", r.ID, r.Desc, r.Messages)
				}
			}
			got := passed(rep)
			for _, id := range c.want {
				if !got[id] {
					t.Errorf("%s não passou na variante %s", id, c.name)
				}
			}
		})
	}
}

var idParse = regexp.MustCompile(`strings\.(HasPrefix|HasSuffix|Split|SplitN|Cut|TrimPrefix|TrimSuffix|Index|Fields)\(\s*(str\([^)]*"[a-z_]*id"\)|[a-zA-Z.\[\]]*[iI]ds?(\[[^]]*\])?\b)`)

// TestSuiteNeverParsesIds: ids são opacos (§5.15) — o código dos checks nunca fatia, prefixa nem inspeciona ids.
func TestSuiteNeverParsesIds(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, fn := range files {
		if strings.HasSuffix(fn, "_test.go") {
			continue
		}
		b, err := os.ReadFile(fn)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if idParse.MatchString(line) {
				t.Errorf("%s:%d parseia id (ids são opacos): %s", fn, i+1, strings.TrimSpace(line))
			}
		}
	}
}
