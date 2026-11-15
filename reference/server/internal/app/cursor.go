package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
)

// cursorData é o conteúdo do cursor opaco (assinado e amarrado a rota, tenant e filtros).
type cursorData struct {
	Route  string `json:"r"`
	Tenant string `json:"t"`
	Filter string `json:"f"`
	K1     string `json:"a,omitempty"`
	K2     string `json:"b,omitempty"`
	ID     string `json:"i,omitempty"`
	Mode   string `json:"m,omitempty"`
	N1     int64  `json:"n,omitempty"`
	N2     int64  `json:"o,omitempty"`
	N3     int64  `json:"p,omitempty"`
	WM     int64  `json:"w,omitempty"`
}

// cursorKey deriva a chave HMAC dos cursores a partir do segredo do servidor.
func (s *Server) cursorKey() []byte {
	h := sha256.Sum256([]byte("akanban-cursor:" + s.cfg.JWTSecret))
	return h[:]
}

// encodeCursor serializa e assina o cursor: base64url(json).base64url(hmac).
func (s *Server) encodeCursor(c cursorData) string {
	b, _ := json.Marshal(c)
	p := base64.RawURLEncoding.EncodeToString(b)
	m := hmac.New(sha256.New, s.cursorKey())
	m.Write([]byte(p))
	return p + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// decodeCursor valida assinatura, rota, tenant e filtros; qualquer divergência é invalid-cursor.
// O quê: verifica o cursor opaco. Onde: toda listagem paginada (spec/05 §5.3.2).
func (s *Server) decodeCursor(raw, route, tenant, filter string) (*cursorData, *apiErr) {
	bad := newErr(400, "invalid-cursor", "Cursor inválido.")
	p, sg, ok := strings.Cut(raw, ".")
	if !ok {
		return nil, bad
	}
	want := hmac.New(sha256.New, s.cursorKey())
	want.Write([]byte(p))
	got, err := base64.RawURLEncoding.DecodeString(sg)
	if err != nil || !hmac.Equal(got, want.Sum(nil)) {
		return nil, bad
	}
	b, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return nil, bad
	}
	var c cursorData
	if json.Unmarshal(b, &c) != nil || c.Route != route || c.Tenant != tenant || c.Filter != filter {
		return nil, bad
	}
	return &c, nil
}

// filterHash resume os parâmetros de query que definem o conjunto (exclui limit e cursor).
func filterHash(q url.Values) string {
	var keys []string
	for k := range q {
		if k != "limit" && k != "cursor" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k + "=" + strings.Join(q[k], ",") + "&"))
	}
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:9])
}
