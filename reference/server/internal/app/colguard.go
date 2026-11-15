package app

// colMutGuard envolve um handler de escrita de coluna: se o board tem columns_mutable=false (colunas fixas,
// spec/02 §2.4.3) a operação responde 501 capability-unsupported. Roda DEPOIS de autenticação, escopo e
// visibilidade (404 anti-enumeração vence o 501, §8.6.4).
// O quê: capability efetiva por board. Onde: POST/PATCH/DELETE/move de coluna (routes_table).
// onBoard: o {id} da rota é um board (POST /boards/{id}/columns); tomb: DELETE idempotente de tombstone.
func (s *Server) colMutGuard(onBoard, tomb bool, h handler) handler {
	return func(q *req) (*resp, error) {
		kind := "column"
		if onBoard {
			kind = "board"
		}
		r, err := q.visible(s.Pool(), kind, q.params["id"], tomb)
		if err != nil {
			return nil, err
		}
		b, err := getRow(q.ctx, s.Pool(), q.ac.Tenant, r.Board)
		if err != nil {
			return nil, err
		}
		if b != nil && b.Data["columns_mutable"] == false {
			return nil, newErr(501, "capability-unsupported", "capability 'columns_mutable' not supported by this board")
		}
		return h(q)
	}
}
