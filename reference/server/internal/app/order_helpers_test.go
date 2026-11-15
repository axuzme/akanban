package app_test

import (
	"encoding/json"
	"github.com/axuzme/akanban/reference/server/internal/app"
	"regexp"
	"strconv"
	"strings"
)

// ids devolve os ids dos cards de uma coluna, na ordem da listagem.
func (e *env) ids(board, col string) []string {
	var out []string
	for _, it := range e.call("rw", "GET", B+"/boards/"+board+"/cards?column_id="+col+"&limit=200", nil).must(e.t, 200).items() {
		out = append(out, it["id"].(string))
	}
	return out
}

// rev devolve o order_revision atual de uma coluna (string opaca; ADENDO 3 C2: hash sha256/16 bytes hex).
func (e *env) rev(col string) string {
	r := e.call("rw", "GET", B+"/columns/"+col, nil).must(e.t, 200)
	s, ok := r.J["order_revision"].(string)
	if !ok || !hexRev.MatchString(s) {
		e.t.Fatalf("order_revision deve ser string hex de 32 chars: %s", r.Raw)
	}
	return s
}

// hexRev reconhece o formato do order_revision do servidor de referência (16 bytes em hex).
var hexRev = regexp.MustCompile(`^[0-9a-f]{32}$`)

// move faz POST /cards/{id}/move como rw.
func (e *env) move(card string, body map[string]any, hdr ...string) *res {
	if body == nil { // corpo ausente (não o literal JSON null)
		return e.call("rw", "POST", B+"/cards/"+card+"/move", nil, hdr...)
	}
	return e.call("rw", "POST", B+"/cards/"+card+"/move", body, hdr...)
}

// titles traduz ids em títulos (para asserções legíveis).
func (e *env) titles(ids []string) string {
	var sb strings.Builder
	for _, id := range ids {
		sb.WriteString(e.call("rw", "GET", B+"/cards/"+id, nil).must(e.t, 200).str("title"))
	}
	return sb.String()
}

// feedItems lê o feed incremental a partir de um cursor e devolve os itens e o próximo cursor.
func (e *env) feedItems(cursor string) ([]map[string]any, string) {
	u := B + "/workspaces/" + e.seed.WorkspaceA + "/changes?limit=200"
	if cursor != "" {
		u += "&cursor=" + cursor
	}
	r := e.call("rw", "GET", u, nil).must(e.t, 200)
	nc, _ := r.J["next_cursor"].(string)
	return r.items(), nc
}

// feedTail devolve um cursor posicionado no fim do feed atual (drena o snapshot e o incremental).
func (e *env) feedTail() string {
	cur := ""
	for i := 0; i < 200; i++ {
		u := B + "/workspaces/" + e.seed.WorkspaceA + "/changes?limit=200"
		if cur != "" {
			u += "&cursor=" + cur
		}
		r := e.call("rw", "GET", u, nil).must(e.t, 200)
		nc, _ := r.J["next_cursor"].(string)
		if r.J["has_more"] == false {
			return nc
		}
		cur = nc
	}
	e.t.Fatal("feed não convergiu")
	return ""
}

// ptr formata um inteiro como string (cabeçalhos).
func ptr(n int) string { return strconv.Itoa(n) }

// jsonOf codifica qualquer valor (diagnóstico).
func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

// appConfig é o alias da configuração do servidor para as opções de teste.
type appConfig = app.Config
