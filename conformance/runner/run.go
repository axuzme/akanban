package runner

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Run prepara o ambiente, executa os checks em ordem e devolve o relatório.
// O quê: orquestra Setup, filtros, timeout por check, agregação. Onde: CLI e testes.
func Run(ctx context.Context, cfg *Config, checks []Check, opt Options) *Report {
	start := time.Now()
	rep := &Report{Protocol: "akanban", Target: cfg.BaseURL, Strict: opt.Strict,
		StartedAt: start.UTC().Format(time.RFC3339), ByCap: map[string]Counts{}}
	env, err := Setup(ctx, cfg)
	if err != nil {
		rep.SetupError = err.Error()
	}
	if env == nil || env.Disc == nil || env.RW == nil {
		// Sem discovery/rw só o grupo discovery pode rodar; o resto falha pelo setup.
		return finishSetupFailure(rep, checks, opt, env, err, start)
	}
	defer func() { env.Teardown(context.WithoutCancel(ctx)) }()
	env.Stress = opt.Stress
	rep.DeclaredLevel = env.Disc.Level()
	rep.RequestedLevel = opt.Level
	if rep.RequestedLevel == 0 {
		rep.RequestedLevel = rep.DeclaredLevel
	}
	if impl, ok := env.Disc.Raw["implementation"].(map[string]any); ok {
		rep.Implementation = fmt.Sprintf("%v %v", impl["name"], impl["version"])
	}
	for _, c := range checks {
		rep.Results = append(rep.Results, runOne(ctx, env, c, opt, rep.RequestedLevel))
	}
	aggregate(rep)
	rep.DurationMS = time.Since(start).Milliseconds()
	return rep
}

// finishSetupFailure marca todos os checks como FAIL pelo erro de setup.
func finishSetupFailure(rep *Report, checks []Check, opt Options, env *Env, err error, start time.Time) *Report {
	for _, c := range checks {
		if !selected(c, opt) {
			continue
		}
		rep.Results = append(rep.Results, Result{ID: c.ID, Cap: c.Cap, Level: c.Level, Spec: c.Spec, Desc: c.Desc,
			Status: Fail, Messages: []string{fmt.Sprintf("setup falhou: %v", err)}})
	}
	aggregate(rep)
	rep.DurationMS = time.Since(start).Milliseconds()
	return rep
}

// selected aplica o filtro -only (grupo Cap ou prefixo/ID exato, sem caixa).
func selected(c Check, opt Options) bool {
	if len(opt.Only) == 0 {
		return true
	}
	for _, o := range opt.Only {
		o = strings.ToLower(strings.TrimSpace(o))
		if o == strings.ToLower(c.Cap) || strings.HasPrefix(strings.ToLower(c.ID), o) {
			return true
		}
	}
	return false
}

// skipReason decide se o check deve ser pulado antes de rodar.
func skipReason(env *Env, c Check, opt Options, requested int) (kind, why string) {
	switch {
	case !selected(c, opt):
		return SkipExcluded, "fora do filtro -only"
	case c.Stress && !opt.Stress:
		return SkipExcluded, "requer -stress"
	case opt.Level > 0 && c.Level > opt.Level:
		return SkipExcluded, fmt.Sprintf("nível do check (%d) acima do pedido (%d)", c.Level, opt.Level)
	case c.Level > env.Disc.Level():
		return SkipNotDeclared, fmt.Sprintf("nível declarado (%d) < nível do check (%d)", env.Disc.Level(), c.Level)
	}
	for _, n := range c.Needs {
		if !env.Disc.Has(n) {
			return SkipNotDeclared, fmt.Sprintf("capability %q não declarada", n)
		}
	}
	if c.Missing != "" && env.Disc.Has(c.Missing) {
		return SkipNA, fmt.Sprintf("capability %q declarada; check de ausência não se aplica", c.Missing)
	}
	if c.Cond != nil {
		if why := c.Cond(env.Disc); why != "" {
			return SkipNotDeclared, why
		}
	}
	return "", ""
}

// runOne executa um check numa goroutine com timeout e captura de trocas.
func runOne(ctx context.Context, env *Env, c Check, opt Options, requested int) Result {
	res := Result{ID: c.ID, Cap: c.Cap, Level: c.Level, Spec: c.Spec, Desc: c.Desc}
	if kind, why := skipReason(env, c, opt, requested); kind != "" {
		res.Status, res.SkipKind, res.Reason = Skip, kind, why
		return res
	}
	secs := opt.Timeout
	if secs <= 0 {
		secs = 90
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(secs)*time.Second)
	defer cancel()
	t := &T{E: env, ctx: cctx}
	for _, cl := range env.Clients() {
		cl.Hook = t.record
	}
	done := make(chan struct{})
	begin := time.Now()
	go func() { defer close(done); c.Fn(t) }()
	select {
	case <-done:
	case <-cctx.Done():
		t.Errorf("timeout/cancelado após %ds", secs)
	}
	res.DurationMS = time.Since(begin).Milliseconds()
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.failed:
		res.Status, res.Messages, res.Exchanges = Fail, t.msgs, append(res.Exchanges, t.exchange...)
	case t.skipped:
		res.Status, res.SkipKind, res.Reason = Skip, SkipRuntime, t.skipWhy
	default:
		res.Status = Pass
	}
	return res
}

// aggregate soma contagens totais e por capacidade.
func aggregate(rep *Report) {
	for _, r := range rep.Results {
		c := rep.ByCap[r.Cap]
		switch r.Status {
		case Pass:
			c.Pass++
			rep.Summary.Pass++
		case Fail:
			c.Fail++
			rep.Summary.Fail++
		default:
			c.Skip++
			rep.Summary.Skip++
		}
		rep.ByCap[r.Cap] = c
	}
}

// ExitCode: 0 sem FAIL; 1 com FAIL ou (strict) SKIP de capability não declarada/runtime
// dentro do nível pedido.
func (r *Report) ExitCode() int {
	if r.Summary.Fail > 0 || r.SetupError != "" && len(r.Results) == 0 {
		return 1
	}
	if r.Strict {
		for _, x := range r.Results {
			if x.Status == Skip && (x.SkipKind == SkipNotDeclared || x.SkipKind == SkipRuntime) && x.Level <= r.RequestedLevel {
				return 1
			}
		}
	}
	return 0
}
