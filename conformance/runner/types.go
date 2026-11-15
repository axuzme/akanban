// Package runner executa checks de conformidade do akanban contra um
// servidor sob teste, aplicando a regra "só testa o que a discovery declara":
// declarado e falhou = FAIL; não declarado = SKIP com motivo.
package runner

import "github.com/axuzme/akanban/conformance/client"

// Status de um resultado.
const (
	Pass = "PASS"
	Fail = "FAIL"
	Skip = "SKIP"
)

// Tipos de SKIP (para o -strict).
const (
	SkipNotDeclared = "not-declared" // capability/nível não declarado
	SkipRuntime     = "runtime"      // o check decidiu pular (sem dados, não verificável)
	SkipExcluded    = "excluded"     // filtrado por -only/-level/-stress
	SkipNA          = "n/a"          // check de ausência cuja capability está declarada
)

// Check é uma verificação de conformidade.
type Check struct {
	ID      string                  // AK-<CAP>-NNN estável
	Cap     string                  // grupo do relatório (ex.: "cards")
	Level   int                     // menor nível em que o check é exigido (1..3)
	Spec    string                  // referência de seção (ex.: "§5.4.3")
	Desc    string                  // o que é verificado
	Needs   []string                // capabilities que precisam estar declaradas (todas)
	Missing string                  // capability que precisa estar NÃO declarada (checks 501)
	Cond    func(*Discovery) string // condição sobre valores declarados; devolve o motivo do SKIP ("" = aplica)
	Stress  bool                    // só roda com -stress
	Fn      func(*T)
}

// Result é o veredito de um check.
type Result struct {
	ID         string            `json:"id"`
	Cap        string            `json:"cap"`
	Level      int               `json:"level"`
	Spec       string            `json:"spec"`
	Desc       string            `json:"desc"`
	Status     string            `json:"status"`
	SkipKind   string            `json:"skip_kind,omitempty"`
	Reason     string            `json:"reason,omitempty"`
	Messages   []string          `json:"messages,omitempty"`
	DurationMS int64             `json:"duration_ms"`
	Exchanges  []client.Exchange `json:"exchanges,omitempty"`
}

// Counts agrega resultados.
type Counts struct {
	Pass int `json:"pass"`
	Fail int `json:"fail"`
	Skip int `json:"skip"`
}

// Report é o relatório completo.
type Report struct {
	Protocol       string            `json:"protocol"`
	Target         string            `json:"target"`
	Implementation string            `json:"implementation"`
	DeclaredLevel  int               `json:"declared_level"`
	RequestedLevel int               `json:"requested_level"`
	StartedAt      string            `json:"started_at"`
	DurationMS     int64             `json:"duration_ms"`
	Strict         bool              `json:"strict"`
	Summary        Counts            `json:"summary"`
	ByCap          map[string]Counts `json:"by_capability"`
	Results        []Result          `json:"results"`
	SetupError     string            `json:"setup_error,omitempty"`
}

// Options controla a execução.
type Options struct {
	Level   int      // 0 = nível declarado
	Only    []string // grupos (Cap) ou prefixos de ID; vazio = todos
	Strict  bool
	Stress  bool
	Timeout int // segundos por check (default 90)
}
