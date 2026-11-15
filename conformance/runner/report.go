package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// WriteJSON grava o relatório em JSON indentado.
func (r *Report) WriteJSON(path string) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// Markdown renderiza o relatório por capacidade.
// O quê: tabela por grupo + detalhes dos FAIL (trocas já redigidas). Onde: -md.
func (r *Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Relatório de conformidade — akanban\n\n")
	fmt.Fprintf(&b, "- Alvo: `%s` (%s)\n- Nível declarado: L%d; pedido: L%d%s\n- Início: %s; duração: %d ms\n",
		r.Target, r.Implementation, r.DeclaredLevel, r.RequestedLevel, map[bool]string{true: " (strict)"}[r.Strict], r.StartedAt, r.DurationMS)
	fmt.Fprintf(&b, "- **PASS %d · FAIL %d · SKIP %d**\n", r.Summary.Pass, r.Summary.Fail, r.Summary.Skip)
	if r.SetupError != "" {
		fmt.Fprintf(&b, "- Erro de setup: %s\n", r.SetupError)
	}
	caps := make([]string, 0, len(r.ByCap))
	for k := range r.ByCap {
		caps = append(caps, k)
	}
	sort.Strings(caps)
	b.WriteString("\n## Resumo por capacidade\n\n| Capacidade | PASS | FAIL | SKIP |\n|---|---|---|---|\n")
	for _, k := range caps {
		c := r.ByCap[k]
		fmt.Fprintf(&b, "| %s | %d | %d | %d |\n", k, c.Pass, c.Fail, c.Skip)
	}
	for _, k := range caps {
		fmt.Fprintf(&b, "\n## %s\n\n| ID | Status | Spec | Descrição | ms | Motivo |\n|---|---|---|---|---|---|\n", k)
		for _, x := range r.Results {
			if x.Cap == k {
				fmt.Fprintf(&b, "| %s | %s | %s | %s | %d | %s |\n", x.ID, x.Status, x.Spec, esc(x.Desc), x.DurationMS, esc(x.Reason))
			}
		}
	}
	b.WriteString(r.failureDetails())
	return b.String()
}

// failureDetails lista mensagens e trocas dos FAIL.
func (r *Report) failureDetails() string {
	var b strings.Builder
	first := true
	for _, x := range r.Results {
		if x.Status != Fail {
			continue
		}
		if first {
			b.WriteString("\n# Detalhes dos FAIL\n")
			first = false
		}
		fmt.Fprintf(&b, "\n### %s — %s\n\n", x.ID, x.Desc)
		for _, m := range x.Messages {
			fmt.Fprintf(&b, "- %s\n", m)
		}
		for _, e := range x.Exchanges {
			fmt.Fprintf(&b, "\n```\n%s %s -> %d\n", e.Method, e.URL, e.Status)
			if e.ReqBody != "" {
				fmt.Fprintf(&b, "> %s\n", e.ReqBody)
			}
			if e.RespBody != "" {
				fmt.Fprintf(&b, "< %s\n", e.RespBody)
			}
			b.WriteString("```\n")
		}
	}
	return b.String()
}

// esc escapa pipes e quebras de linha para células de tabela.
func esc(s string) string {
	return strings.NewReplacer("|", "\\|", "\n", " ").Replace(s)
}

// WriteMarkdown grava Markdown() em path.
func (r *Report) WriteMarkdown(path string) error {
	return os.WriteFile(path, []byte(r.Markdown()), 0o644)
}
