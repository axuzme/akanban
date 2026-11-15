package checks

import (
	"net/http"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// deleteWith faz DELETE com query extra (ex.: "?cascade=true") e If-Match da versão informada.
func deleteWith(t *T, path string, version float64) *client.Resp {
	return call(t, t.E.RW, http.MethodDelete, path, client.Opts{Header: map[string]string{"If-Match": etagOf(version)}})
}

// gone verifica que GET do recurso responde 404 not-found (tombstone, anti-vazamento).
func gone(t *T, path string) {
	problem(t, call(t, t.E.RW, http.MethodGet, path, client.Opts{}), 404, "not-found")
}

// alive verifica que o recurso segue legível (200).
func alive(t *T, path string) {
	r := call(t, t.E.RW, http.MethodGet, path, client.Opts{})
	t.Expect(r.Status == 200, "GET %s: status %d, esperado 200 (recurso deveria estar intacto)", path, r.Status)
}

// restrictChecks cobre DELETE de coluna e card (spec §5.9.8): column-not-empty e a POLÍTICA DO HOST has-dependents/cascade.
func restrictChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write") }
	return []runner.Check{
		needs(w(chk("AK-DEL-001", "delete", 2, "§5.9.8", "DELETE de coluna: vazia → 204; com cards → 409 column-not-empty (nada apagado); ?move_cards_to leva os cards ao FIM do destino em ordem; destino inválido → 422", func(t *T) {
			t.Fixture()
			b := mkBoard(t, "del1")
			bid := str(b, "id")
			needMutable(t, b)
			mk := func(n, cat string) M {
				return create(t, t.E.RW, "/boards/"+bid+"/columns", M{"name": t.E.Name(n), "category": cat})
			}
			empty, c1, c2 := mk("e", "todo"), mk("c1", "todo"), mk("c2", "doing")
			wantStatus(t, deleteWith(t, "/columns/"+str(empty, "id"), num(empty, "version")), 204)
			gone(t, "/columns/"+str(empty, "id"))
			k := seedCards(t, bid, str(c1, "id"), 2)
			d := seedCards(t, bid, str(c2, "id"), 2)
			path := "/columns/" + str(c1, "id")
			problem(t, deleteWith(t, path, num(c1, "version")), 409, "column-not-empty")
			alive(t, path)
			t.Expect(sameOrder(orderIDs(t, bid, str(c1, "id")), k), "cards da coluna mudaram após o 409")
			other, _ := freshBoard(t, "del1o")
			oc := ids(listAll(t, t.E.RW, "/boards/"+other+"/columns", 0))
			for _, bad := range []string{str(c1, "id"), "akconf-inexistente", oc[0]} {
				problem(t, call(t, t.E.RW, http.MethodDelete, path+"?move_cards_to="+bad, client.Opts{Header: map[string]string{"If-Match": etagOf(num(c1, "version"))}}), 422, "validation-error")
			}
			alive(t, path)
			r := call(t, t.E.RW, http.MethodDelete, path+"?move_cards_to="+str(c2, "id"), client.Opts{Header: map[string]string{"If-Match": etagOf(num(c1, "version"))}})
			wantStatus(t, r, 204)
			t.Expect(sameOrder(orderIDs(t, bid, str(c2, "id")), append(append([]string{}, d...), k...)), "cards movidos devem ir ao FIM do destino em ordem: %v (esperado %v)", orderIDs(t, bid, str(c2, "id")), append(append([]string{}, d...), k...))
			gone(t, path)
		})), "columns", "columns_mutable"),
		needs(w(chk("AK-DEL-002", "delete", 2, "§5.9.8", "Política do host (RESTRICT): DELETE de card com subcard ativo → 409 has-dependents (nada apagado); sem dependentes → 204", func(t *T) {
			t.Fixture()
			p := mkCard(t, nil)
			ch := mkCard(t, M{"parent_card_id": str(p, "id")})
			path := "/cards/" + str(p, "id")
			problem(t, deleteWith(t, path, num(p, "version")), 409, "has-dependents")
			alive(t, path)
			alive(t, "/cards/"+str(ch, "id"))
			wantStatus(t, deleteWith(t, "/cards/"+str(ch, "id"), num(ch, "version")), 204)
			g, _ := getOK(t, t.E.RW, path)
			wantStatus(t, deleteWith(t, path, num(g, "version")), 204)
		})), "subcards"),
		needs(w(chk("AK-DEL-003", "delete", 2, "§5.9.8", "Política do host (RESTRICT): DELETE de card de que outro card depende (dependencies) → 409 has-dependents; apagar o dependente libera", func(t *T) {
			t.Fixture()
			base, dep := mkCard(t, nil), mkCard(t, nil)
			edge := create(t, t.E.RW, "/cards/"+str(dep, "id")+"/dependencies", M{"depends_on_card_id": str(base, "id")})
			path := "/cards/" + str(base, "id")
			problem(t, deleteWith(t, path, num(base, "version")), 409, "has-dependents")
			alive(t, path)
			wantStatus(t, del(t, t.E.RW, "/dependencies/"+str(edge, "id"), etagOf(num(edge, "version"))), 204)
			wantStatus(t, deleteWith(t, path, num(base, "version")), 204)
		})), "dependencies"),
		needs(w(chk("AK-DEL-004", "delete", 2, "§5.9.8", "Política do host: ?cascade=true (sequência não atômica e retentável na opção A do adapter) tombstona os subcards (recursivo); o card e os descendentes dão 404; deleted nos tombstones", func(t *T) {
			t.Fixture()
			p := mkCard(t, nil)
			ch := mkCard(t, M{"parent_card_id": str(p, "id")})
			gc := mkCard(t, M{"parent_card_id": str(ch, "id")})
			free := mkCard(t, nil)
			path := "/cards/" + str(p, "id")
			problem(t, call(t, t.E.RW, http.MethodDelete, path+"?cascade=false", client.Opts{Header: map[string]string{"If-Match": etagOf(num(p, "version"))}}), 409, "has-dependents")
			r := call(t, t.E.RW, http.MethodDelete, path+"?cascade=true", client.Opts{Header: map[string]string{"If-Match": etagOf(num(p, "version"))}})
			wantStatus(t, r, 204)
			gone(t, path)
			gone(t, "/cards/"+str(ch, "id"))
			gone(t, "/cards/"+str(gc, "id"))
			alive(t, "/cards/"+str(free, "id"))
			t.Expect(!has(listAll(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", 0), str(ch, "id")), "subcard apagado em cascata ainda na listagem")
		})), "subcards"),
		needs(w(chk("AK-DEL-005", "delete", 2, "§5.9.8", "Política do host: ?cascade=true tombstona as ARESTAS de dependência, mas o card que dependia sobrevive", func(t *T) {
			t.Fixture()
			base, dep := mkCard(t, nil), mkCard(t, nil)
			create(t, t.E.RW, "/cards/"+str(dep, "id")+"/dependencies", M{"depends_on_card_id": str(base, "id")})
			path := "/cards/" + str(base, "id")
			wantStatus(t, call(t, t.E.RW, http.MethodDelete, path+"?cascade=true", client.Opts{Header: map[string]string{"If-Match": etagOf(num(base, "version"))}}), 204)
			gone(t, path)
			alive(t, "/cards/"+str(dep, "id"))
			t.Expect(len(listAll(t, t.E.RW, "/cards/"+str(dep, "id")+"/dependencies", 0)) == 0, "aresta de dependência sobreviveu ao cascade")
		})), "dependencies"),
		w(chk("AK-DEL-006", "delete", 2, "§5.9.8", "Política do host: ?cascade=true em card SEM dependentes é aceito (no-op) → 204", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			wantStatus(t, call(t, t.E.RW, http.MethodDelete, "/cards/"+str(c, "id")+"?cascade=true", client.Opts{Header: map[string]string{"If-Match": etagOf(num(c, "version"))}}), 204)
			gone(t, "/cards/"+str(c, "id"))
		})),
	}
}
