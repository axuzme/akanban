package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/webhookrx"
)

// ClientCfg são as credenciais client_credentials de um cliente de teste.
type ClientCfg struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// Config é o conf.json da suíte.
type Config struct {
	BaseURL         string               `json:"base_url"`
	TokenEndpoint   string               `json:"token_endpoint"`
	Clients         map[string]ClientCfg `json:"clients"`
	StaticTokens    map[string]string    `json:"static_tokens"`
	WebhookReceiver struct {
		Listen    string `json:"listen"`
		PublicURL string `json:"public_url"`
	} `json:"webhook_receiver"`
	WorkspaceID          string `json:"workspace_id"`
	ReadBoardID          string `json:"read_board_id"`
	ExpiredToken         string `json:"expired_token"`
	ExpiredChangesCursor string `json:"expired_changes_cursor"`
}

// LoadConfig lê e valida um conf.json.
// O quê: parse estrito. Onde: CLI.
func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	if c.BaseURL == "" {
		return nil, fmt.Errorf("config: base_url é obrigatório")
	}
	return &c, nil
}

// Discovery é o documento /.well-known/akanban.
type Discovery struct {
	Raw map[string]any
}

// Level devolve o nível declarado (0 se ausente).
func (d *Discovery) Level() int { return int(Num(d.Raw["level"])) }

// BasePath devolve base_path (default /akanban/v1).
func (d *Discovery) BasePath() string {
	if s, _ := d.Raw["base_path"].(string); s != "" {
		return s
	}
	return "/akanban/v1"
}

// Caps devolve o objeto capabilities.
func (d *Discovery) Caps() map[string]any {
	m, _ := d.Raw["capabilities"].(map[string]any)
	return m
}

// Has informa se a capability está declarada como ativa.
// O quê: bool true, objeto (custom_fields) ou rank diferente de "none".
func (d *Discovery) Has(name string) bool {
	switch v := d.Caps()[name].(type) {
	case bool:
		return v
	case map[string]any:
		return true
	case string:
		return v != "" && v != "none"
	}
	return false
}

// Str devolve o valor string de uma capability (def se ausente ou não string).
// O quê: lê capabilities[name] como string. Onde: checks de rank_stability/rank.
func (d *Discovery) Str(name, def string) string {
	if s, ok := d.Caps()[name].(string); ok && s != "" {
		return s
	}
	return def
}

// Limit devolve limits[name] ou def.
func (d *Discovery) Limit(name string, def int) int {
	l, _ := d.Raw["limits"].(map[string]any)
	if n, ok := l[name].(float64); ok {
		return int(n)
	}
	return def
}

// Num converte um valor JSON numérico em float64 (0 se não numérico).
func Num(v any) float64 {
	f, _ := v.(float64)
	return f
}

// Env é o ambiente compartilhado pelos checks.
type Env struct {
	Cfg       *Config
	Disc      *Discovery
	Host      string
	Anon      *client.Client // sem token
	RW, RO    *client.Client
	Other, NG *client.Client // outro tenant; sem grant
	Recv      *webhookrx.Receiver
	Stress    bool
	Tag       string // sufixo único da execução

	WID       string // workspace de teste
	BoardID   string // board fixture (akconf-)
	ColIDs    []string
	FixErr    error
	cleanups  []func(context.Context)
	allClient []*client.Client
}

// Name devolve um nome de recurso de teste com prefixo akconf-.
func (e *Env) Name(s string) string { return "akconf-" + e.Tag + "-" + s }

// AddCleanup registra limpeza best-effort (executa em ordem reversa).
func (e *Env) AddCleanup(f func(context.Context)) { e.cleanups = append(e.cleanups, f) }

// Clients lista os clientes não nulos (para instalar o Hook de captura).
func (e *Env) Clients() []*client.Client { return e.allClient }

// Teardown executa as limpezas e fecha o receptor.
func (e *Env) Teardown(ctx context.Context) {
	for i := len(e.cleanups) - 1; i >= 0; i-- {
		e.cleanups[i](ctx)
	}
	if e.Recv != nil {
		e.Recv.Close()
	}
}

// Setup descobre o servidor, autentica os clientes e cria a fixture.
// O quê: prepara tudo o que os checks assumem. Onde: início de Run.
func Setup(ctx context.Context, cfg *Config) (*Env, error) {
	e := &Env{Cfg: cfg, Host: strings.TrimRight(cfg.BaseURL, "/"), Tag: fmt.Sprintf("%x", time.Now().UnixNano()&0xffffffff)}
	e.Anon = client.New("anon", e.Host, "/akanban/v1")
	r, err := e.Anon.DoRoot(ctx, http.MethodGet, "/.well-known/akanban", client.Opts{NoAuth: true})
	if err != nil {
		return e, fmt.Errorf("discovery inacessível: %w", err)
	}
	e.Disc = &Discovery{Raw: r.Map()}
	if r.Status != 200 || e.Disc.Raw == nil {
		return e, fmt.Errorf("discovery: status %d / corpo não é objeto JSON", r.Status)
	}
	e.Anon.BaseAPI = e.Disc.BasePath()
	e.allClient = append(e.allClient, e.Anon)
	if e.RW, err = e.login(ctx, "rw", "board:read board:write"); err != nil {
		return e, err
	}
	e.RO, _ = e.login(ctx, "ro", "board:read")                          // opcional: checks dependentes pulam
	e.Other, _ = e.login(ctx, "other_tenant", "board:read board:write") // opcional
	e.NG, _ = e.login(ctx, "no_grant", "board:read board:write")        // opcional
	if w := cfg.WebhookReceiver.Listen; w != "" && e.Disc.Has("webhooks") {
		if e.Recv, err = webhookrx.New(w, cfg.WebhookReceiver.PublicURL); err != nil {
			return e, fmt.Errorf("receptor de webhook: %w", err)
		}
	}
	e.FixErr = e.buildFixture(ctx)
	return e, nil
}

// login cria um cliente autenticado (token estático ou client_credentials).
func (e *Env) login(ctx context.Context, name, scope string) (*client.Client, error) {
	c := client.New(name, e.Host, e.Disc.BasePath())
	if tok := e.Cfg.StaticTokens[name]; tok != "" {
		c.Token = tok
	} else if cc, ok := e.Cfg.Clients[name]; ok {
		ep := e.Cfg.TokenEndpoint
		if ep == "" {
			ep, _ = e.Disc.Raw["token_endpoint"].(string)
		}
		if ep == "" {
			return nil, fmt.Errorf("cliente %s: sem token_endpoint", name)
		}
		if err := c.FetchToken(ctx, ep, cc.ClientID, cc.ClientSecret, scope); err != nil {
			return nil, fmt.Errorf("cliente %s: %w", name, err)
		}
	} else {
		return nil, fmt.Errorf("cliente %s não configurado", name)
	}
	e.allClient = append(e.allClient, c)
	return c, nil
}

// buildFixture resolve o workspace e cria o board de teste (ou usa read_board_id em L1).
func (e *Env) buildFixture(ctx context.Context) error {
	e.WID = e.Cfg.WorkspaceID
	if e.WID == "" {
		r, err := e.RW.Do(ctx, http.MethodGet, "/workspaces", client.Opts{})
		if err != nil || r.Status != 200 || len(r.Items()) == 0 {
			return fmt.Errorf("GET /workspaces não devolveu workspace utilizável")
		}
		e.WID, _ = r.Items()[0]["id"].(string)
	}
	if !e.Disc.Has("write") {
		return e.readFixture(ctx)
	}
	r, err := e.RW.Do(ctx, http.MethodPost, "/workspaces/"+e.WID+"/boards", client.Opts{JSON: map[string]any{"name": e.Name("fixture")}})
	if err != nil || r.Status != 201 {
		return fmt.Errorf("criar board fixture falhou (status %v, err %v)", statusOf(r), err)
	}
	e.BoardID, _ = r.Map()["id"].(string)
	e.AddCleanup(func(c context.Context) { e.Delete(c, e.RW, "/boards/"+e.BoardID) })
	return e.fixtureColumns(ctx)
}

// statusOf devolve o status de r ou -1.
func statusOf(r *client.Resp) int {
	if r == nil {
		return -1
	}
	return r.Status
}

// fixtureColumns cria 3 colunas (se mutáveis) ou usa as existentes/implícita.
func (e *Env) fixtureColumns(ctx context.Context) error {
	if e.Disc.Has("columns") && e.Disc.Has("columns_mutable") {
		for _, cat := range []string{"todo", "doing", "done"} {
			r, err := e.RW.Do(ctx, http.MethodPost, "/boards/"+e.BoardID+"/columns", client.Opts{JSON: map[string]any{"name": e.Name(cat), "category": cat}})
			if err != nil || r.Status != 201 {
				return fmt.Errorf("criar coluna fixture falhou (status %v, err %v)", statusOf(r), err)
			}
			id, _ := r.Map()["id"].(string)
			e.ColIDs = append(e.ColIDs, id)
		}
		return nil
	}
	r, err := e.RW.Do(ctx, http.MethodGet, "/boards/"+e.BoardID+"/columns", client.Opts{})
	if err != nil || r.Status != 200 {
		return fmt.Errorf("listar colunas fixture falhou (status %v, err %v)", statusOf(r), err)
	}
	for _, c := range r.Items() {
		id, _ := c["id"].(string)
		e.ColIDs = append(e.ColIDs, id)
	}
	if len(e.ColIDs) == 0 {
		return fmt.Errorf("board sem coluna alguma (nem implícita)")
	}
	return nil
}

// readFixture (L1) usa read_board_id ou o primeiro board do workspace.
func (e *Env) readFixture(ctx context.Context) error {
	e.BoardID = e.Cfg.ReadBoardID
	if e.BoardID == "" {
		r, err := e.RW.Do(ctx, http.MethodGet, "/workspaces/"+e.WID+"/boards", client.Opts{})
		if err != nil || r.Status != 200 || len(r.Items()) == 0 {
			return fmt.Errorf("L1 sem board legível (configure read_board_id)")
		}
		e.BoardID, _ = r.Items()[0]["id"].(string)
	}
	return nil
}

// Delete remove um recurso lendo o ETag atual (best-effort, erros só descartados na limpeza).
// O quê: GET + DELETE If-Match. Onde: cleanups.
func (e *Env) Delete(ctx context.Context, c *client.Client, path string) {
	g, err := c.Do(ctx, http.MethodGet, path, client.Opts{})
	if err != nil || g.Status != 200 {
		return
	}
	_, _ = c.Do(ctx, http.MethodDelete, path, client.Opts{Header: map[string]string{"If-Match": g.ETag()}})
}
