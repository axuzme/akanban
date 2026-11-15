package app

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type fk int

const (
	fString fk = iota
	fBool
	fInt
	fEnum
	fDate
	fTimestamp
	fID
	fIDList
	fAssignees
	fObject
	fRefs
	fExt
	fColor
	fURL
	fOptions
	fHex64
	fMedia
	fStrList
)

// fspec descreve um campo aceito em corpo de escrita (derivado de spec/schemas/*-create|patch.json).
type fspec struct {
	k        fk
	req      bool
	null     bool
	min, max int
	enum     []string
	reset    any // valor aplicado quando o cliente envia null (campo com default)
}

// schemaT mapeia nome de campo -> especificação.
type schemaT map[string]fspec

// roFields são campos somente leitura/mass assignment (spec/05 §5.6.4): 422 com pointer, nunca aplicados.
var roFields = map[string]bool{"id": true, "version": true, "created_at": true, "updated_at": true, "created_by": true,
	"deleted_at": true, "completed_at": true, "done_at": true, "rank": true, "implicit": true, "tenant": true,
	"tenant_id": true, "team": true, "team_id": true, "workspace_id": true, "board_id": true, "author": true,
	"card_id": true, "edited_at": true, "secret": true, "resource": true, "order_revision": true, "columns_mutable": true}

var (
	colorRe  = regexp.MustCompile(`^(#[0-9A-Fa-f]{6}|slate|gray|red|orange|amber|yellow|lime|green|teal|cyan|blue|indigo|violet|purple|pink|rose)$`)
	sysRe    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	extKeyRe = regexp.MustCompile(`^(x-[A-Za-z0-9._-]+|[a-z0-9]+(\.[a-z0-9-]+)+)$`)
	mediaRe  = regexp.MustCompile(`^[A-Za-z0-9!#$&^_.+-]+/[A-Za-z0-9!#$&^_.+-]+$`)
	hex64Re  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// validate confere um corpo contra o schema. Devolve os valores normalizados (nil = limpar) e
// TODOS os erros encontrados (não só o primeiro, spec §5.5.2).
// O quê: validação declarativa + mass assignment. Onde: create/patch de cada recurso.
func validate(sch schemaT, body map[string]any, create bool) (map[string]any, []fieldErr) {
	clean := map[string]any{}
	var errs []fieldErr
	for key, v := range body {
		sp, ok := sch[key]
		if !ok {
			d := "campo não permitido"
			if roFields[key] {
				d = "campo somente leitura"
			}
			errs = append(errs, fieldErr{"/" + key, d})
			continue
		}
		if v == nil {
			if sp.reset != nil {
				clean[key] = sp.reset
			} else if sp.null {
				clean[key] = nil
			} else if sp.req || !create {
				errs = append(errs, fieldErr{"/" + key, "não pode ser nulo"})
			}
			continue
		}
		nv, msg := checkValue(sp, v, "/"+key, &errs)
		if msg != "" {
			errs = append(errs, fieldErr{"/" + key, msg})
			continue
		}
		clean[key] = nv
	}
	if create {
		for key, sp := range sch {
			if sp.req {
				if _, ok := body[key]; !ok {
					errs = append(errs, fieldErr{"/" + key, "campo obrigatório"})
				}
			}
		}
	}
	return clean, errs
}

// checkValue valida e normaliza um valor; devolve mensagem de erro (vazia = ok).
func checkValue(sp fspec, v any, ptr string, errs *[]fieldErr) (any, string) {
	switch sp.k {
	case fString:
		s, ok := v.(string)
		if !ok {
			return nil, "deve ser string"
		}
		if n := utf8.RuneCountInString(s); n < sp.min || (sp.max > 0 && n > sp.max) {
			return nil, fmt.Sprintf("comprimento deve estar entre %d e %d", sp.min, sp.max)
		}
		return s, ""
	case fBool:
		b, ok := v.(bool)
		if !ok {
			return nil, "deve ser booleano"
		}
		return b, ""
	case fInt:
		f, ok := v.(float64)
		if !ok || f != float64(int64(f)) || int(f) < sp.min {
			return nil, fmt.Sprintf("deve ser inteiro >= %d", sp.min)
		}
		return f, ""
	case fEnum:
		s, _ := v.(string)
		for _, e := range sp.enum {
			if s == e {
				return s, ""
			}
		}
		return nil, "valor fora da enumeração: " + strings.Join(sp.enum, "|")
	case fDate, fTimestamp:
		return checkTime(v, sp.k == fDate)
	case fID:
		s, ok := v.(string)
		if !ok || !idRe.MatchString(s) {
			return nil, "id inválido"
		}
		return s, ""
	case fIDList:
		return checkIDList(v, sp.max)
	case fStrList:
		return checkStrList(v, sp.max)
	case fAssignees:
		return checkAssignees(v)
	case fObject:
		m, ok := v.(map[string]any)
		if !ok {
			return nil, "deve ser objeto"
		}
		return m, ""
	case fRefs:
		return checkRefs(v)
	case fExt:
		return checkExt(v)
	case fColor:
		s, _ := v.(string)
		if !colorRe.MatchString(s) {
			return nil, "cor inválida (token da paleta ou #RRGGBB)"
		}
		return strings.ToLower(s), ""
	case fURL:
		return checkURL(v)
	case fOptions:
		return checkOptions(v)
	case fHex64:
		s, _ := v.(string)
		if !hex64Re.MatchString(s) {
			return nil, "sha256 hex minúsculo de 64 caracteres"
		}
		return s, ""
	case fMedia:
		s, _ := v.(string)
		if !mediaRe.MatchString(s) {
			return nil, "media_type inválido"
		}
		return s, ""
	}
	return v, ""
}

// checkTime aceita data (YYYY-MM-DD, se allowDate) ou instante RFC 3339 e normaliza (instante -> UTC).
func checkTime(v any, allowDate bool) (any, string) {
	s, ok := v.(string)
	if !ok {
		return nil, "deve ser string de data/hora"
	}
	if allowDate {
		if _, err := time.Parse("2006-01-02", s); err == nil {
			return s, ""
		}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil, "formato RFC 3339 (ou YYYY-MM-DD) inválido"
	}
	return tsOut(t), ""
}

// checkIDList valida lista de ids sem duplicatas.
func checkIDList(v any, max int) (any, string) {
	l, ok := v.([]any)
	if !ok || (max > 0 && len(l) > max) {
		return nil, "deve ser lista de ids"
	}
	seen := map[string]bool{}
	for _, e := range l {
		s, ok := e.(string)
		if !ok || !idRe.MatchString(s) || seen[s] {
			return nil, "ids inválidos ou duplicados"
		}
		seen[s] = true
	}
	return l, ""
}

// checkStrList valida lista de strings (event_types, board_ids).
func checkStrList(v any, max int) (any, string) {
	l, ok := v.([]any)
	if !ok || len(l) == 0 || (max > 0 && len(l) > max) {
		return nil, "deve ser lista não vazia de strings"
	}
	for _, e := range l {
		if s, ok := e.(string); !ok || s == "" || len(s) > 200 {
			return nil, "item inválido"
		}
	}
	return l, ""
}

// checkAssignees valida [{principal_id, display_name?}] e devolve a lista de principal_id (strings).
func checkAssignees(v any) (any, string) {
	l, ok := v.([]any)
	if !ok || len(l) > 50 {
		return nil, "deve ser lista de PrincipalRef (máx. 50)"
	}
	out := []any{}
	seen := map[string]bool{}
	for _, e := range l {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, "item deve ser objeto {principal_id}"
		}
		for k := range m {
			if k != "principal_id" && k != "display_name" {
				return nil, "campo não permitido em PrincipalRef: " + k
			}
		}
		id, _ := m["principal_id"].(string)
		if !idRe.MatchString(id) || seen[id] {
			return nil, "principal_id inválido ou duplicado"
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, ""
}

// checkRefs valida external_refs: formato, 1 ref por system, máx. 16 (spec/03 §3.2).
func checkRefs(v any) (any, string) {
	l, ok := v.([]any)
	if !ok || len(l) > 16 {
		return nil, "deve ser lista de ExternalRef (máx. 16)"
	}
	seen := map[string]bool{}
	out := []any{}
	for _, e := range l {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, "item deve ser objeto"
		}
		sys, _ := m["system"].(string)
		id, _ := m["id"].(string)
		if !sysRe.MatchString(sys) || id == "" || len(id) > 256 || seen[sys] || sys == "akanban" {
			return nil, "ExternalRef inválida ou system repetido"
		}
		seen[sys] = true
		ref := map[string]any{"system": sys, "id": id}
		if u, has := m["url"]; has {
			us, _ := u.(string)
			if pu, err := url.Parse(us); err != nil || !pu.IsAbs() || pu.User != nil || (pu.Scheme != "https" && pu.Scheme != "http") {
				return nil, "url inválida"
			}
			ref["url"] = us
		}
		for k := range m {
			if k != "system" && k != "id" && k != "url" {
				return nil, "campo não permitido em ExternalRef: " + k
			}
		}
		out = append(out, ref)
	}
	return out, ""
}

// checkExt valida nomes de chave de extensions (namespace reverse-DNS ou x-).
func checkExt(v any) (any, string) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, "deve ser objeto"
	}
	for k := range m {
		if !extKeyRe.MatchString(k) {
			return nil, "chave de extensão inválida: " + k
		}
	}
	if b, _ := json.Marshal(m); len(b) > 16384 {
		return nil, "extensions acima de 16 KiB"
	}
	return m, ""
}

// checkURL exige URL https absoluta sem credenciais embutidas (anexo).
func checkURL(v any) (any, string) {
	s, _ := v.(string)
	u, err := url.Parse(s)
	if err != nil || len(s) > 2048 || !u.IsAbs() || u.Scheme != "https" || u.User != nil || u.Host == "" {
		return nil, "url https absoluta sem credenciais"
	}
	return s, ""
}

// checkOptions valida options de select/multiselect: [{id?, label, color?}].
func checkOptions(v any) (any, string) {
	l, ok := v.([]any)
	if !ok || len(l) > 200 {
		return nil, "deve ser lista de opções (máx. 200)"
	}
	out := []any{}
	for _, e := range l {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, "opção deve ser objeto"
		}
		lb, _ := m["label"].(string)
		if lb == "" || len(lb) > 100 {
			return nil, "label da opção é obrigatório (<=100)"
		}
		o := map[string]any{"label": lb}
		if id, has := m["id"]; has {
			s, _ := id.(string)
			if !idRe.MatchString(s) {
				return nil, "id de opção inválido"
			}
			o["id"] = s
		}
		if c, has := m["color"]; has {
			s, _ := c.(string)
			if !colorRe.MatchString(s) {
				return nil, "cor da opção inválida"
			}
			o["color"] = s
		}
		out = append(out, o)
	}
	return out, ""
}

// mergeKeys aplica merge por chave de primeiro nível (custom_fields/extensions): nil remove a chave.
func mergeKeys(cur any, patch map[string]any) map[string]any {
	out := map[string]any{}
	if m, ok := cur.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	for k, v := range patch {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

// parseBody decodifica o corpo JSON como objeto; vazio/malformado -> 400, não-objeto -> 422.
func (q *req) parseBody() (map[string]any, error) {
	if len(q.body) == 0 {
		return nil, errValidation(fieldErr{"", "corpo JSON obrigatório"})
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(string(q.body)))
	if err := dec.Decode(&v); err != nil {
		return nil, errBadRequest("JSON malformado.", "")
	}
	if dec.More() {
		return nil, errBadRequest("JSON malformado (conteúdo extra).", "")
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errValidation(fieldErr{"", "o corpo deve ser um objeto JSON"})
	}
	return m, nil
}

var _ = strconv.Itoa
