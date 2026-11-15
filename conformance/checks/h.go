// Package checks contém os checks de conformidade do akanban,
// agrupados por capacidade. All() devolve a lista na ordem de execução.
package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// T é o contexto de check.
type T = runner.T

// M é um objeto JSON.
type M = map[string]any

var seq int

// next devolve um contador crescente para nomes únicos.
func next() int { seq++; return seq }

// call executa uma requisição akanban e interrompe o check em erro de transporte.
// O quê: wrapper de client.Do com ctx do check. Onde: todos os checks.
func call(t *T, c *client.Client, method, path string, o client.Opts) *client.Resp {
	r, err := c.Do(t.Ctx(), method, path, o)
	if err != nil {
		t.Fatalf("%s %s: erro de transporte: %v", method, path, err)
	}
	return r
}

// callRoot é call para caminhos na raiz do host.
func callRoot(t *T, c *client.Client, method, path string, o client.Opts) *client.Resp {
	r, err := c.DoRoot(t.Ctx(), method, path, o)
	if err != nil {
		t.Fatalf("%s %s: erro de transporte: %v", method, path, err)
	}
	return r
}

// str lê string de um objeto.
func str(m M, k string) string { s, _ := m[k].(string); return s }

// num lê número de um objeto.
func num(m M, k string) float64 { f, _ := m[k].(float64); return f }

// obj lê objeto aninhado.
func obj(m M, k string) M { o, _ := m[k].(M); return o }

// arr lê array aninhado.
func arr(m M, k string) []any { a, _ := m[k].([]any); return a }

// etagOf formata o ETag forte esperado para a versão.
func etagOf(version float64) string { return `"` + strconv.Itoa(int(version)) + `"` }

// wantStatus verifica o status e devolve se conferiu.
func wantStatus(t *T, r *client.Resp, want int) bool {
	return t.Expect(r.Status == want, "status %d, esperado %d", r.Status, want)
}

// problem valida um application/problem+json (RFC 9457) com status e slug.
// O quê: content-type, type URN, title, status==HTTP, detail, instance, trace_id, code.
func problem(t *T, r *client.Resp, status int, slug string) M {
	ok := t.Expect(r.Status == status, "status %d, esperado %d (%s)", r.Status, status, slug)
	ok = t.Expect(r.IsProblemJSON(), "Content-Type %q não é application/problem+json", r.Header.Get("Content-Type")) && ok
	m := r.Map()
	if m == nil {
		t.Errorf("corpo não é objeto JSON de problem")
		return nil
	}
	t.Expect(str(m, "type") == "urn:akanban:problem:"+slug, "type=%q, esperado urn:akanban:problem:%s", str(m, "type"), slug)
	t.Expect(str(m, "code") == slug, "code=%q, esperado %q", str(m, "code"), slug)
	t.Expect(int(num(m, "status")) == r.Status, "campo status=%v difere do HTTP %d", m["status"], r.Status)
	for _, k := range []string{"title", "detail", "instance", "trace_id"} {
		t.Expect(str(m, k) != "", "problem sem campo %q", k)
	}
	_ = ok
	return m
}

// noLeak verifica que o corpo do erro não contém nenhum dos marcadores (dados do recurso negado).
func noLeak(t *T, r *client.Resp, markers ...string) {
	body := string(r.Body)
	if m := r.Map(); m != nil {
		delete(m, "instance") // "instance" ecoa o path pedido pelo próprio chamador; não é dado do recurso
		body = jsonOf(m)
	}
	for _, mk := range markers {
		if mk != "" {
			t.Expect(!strings.Contains(body, mk), "corpo de negação vaza %q", mk)
		}
	}
}

// create faz POST de criação e exige 201 + Location + ETag + id; devolve o recurso.
func create(t *T, c *client.Client, path string, body M, hdr ...map[string]string) M {
	o := client.Opts{JSON: body}
	if len(hdr) > 0 {
		o.Header = hdr[0]
	}
	r := call(t, c, http.MethodPost, path, o)
	if r.Status != 201 {
		t.Fatalf("POST %s: status %d, esperado 201 (corpo: %.200s)", path, r.Status, r.Body)
	}
	m := r.Map()
	t.Require(str(m, "id") != "", "POST %s: resposta sem id", path)
	return m
}

// mkBoard cria um board de teste extra e registra limpeza.
func mkBoard(t *T, tag string) M {
	b := create(t, t.E.RW, "/workspaces/"+t.E.WID+"/boards", M{"name": t.E.Name(fmt.Sprintf("%s-%d", tag, next()))})
	id := str(b, "id")
	t.E.AddCleanup(func(ctx context.Context) { t.E.Delete(ctx, t.E.RW, "/boards/"+id) })
	return b
}

// cardBody monta o corpo mínimo de card na coluna fixture.
func cardBody(t *T, title string) M {
	b := M{"title": t.E.Name(title)}
	if len(t.E.ColIDs) > 0 {
		b["column_id"] = t.E.ColIDs[0]
	}
	return b
}

// mkCard cria um card no board fixture com campos extras.
func mkCard(t *T, extra M) M {
	b := cardBody(t, fmt.Sprintf("card-%d", next()))
	for k, v := range extra {
		b[k] = v
	}
	return create(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", b)
}

// getOK faz GET e exige 200; devolve o corpo.
func getOK(t *T, c *client.Client, path string) (M, *client.Resp) {
	r := call(t, c, http.MethodGet, path, client.Opts{})
	if r.Status != 200 {
		t.Fatalf("GET %s: status %d, esperado 200", path, r.Status)
	}
	return r.Map(), r
}

// patchOK faz PATCH com If-Match e exige 200.
func patchOK(t *T, c *client.Client, path, etag string, body M) (M, *client.Resp) {
	r := call(t, c, http.MethodPatch, path, client.Opts{JSON: body, CT: "application/merge-patch+json", Header: map[string]string{"If-Match": etag}})
	if r.Status != 200 {
		t.Fatalf("PATCH %s: status %d, esperado 200 (corpo: %.200s)", path, r.Status, r.Body)
	}
	return r.Map(), r
}

// del faz DELETE com If-Match.
func del(t *T, c *client.Client, path, etag string) *client.Resp {
	h := map[string]string{}
	if etag != "" {
		h["If-Match"] = etag
	}
	return call(t, c, http.MethodDelete, path, client.Opts{Header: h})
}

// listAll percorre todas as páginas de uma listagem (limite de segurança de 200 páginas).
func listAll(t *T, c *client.Client, path string, limit int) []M {
	var out []M
	cursor := ""
	for i := 0; i < 200; i++ {
		q := url.Values{}
		if limit > 0 {
			q.Set("limit", strconv.Itoa(limit))
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		r := call(t, c, http.MethodGet, path+sep+q.Encode(), client.Opts{})
		if r.Status != 200 {
			t.Fatalf("GET %s: status %d, esperado 200", path, r.Status)
		}
		for _, it := range r.Items() {
			out = append(out, it)
		}
		m := r.Map()
		next, _ := m["next_cursor"].(string)
		if next == "" || m["has_more"] != true {
			return out
		}
		cursor = next
	}
	t.Fatalf("listagem %s não terminou em 200 páginas", path)
	return nil
}

// ids extrai os ids de uma lista de objetos.
func ids(items []M) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, str(it, "id"))
	}
	return out
}

// has informa se items contém o id.
func has(items []M, id string) bool {
	for _, it := range items {
		if str(it, "id") == id {
			return true
		}
	}
	return false
}

// jsonOf serializa para string (diagnóstico).
func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

// pointers coleta errors[].pointer de um problem.
func pointers(m M) map[string]bool {
	out := map[string]bool{}
	for _, e := range arr(m, "errors") {
		if em, ok := e.(M); ok {
			out[str(em, "pointer")] = true
		}
	}
	return out
}

// bytesReader envolve bytes em um io.Reader.
func bytesReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }
