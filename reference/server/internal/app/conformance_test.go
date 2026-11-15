package app_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/app"
	"github.com/axuzme/akanban/reference/server/internal/jwtx"
)

// TestConformanciaSuite sobe o servidor completo e roda a suíte oficial (conformance/cmd/akconform) como subprocesso.
// O quê: exige ZERO FAIL e nenhum SKIP de capability declarada (só "n/a" de checks de ausência, "excluded" por filtro e os checks
// exclusivos do modo rank_stability oposto, "not-declared" com motivo rank_stability=...; sem -strict porque ele reprova esses últimos). Onde: gate de promoção do servidor de referência (L3).
func TestConformanciaSuite(t *testing.T) {
	runConformance(t, nil, func(c *app.Config) { c.TombstoneDays, c.BackoffScale = 30, 1 })
}

// TestConformanciaDerived roda a mesma suíte com o servidor em `rank_stability=derived` (AKANBAN_RANK_STABILITY=derived):
// ordem densa reescrita, Akanban-Reordered-Columns, op:"reorder" e column.reordered — zero FAIL e nenhum SKIP de capability declarada.
func TestConformanciaDerived(t *testing.T) {
	runConformance(t, nil, func(c *app.Config) { c.TombstoneDays, c.BackoffScale, c.Caps.RankStability = 30, 1, "derived" })
}

// TestConformanciaStress roda o check de rate limit (-stress) com o limite padrão de 600/min.
func TestConformanciaStress(t *testing.T) {
	runConformance(t, []string{"-only", "AK-LIMIT-006", "-stress"}, func(c *app.Config) { c.RatePerMin = 600 })
}

// runConformance sobe o servidor e roda akconform; extra = flags adicionais.
func runConformance(t *testing.T, extra []string, opt envOpt) {
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "conformance/cmd/akconform/main.go")); err != nil {
		t.Fatalf("suíte de conformidade ausente: %v", err)
	}
	e := newEnv(t, opt)
	e.startWorker()
	now := time.Now()
	expired, err := jwtx.Sign([]byte(testSecret), jwtx.Claims{Iss: e.cfg.BaseURL, Aud: e.cfg.BaseURL, Sub: "x", ClientID: "x",
		Exp: now.Add(-time.Hour).Unix(), Nbf: now.Add(-2 * time.Hour).Unix(), Iat: now.Add(-2 * time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	// cursor antigo + purga: qualquer cursor anterior a purged_upto responde 410
	old := ""
	for i := 0; i < 50; i++ { // percorre o snapshot até o cursor incremental (único sujeito a 410)
		u := B + "/workspaces/" + e.seed.WorkspaceA + "/changes?limit=200"
		if old != "" {
			u += "&cursor=" + old
		}
		feed := e.call("rw", "GET", u, nil).must(t, 200)
		old, _ = feed.J["next_cursor"].(string)
		if feed.J["has_more"] == false {
			break
		}
	}
	e.mk("rw", B+"/workspaces/"+e.seed.WorkspaceA+"/boards", map[string]any{"name": "pre-purge"})
	if _, err := e.pool.Exec(t.Context(), `UPDATE workspace_seq SET purged_upto = last WHERE workspace_id=$1`, e.seed.WorkspaceA); err != nil {
		t.Fatal(err)
	}
	cl := map[string]any{}
	for _, n := range []string{"rw", "ro", "other_tenant", "no_grant"} {
		c := e.seed.Clients[n]
		cl[n] = map[string]string{"client_id": c.ID, "client_secret": c.Secret}
	}
	conf := map[string]any{"base_url": e.ts.URL, "token_endpoint": e.ts.URL + "/oauth/token", "clients": cl,
		"workspace_id": e.seed.WorkspaceA, "read_board_id": e.seed.BoardA, "expired_token": expired, "expired_changes_cursor": old,
		"webhook_receiver": map[string]string{"listen": "127.0.0.1:0", "public_url": ""}}
	b, _ := json.Marshal(conf)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "conf.json")
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"run", "./conformance/cmd/akconform", "-config", cfgPath, "-level", "3", "-json", filepath.Join(dir, "r.json")}, extra...)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	rep, rerr := os.ReadFile(filepath.Join(dir, "r.json"))
	if rerr == nil && os.Getenv("AKANBAN_CONF_REPORT") != "" {
		_ = os.WriteFile(os.Getenv("AKANBAN_CONF_REPORT"), rep, 0o600)
	}
	var rj struct {
		Results []struct {
			ID       string `json:"id"`
			Status   string `json:"status"`
			SkipKind string `json:"skip_kind"`
			Reason   string `json:"reason"`
		} `json:"results"`
	}
	if rerr != nil || json.Unmarshal(rep, &rj) != nil {
		t.Fatalf("relatório JSON ilegível: %v", rerr)
	}
	for _, x := range rj.Results { // SKIP "n/a" = check de ausência de capability que o servidor declara; qualquer outro SKIP reprova
		modeOnly := x.SkipKind == "not-declared" && strings.HasPrefix(x.Reason, "rank_stability=") // check exclusivo do modo oposto (stable|derived)
		if x.Status == "SKIP" && x.SkipKind != "n/a" && x.SkipKind != "excluded" && !modeOnly {
			t.Errorf("SKIP indevido %s (%s): %s", x.ID, x.SkipKind, x.Reason)
		}
	}
	m := regexp.MustCompile(`PASS (\d+)\s+FAIL (\d+)\s+SKIP (\d+)`).FindStringSubmatch(string(out))
	if err != nil || m == nil || m[2] != "0" || strings.Contains(string(out), "ERRO DE SETUP") {
		t.Fatalf("conformidade reprovada (err=%v, resumo=%v)", err, m)
	}
}
