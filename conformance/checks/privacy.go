package checks

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

var (
	piiKeys = map[string]bool{"email": true, "e-mail": true, "phone": true, "telefone": true, "cpf": true, "ip": true, "ip_address": true,
		"user_agent": true, "geolocation": true, "latitude": true, "longitude": true, "password": true, "password_hash": true}
	emailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
)

// scanPII percorre o JSON e acumula chaves de PII e valores com cara de e-mail.
func scanPII(v any, path string, out *[]string) {
	switch x := v.(type) {
	case M:
		for k, val := range x {
			if k == "extensions" || k == "external_refs" {
				continue // espaço livre do host/cliente
			}
			if piiKeys[strings.ToLower(k)] {
				*out = append(*out, path+"/"+k)
			}
			scanPII(val, path+"/"+k, out)
		}
	case []any:
		for i, e := range x {
			scanPII(e, path+"/"+itoa(i), out)
		}
	case string:
		if emailRe.MatchString(x) {
			*out = append(*out, path+" (valor parece e-mail)")
		}
	}
}

// tombstoneOf procura o id na listagem include_deleted.
func tombstoneOf(t *T, coll, id string) M {
	sep := "?"
	if strings.Contains(coll, "?") {
		sep = "&"
	}
	for _, it := range listAll(t, t.E.RW, coll+sep+"include_deleted=true", 0) {
		if str(it, "id") == id {
			return it
		}
	}
	return nil
}

// privacyChecks cobre LGPD/minimização (spec cap. 12).
func privacyChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write") }
	return []runner.Check{
		w(chk("AK-PRIV-001", "privacy", 2, "§5.9.4, §12.4", "DELETE de card apaga o conteúdo: o tombstone (include_deleted) só tem id/version/deleted_at, sem título/descrição", func(t *T) {
			t.Fixture()
			c := mkCard(t, M{"description": "segredo-pessoal-akconf"})
			id := str(c, "id")
			wantDel := del(t, t.E.RW, "/cards/"+id, `"1"`)
			t.Require(wantDel.Status == 204, "DELETE: status %d", wantDel.Status)
			tb := tombstoneOf(t, "/boards/"+t.E.BoardID+"/cards", id)
			t.Require(tb != nil, "tombstone não aparece com include_deleted=true")
			t.Expect(str(tb, "deleted_at") != "", "tombstone sem deleted_at")
			t.Expect(num(tb, "version") == 2, "version do tombstone = %v, esperado 2", tb["version"])
			raw := jsonOf(tb)
			t.Expect(!strings.Contains(raw, str(c, "title")) && !strings.Contains(raw, "segredo-pessoal-akconf"), "tombstone ainda carrega conteúdo: %.200s", raw)
			for _, k := range []string{"title", "description", "assignees", "custom_fields"} {
				if v, ok := tb[k]; ok {
					t.Expect(v == nil || v == "" || jsonOf(v) == "[]" || jsonOf(v) == "{}", "tombstone mantém %q=%s", k, jsonOf(v))
				}
			}
			t.Expect(!has(listAll(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", 0), id), "tombstone na listagem padrão")
		})),
		needs(w(chk("AK-PRIV-002", "privacy", 2, "§5.9.4", "DELETE de comentário apaga o corpo no tombstone", func(t *T) {
			t.Fixture()
			coll := cardColl(t, "comments")
			c := create(t, t.E.RW, coll, M{"body": "texto-pessoal-akconf"})
			t.Require(del(t, t.E.RW, "/comments/"+str(c, "id"), `"1"`).Status == 204, "DELETE falhou")
			tb := tombstoneOf(t, coll, str(c, "id"))
			t.Require(tb != nil, "tombstone ausente")
			t.Expect(!strings.Contains(jsonOf(tb), "texto-pessoal-akconf"), "tombstone mantém o corpo: %.200s", jsonOf(tb))
		})), "comments"),
		needs(w(chk("AK-PRIV-003", "privacy", 2, "§5.9.4", "DELETE de anexo apaga nome/url no tombstone", func(t *T) {
			t.Fixture()
			coll := cardColl(t, "attachments")
			a := create(t, t.E.RW, coll, M{"name": "pessoal-akconf.pdf", "media_type": "application/pdf", "url": "https://files.example.test/pessoal-akconf.pdf"})
			t.Require(del(t, t.E.RW, "/attachments/"+str(a, "id"), `"1"`).Status == 204, "DELETE falhou")
			if tb := tombstoneOf(t, coll, str(a, "id")); tb != nil {
				t.Expect(!strings.Contains(jsonOf(tb), "pessoal-akconf"), "tombstone mantém nome/url: %.200s", jsonOf(tb))
			}
		})), "attachments"),
		chk("AK-PRIV-004", "privacy", 1, "§12.1", "Respostas centrais não expõem PII (e-mail, telefone, CPF, IP, user-agent, geolocalização)", func(t *T) {
			t.Fixture()
			var found []string
			paths := []string{"/workspaces", "/workspaces/" + t.E.WID, "/boards/" + t.E.BoardID, "/boards/" + t.E.BoardID + "/cards"}
			if t.E.Disc.Has("principals") {
				paths = append(paths, "/workspaces/"+t.E.WID+"/principals")
			}
			for _, p := range paths {
				r := call(t, t.E.RW, http.MethodGet, p, client.Opts{})
				var v any
				if r.Status == 200 {
					v = r.Map()
				}
				scanPII(v, p, &found)
			}
			t.Expect(len(found) == 0, "PII/segredo exposto: %v", found)
		}),
		needs(w(chk("AK-PRIV-005", "privacy", 2, "§12.2", "Anexo é por referência: campo de binário (content/data) → 422; URL não-https (javascript:, data:, file:) → 422", func(t *T) {
			t.Fixture()
			coll := cardColl(t, "attachments")
			base := M{"name": "a.bin", "media_type": "application/octet-stream", "url": "https://files.example.test/a.bin"}
			bin := withRO(base)
			bin["content"] = "QUJDRA=="
			r := call(t, t.E.RW, http.MethodPost, coll, client.Opts{JSON: bin})
			t.Expect(r.Status == 422, "binário embutido aceito: status %d", r.Status)
			for _, u := range []string{"javascript:alert(1)", "data:text/plain;base64,QUJD", "file:///etc/passwd"} {
				b := withRO(base)
				b["url"] = u
				t.Expect(call(t, t.E.RW, http.MethodPost, coll, client.Opts{JSON: b}).Status == 422, "url %q aceita", u)
			}
			t.Expect(len(listAll(t, t.E.RW, coll, 0)) == 0, "anexo inválido foi criado")
		})), "attachments"),
		w(chk("AK-PRIV-006", "privacy", 2, "§5.9, §12.4", "Filhos de card excluído deixam de ser acessíveis (listagens de filhos → 404)", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			id := str(c, "id")
			t.Require(del(t, t.E.RW, "/cards/"+id, `"1"`).Status == 204, "DELETE falhou")
			for _, sub := range []string{"checklists", "comments", "attachments", "dependencies"} {
				if t.E.Disc.Has(sub) {
					problem(t, call(t, t.E.RW, http.MethodGet, "/cards/"+id+"/"+sub, client.Opts{}), 404, "not-found")
				}
			}
		})),
	}
}
