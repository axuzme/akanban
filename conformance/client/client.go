// Package client é o cliente HTTP da suíte: obtém token (client_credentials
// ou estático), executa requisições e captura um resumo de cada troca com
// segredos redigidos (para os relatórios dos FAIL).
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Exchange é o resumo (redigido) de uma requisição/resposta.
type Exchange struct {
	Method     string            `json:"method"`
	URL        string            `json:"url"`
	ReqHeader  map[string]string `json:"req_headers,omitempty"`
	ReqBody    string            `json:"req_body,omitempty"`
	Status     int               `json:"status"`
	RespHeader map[string]string `json:"resp_headers,omitempty"`
	RespBody   string            `json:"resp_body,omitempty"`
	Error      string            `json:"error,omitempty"`
}

// Resp é a resposta completa para os checks.
type Resp struct {
	Status int
	Header http.Header
	Body   []byte
}

// Opts parametriza uma requisição.
type Opts struct {
	Header  map[string]string
	JSON    any    // serializado como JSON (se não nil)
	Raw     []byte // corpo cru (tem precedência sobre JSON)
	CT      string // Content-Type (default application/json se há corpo)
	Token   string // substitui o token do cliente
	NoAuth  bool   // sem Authorization
	Form    url.Values
	Timeout time.Duration
}

// Client fala com um host akanban com a identidade de um client_id.
type Client struct {
	Name    string
	Host    string // https://host (sem path)
	BaseAPI string // /akanban/v1
	Token   string
	HTTP    *http.Client
	Hook    func(Exchange)
}

// New cria um cliente sem token.
func New(name, host, baseAPI string) *Client {
	return &Client{Name: name, Host: strings.TrimRight(host, "/"), BaseAPI: baseAPI,
		HTTP: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Do chama um caminho relativo a BaseAPI (ex.: "/boards/x").
func (c *Client) Do(ctx context.Context, method, path string, o Opts) (*Resp, error) {
	return c.do(ctx, method, c.Host+c.BaseAPI+path, o)
}

// DoRoot chama um caminho na raiz do host (ex.: "/healthz").
func (c *Client) DoRoot(ctx context.Context, method, path string, o Opts) (*Resp, error) {
	return c.do(ctx, method, c.Host+path, o)
}

// DoURL chama uma URL absoluta (ex.: token_endpoint).
func (c *Client) DoURL(ctx context.Context, method, u string, o Opts) (*Resp, error) {
	return c.do(ctx, method, u, o)
}

// do executa e registra a troca.
// O quê: monta a requisição, injeta Authorization, lê o corpo, chama o Hook.
func (c *Client) do(ctx context.Context, method, u string, o Opts) (*Resp, error) {
	body := o.Raw
	ct := o.CT
	if body == nil && o.Form != nil {
		body, ct = []byte(o.Form.Encode()), "application/x-www-form-urlencoded"
	}
	if body == nil && o.JSON != nil {
		b, err := json.Marshal(o.JSON)
		if err != nil {
			return nil, fmt.Errorf("marshal: %w", err)
		}
		body = b
	}
	if body != nil && ct == "" {
		ct = "application/json"
	}
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	tok := c.Token
	if o.Token != "" {
		tok = o.Token
	}
	if !o.NoAuth && tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	for k, v := range o.Header {
		req.Header.Set(k, v)
	}
	ex := Exchange{Method: method, URL: u, ReqHeader: redactHeaders(req.Header), ReqBody: redactBody(body)}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		ex.Error = err.Error()
		c.emit(ex)
		return nil, err
	}
	defer resp.Body.Close()
	rb, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		ex.Error = err.Error()
		c.emit(ex)
		return nil, err
	}
	ex.Status, ex.RespHeader, ex.RespBody = resp.StatusCode, redactHeaders(resp.Header), redactBody(rb)
	c.emit(ex)
	return &Resp{Status: resp.StatusCode, Header: resp.Header, Body: rb}, nil
}

// emit entrega a troca ao Hook, se houver.
func (c *Client) emit(ex Exchange) {
	if c.Hook != nil {
		c.Hook(ex)
	}
}

// FetchToken obtém access_token por client_credentials no endpoint dado.
// O quê: POST form RFC 6749 §4.4. Onde: setup da suíte.
func (c *Client) FetchToken(ctx context.Context, endpoint, id, secret, scope string) error {
	f := url.Values{"grant_type": {"client_credentials"}, "client_id": {id}, "client_secret": {secret}}
	if scope != "" {
		f.Set("scope", scope)
	}
	r, err := c.DoURL(ctx, http.MethodPost, endpoint, Opts{Form: f, NoAuth: true})
	if err != nil {
		return err
	}
	var tr struct {
		AccessToken string `json:"access_token"`
	}
	if r.Status != 200 || json.Unmarshal(r.Body, &tr) != nil || tr.AccessToken == "" {
		return fmt.Errorf("token endpoint %s: status %d sem access_token", endpoint, r.Status)
	}
	c.Token = tr.AccessToken
	return nil
}

var (
	secretKV = regexp.MustCompile(`(?i)"(client_secret|secret|access_token|refresh_token|token|password)"\s*:\s*"[^"]*"`)
	formKV   = regexp.MustCompile(`(?i)(client_secret|password)=[^&]*`)
	jwtLike  = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*\.?[A-Za-z0-9_-]*`)
	sigHex   = regexp.MustCompile(`v1=[0-9a-fA-F]{16,}`)
)

// redactBody remove segredos e trunca o corpo (4 KiB).
func redactBody(b []byte) string {
	s := string(b)
	s = secretKV.ReplaceAllString(s, `"$1":"[REDACTED]"`)
	s = formKV.ReplaceAllString(s, "$1=[REDACTED]")
	s = jwtLike.ReplaceAllString(s, "[REDACTED-JWT]")
	if len(s) > 4096 {
		s = s[:4096] + "...[truncado]"
	}
	return s
}

// redactHeaders resume cabeçalhos escondendo credenciais e assinaturas.
func redactHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for k, v := range h {
		val := strings.Join(v, ", ")
		switch strings.ToLower(k) {
		case "authorization", "cookie", "set-cookie":
			val = "[REDACTED]"
		}
		out[k] = sigHex.ReplaceAllString(val, "v1=[REDACTED]")
	}
	return out
}

// Redact expõe a redação de texto livre (mensagens de relatório).
func Redact(s string) string { return redactBody([]byte(s)) }

// Map decodifica o corpo como objeto JSON (nil se não for objeto).
func (r *Resp) Map() map[string]any {
	var m map[string]any
	if json.Unmarshal(r.Body, &m) != nil {
		return nil
	}
	return m
}

// Items devolve items[] de uma página como objetos.
func (r *Resp) Items() []map[string]any {
	m := r.Map()
	arr, _ := m["items"].([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, a := range arr {
		if o, ok := a.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

// ETag devolve o header ETag.
func (r *Resp) ETag() string { return r.Header.Get("ETag") }

// IsProblemJSON informa se Content-Type é application/problem+json.
func (r *Resp) IsProblemJSON() bool {
	return strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/problem+json")
}
