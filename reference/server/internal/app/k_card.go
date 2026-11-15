package app

import (
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const maxSubcardDepth = 5

// ----- Colunas -----

// buildColumn monta uma coluna nova no fim do board.
func buildColumn(m *mut, p *row, in map[string]any) (*row, error) {
	sc := "column:" + p.ID
	rk, err := m.place(sc, "", "", "")
	if err != nil {
		return nil, err
	}
	return &row{Kind: "column", Board: p.ID, Scope: sc, Rank: rk, Data: dataOf(in)}, nil
}

// getCol carrega uma coluna viva do board.
func (m *mut) getCol(boardID, id string) (*row, error) {
	c, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, id)
	if err != nil {
		return nil, err
	}
	if c == nil || c.Kind != "column" || c.DeletedAt != nil || c.Board != boardID {
		return nil, nil
	}
	return c, nil
}

// defaultColumn escolhe a 1ª coluna `todo` (senão a 1ª coluna) do board.
func (m *mut) defaultColumn(boardID string) (*row, error) {
	rs, err := m.loadRows(`SELECT `+rowCols+` FROM resources WHERE tenant_id=$1 AND kind='column' AND board_id=$2 AND deleted_at IS NULL
		ORDER BY (data->>'category'='todo') DESC, rank, id LIMIT 1`, m.q.ac.Tenant, boardID)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	return rs[0], nil
}

// hMoveColumn implementa POST /columns/{id}/move.
func (s *Server) hMoveColumn(q *req) (*resp, error) {
	c, err := q.visible(s.Pool(), "column", q.params["id"], false)
	if err != nil {
		return nil, err
	}
	mv, err := q.moveBody()
	if err != nil {
		return nil, err
	}
	return q.tx(func(m *mut) (*resp, error) {
		cur, err := m.lockLoad(c)
		if err != nil {
			return nil, err
		}
		if err := q.ifMatch(m.tx, cur, false); err != nil {
			return nil, err
		}
		return q.applyMove(m, cur, cur.Column, cur.Scope, mv, "updated", func(nu *row) {})
	})
}

// moveReq é o corpo normalizado de um POST .../move: no máximo UM seletor entre before, after e position.
type moveReq struct {
	before, after, column, checklist string
	pos                              int
	hasPos                           bool
}

// moveBody lê e valida o corpo de move (corpo vazio/ausente = fim): seletor único (dois => 422) e
// `position` só com a capability move_position (senão 501).
// O quê: parse do MoveRequest (spec/04 §4.6, §4.12). Onde: move de card, coluna e item.
func (q *req) moveBody() (*moveReq, error) {
	in := map[string]any{}
	if len(q.body) > 0 {
		body, err := q.parseBody()
		if err != nil {
			return nil, err
		}
		var errs []fieldErr
		if in, errs = validate(schMove, body, false); len(errs) > 0 {
			return nil, errValidation(errs...)
		}
	}
	s := func(k string) string { v, _ := in[k].(string); return v }
	mv := &moveReq{before: s("before_id"), after: s("after_id"), column: s("column_id"), checklist: s("checklist_id")}
	if f, ok := in["position"].(float64); ok {
		mv.pos, mv.hasPos = int(f), true
	}
	n := 0
	for _, set := range []bool{mv.before != "", mv.after != "", mv.hasPos} {
		if set {
			n++
		}
	}
	if n > 1 {
		return nil, vErr("", "informe no máximo um entre before_id, after_id e position")
	}
	if mv.hasPos && !q.s.cfg.Caps.MovePosition {
		return nil, newErr(501, "capability-unsupported", "capability 'move_position' not supported")
	}
	return mv, nil
}

// lockLoad trava o workspace, relê a linha e confere que segue viva e gravável.
func (m *mut) lockLoad(r *row) (*row, error) {
	if err := m.lockWS(r.WS); err != nil {
		return nil, err
	}
	cur, err := m.reload(r)
	if err != nil || cur.DeletedAt != nil {
		return nil, errNotFound()
	}
	if err := m.assertWritable(cur.Board); err != nil {
		return nil, err
	}
	return cur, nil
}

// applyMove calcula o rank no escopo (placeCard: fractional-index ou denso), atualiza a linha (version++) e rebalanceia se preciso.
// mod ajusta campos adicionais (coluna, pai) antes do update. Responde 200 com a linha nova.
func (q *req) applyMove(m *mut, cur *row, col, scope string, mv *moveReq, verb string, mod func(nu *row)) (*resp, error) {
	var rk string
	var err error
	if cur.Kind == "card" {
		m.moveOp = true
		m.touch(cur.Column)
		m.touch(col)
		rk, err = m.placeCard(col, scope, cur.ID, mv)
	} else {
		rk, err = m.placeAt(scope, cur.ID, mv)
	}
	if err != nil {
		return nil, err
	}
	cur, err = m.reload(cur)
	if err != nil {
		return nil, err
	}
	nu := cur.clone()
	nu.Rank, nu.Scope, nu.Column = rk, scope, col
	mod(nu)
	changed := mergeChanged(diffData(cur.Data, nu.Data), []string{"rank"})
	if cur.Column != nu.Column {
		changed = mergeChanged(changed, []string{"column_id"})
	}
	if cur.Parent != nu.Parent {
		changed = mergeChanged(changed, []string{"parent_card_id"})
	}
	if err := m.update(cur, nu, changed, verb); err != nil {
		return nil, err
	}
	if err := m.maybeRebalance(nu); err != nil {
		return nil, err
	}
	fin, err := m.reload(nu)
	if err != nil {
		return nil, err
	}
	return entityResp(http.StatusOK, q.repr1(m.tx, fin), fin.Version, ""), nil
}

// delColumn exclui a coluna; com cards exige ?move_cards_to=<coluna do mesmo board> (409 column-not-empty).
func delColumn(m *mut, c *row) error {
	cards, err := m.loadRows(`SELECT `+rowCols+` FROM resources WHERE tenant_id=$1 AND kind='card' AND column_id=$2 AND deleted_at IS NULL ORDER BY rank,id`,
		m.q.ac.Tenant, c.ID)
	if err != nil {
		return err
	}
	if len(cards) > 0 {
		dst := m.q.r.URL.Query().Get("move_cards_to")
		if dst == "" {
			return newErr(409, "column-not-empty", "A coluna possui cards; mova-os antes ou informe ?move_cards_to=<column_id>.")
		}
		if err := m.moveCardsTo(c, cards, dst); err != nil {
			return err
		}
	}
	return m.tombstone(c)
}

// moveCardsTo move os cards de c para a coluna dst (mesmo board, diferente), anexando ao fim.
func (m *mut) moveCardsTo(c *row, cards []*row, dstID string) error {
	dst, err := m.getCol(c.Board, dstID)
	if err != nil {
		return err
	}
	if dst == nil || dst.ID == c.ID {
		return errValidation(fieldErr{"?move_cards_to", "coluna de destino inválida"})
	}
	for _, cd := range cards {
		cur, err := m.reload(cd)
		if err != nil {
			return err
		}
		sc := cardScope(cur.Board, dst.ID)
		rk, err := m.placeCard(dst.ID, sc, cur.ID, &moveReq{})
		if err != nil {
			return err
		}
		if cur, err = m.reload(cur); err != nil {
			return err
		}
		nu := cur.clone()
		nu.Column, nu.Scope, nu.Rank = dst.ID, sc, rk
		completion(nu, dst, m.now)
		if err := m.update(cur, nu, mergeChanged(diffData(cur.Data, nu.Data), []string{"column_id", "rank"}), "moved"); err != nil {
			return err
		}
	}
	return nil
}

// ----- Cards -----

// cardScope é o escopo de ordenação de cards: (board, coluna). Listagens por pai são VISTAS (spec/04 §4.14).
func cardScope(board, col string) string { return "card:" + board + ":" + col }

// completion deriva completed_at da categoria da coluna (set ao entrar em done; limpa ao sair).
func completion(nu *row, col *row, now time.Time) {
	if col.Data["category"] == "done" {
		if _, ok := nu.Data["completed_at"]; !ok {
			nu.Data["completed_at"] = tsOut(now)
		}
		return
	}
	delete(nu.Data, "completed_at")
}

// hListCards lista os cards do board com filtros (spec/05 §5.11).
func (s *Server) hListCards(q *req) (*resp, error) {
	b, err := q.visible(s.Pool(), "board", q.params["id"], false)
	if err != nil {
		return nil, err
	}
	inc, err := q.incDeleted()
	if err != nil {
		return nil, err
	}
	qs := q.r.URL.Query()
	o := listOpts{kind: "card", mode: "board", key: b.ID, order: "rank", includeDeleted: inc,
		col: qs.Get("column_id"), assignee: qs.Get("assignee"), label: qs.Get("label_id"),
		parentCard: qs.Get("parent_card_id"), text: qs.Get("q")}
	if len(o.text) > 200 {
		return nil, errBadRequest("q excede 200 caracteres.", "?q")
	}
	if o.since, err = q.sinceParam(); err != nil {
		return nil, err
	}
	if o, err = q.extRefFilter(o); err != nil {
		return nil, err
	}
	return q.paginate(o)
}

// buildCard valida referências e monta o card (coluna padrão, pai, labels, assignees, custom fields, datas).
func buildCard(m *mut, b *row, in map[string]any) (*row, error) {
	colID, _ := in["column_id"].(string)
	var col *row
	var err error
	if colID != "" {
		if col, err = m.getCol(b.ID, colID); err != nil {
			return nil, err
		}
		if col == nil {
			return nil, vErr("/column_id", "coluna inexistente neste board")
		}
	} else if col, err = m.defaultColumn(b.ID); err != nil {
		return nil, err
	}
	if col == nil {
		return nil, vErr("/column_id", "o board não possui colunas; crie uma coluna primeiro")
	}
	parent, _ := in["parent_card_id"].(string)
	r := &row{Kind: "card", Board: b.ID, Column: col.ID, Parent: parent, CreatedBy: m.q.ac.Principal,
		Data: dataOf(in, "column_id", "parent_card_id")}
	def(r.Data, "all_day", false)
	if err := m.checkParent(r, parent, ""); err != nil {
		return nil, err
	}
	if err := m.checkCardData(r); err != nil {
		return nil, err
	}
	completion(r, col, m.now)
	r.Scope = cardScope(b.ID, col.ID)
	if r.Rank, err = m.placeCard(col.ID, r.Scope, "", &moveReq{}); err != nil {
		return nil, err
	}
	return r, nil
}

// checkParent valida parent_card_id: mesmo board, vivo, sem ciclo, profundidade <= maxSubcardDepth.
func (m *mut) checkParent(r *row, parent, self string) error {
	if parent == "" {
		return nil
	}
	if !m.q.s.cfg.Caps.Subcards {
		return newErr(501, "capability-unsupported", "subcards não suportado.")
	}
	depth := 0
	for cur := parent; cur != ""; depth++ {
		if cur == self || depth >= maxSubcardDepth {
			return vErr("/parent_card_id", "ciclo ou profundidade acima do limite")
		}
		c, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, cur)
		if err != nil {
			return err
		}
		if c == nil || c.Kind != "card" || c.DeletedAt != nil || c.Board != r.Board {
			return vErr("/parent_card_id", "card pai inexistente neste board")
		}
		cur = c.Parent
	}
	return nil
}

// checkCardData valida labels, assignees, custom fields e coerência de datas/all_day do card.
func (m *mut) checkCardData(r *row) error {
	var errs []fieldErr
	errs = append(errs, checkDates(r.Data)...)
	if d, _ := r.Data["description"].(string); utf8.RuneCountInString(d) > m.q.s.descriptionMax() {
		errs = append(errs, fieldErr{"/description", fmt.Sprintf("comprimento deve ser no máximo %d (limits.description_max)", m.q.s.descriptionMax())})
	}
	for i, l := range asList(r.Data["label_ids"]) {
		id, _ := l.(string)
		lb, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, id)
		if err != nil {
			return err
		}
		if lb == nil || lb.Kind != "label" || lb.DeletedAt != nil || lb.Board != r.Board {
			errs = append(errs, fieldErr{fmt.Sprintf("/label_ids/%d", i), "label inexistente neste board"})
		}
	}
	for i, a := range asList(r.Data["assignees"]) {
		if err := m.checkPrincipal(m.ws, a, fmt.Sprintf("/assignees/%d", i)); err != nil {
			errs = append(errs, err.(*apiErr).Errors...)
		}
	}
	cfe, err := m.checkCustomFields(r)
	if err != nil {
		return err
	}
	if errs = append(errs, cfe...); len(errs) > 0 {
		return errValidation(errs...)
	}
	return nil
}

// checkDates exige data pura quando all_day=true e instante quando false.
func checkDates(d map[string]any) []fieldErr {
	allDay, _ := d["all_day"].(bool)
	var errs []fieldErr
	for _, k := range []string{"start_at", "due_at"} {
		v, ok := d[k].(string)
		if !ok {
			continue
		}
		isDate := len(v) == 10 && !strings.Contains(v, "T")
		if allDay != isDate {
			msg := "all_day=false exige instante RFC 3339"
			if allDay {
				msg = "all_day=true exige data YYYY-MM-DD"
			}
			errs = append(errs, fieldErr{"/" + k, msg})
		}
	}
	return errs
}

// checkCustomFields valida cada valor contra a definição do campo no board (tipo/opção/usuário).
func (m *mut) checkCustomFields(r *row) ([]fieldErr, error) {
	cf, _ := r.Data["custom_fields"].(map[string]any)
	var errs []fieldErr
	for id, v := range cf {
		ptr := "/custom_fields/" + id
		def, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, id)
		if err != nil {
			return nil, err
		}
		if def == nil || def.Kind != "custom_field" || def.DeletedAt != nil || def.Board != r.Board {
			errs = append(errs, fieldErr{ptr, "campo personalizado inexistente neste board"})
			continue
		}
		if msg := m.cfValue(def, m.ws, v); msg != "" {
			errs = append(errs, fieldErr{ptr, msg})
		}
	}
	return errs, nil
}

// cfValue confere tipo do valor; devolve mensagem de erro ou "".
func (m *mut) cfValue(def *row, ws string, v any) string {
	typ, _ := def.Data["type"].(string)
	switch typ {
	case "text":
		if s, ok := v.(string); !ok || len(s) > 5000 {
			return "text: string de até 5000"
		}
	case "number":
		if _, ok := v.(float64); !ok {
			return "number: número"
		}
	case "checkbox":
		if _, ok := v.(bool); !ok {
			return "checkbox: booleano"
		}
	case "date":
		if _, msg := checkTime(v, true); msg != "" {
			return "date: " + msg
		}
	case "url":
		if _, msg := checkURLAny(v); msg != "" {
			return "url: " + msg
		}
	case "select":
		if !optionIn(def, v) {
			return "select: id de opção desconhecido"
		}
	case "multiselect":
		return multiOK(def, v)
	case "user":
		if err := m.checkPrincipal(ws, v, ""); err != nil {
			return "user: principal desconhecido"
		}
		if _, ok := v.(string); !ok {
			return "user: principal_id"
		}
	}
	return ""
}

// multiOK valida multiselect: lista sem repetição de ids de opção conhecidos.
func multiOK(def *row, v any) string {
	l, ok := v.([]any)
	if !ok {
		return "multiselect: lista de ids de opção"
	}
	seen := map[string]bool{}
	for _, e := range l {
		s, _ := e.(string)
		if !optionIn(def, e) || seen[s] {
			return "multiselect: opção desconhecida ou repetida"
		}
		seen[s] = true
	}
	return ""
}

// optionIn informa se v é o id de uma opção da definição.
func optionIn(def *row, v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	for _, o := range asList(def.Data["options"]) {
		if om, _ := o.(map[string]any); om["id"] == s {
			return true
		}
	}
	return false
}

// checkURLAny valida URL absoluta http(s) sem userinfo (valor de custom field url).
func checkURLAny(v any) (any, string) {
	s, _ := v.(string)
	if strings.HasPrefix(s, "https://") {
		return checkURL(v)
	}
	if strings.HasPrefix(s, "http://") {
		return checkURL("https://" + s[len("http://"):])
	}
	return nil, "url http(s) absoluta"
}
