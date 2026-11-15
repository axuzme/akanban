package checks

import "github.com/axuzme/akanban/conformance/runner"

// All devolve todos os checks na ordem de execução. O check de estresse
// (rate limit) fica por último para não consumir a cota dos demais.
func All() []runner.Check {
	var out []runner.Check
	for _, g := range [][]runner.Check{
		discoveryChecks(), coreChecks(), authzChecks(), crudChecks(), domainChecks(), etagChecks(), idemChecks(),
		pageChecks(), errorChecks(), massChecks(), rankChecks(), moveChecks(), orderChecks(), stabilityChecks(),
		columnExtChecks(), restrictChecks(), pollingChecks(), capChecks(), privacyChecks(),
		externalRefChecks(), syncChecks(), webhookChecks(), webhookChecks2(), limitChecks(),
	} {
		out = append(out, g...)
	}
	return out
}
