// Package app implementa o servidor de referência do akanban (L3).
package app

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Caps são as capabilities declaradas no discovery (spec/05 §5.12, brief "Capabilities").
type Caps struct {
	Write, Columns, ColumnsMutable, Checklists, Labels, Assignees, Principals bool
	Dates, Priority, Dependencies, Attachments, Comments, Subcards            bool
	CustomFields, Webhooks, Sync, Idempotency, ETag, ExternalRefs             bool
	WorkspacesWrite                                                           bool
	Rank                                                                      string
	RankStability                                                             string
	MovePosition, Polling                                                     bool
	CFTypes                                                                   []string
}

// AllCaps devolve o conjunto L3 completo (todas as capabilities ligadas).
func AllCaps() Caps {
	return Caps{Write: true, Columns: true, ColumnsMutable: true, Checklists: true, Labels: true,
		Assignees: true, Principals: true, Dates: true, Priority: true, Dependencies: true,
		Attachments: true, Comments: true, Subcards: true, CustomFields: true, Webhooks: true,
		Sync: true, Idempotency: true, ETag: true, ExternalRefs: true, WorkspacesWrite: true,
		Rank: "fractional-index", RankStability: "stable", MovePosition: true, Polling: true,
		CFTypes: []string{"text", "number", "date", "checkbox", "url", "select", "multiselect", "user"}}
}

// Derived informa se o servidor opera em `rank_stability=derived` (ordem densa reescrita, spec/04 §4.11).
// O quê: predicado único do modo. Onde: colocação de cards, settle da transação, feed, discovery.
func (c Caps) Derived() bool { return c.RankStability == "derived" }

// has informa se a capability pelo nome do contrato está ligada ("core" sempre).
// O quê: mapeia x-akanban-capability para o booleano. Onde: pipeline antes do handler (501).
func (c Caps) has(name string) bool {
	switch name {
	case "", "core":
		return true
	case "write":
		return c.Write
	case "columns":
		return c.Columns
	case "columns_mutable":
		return c.Columns && c.ColumnsMutable
	case "checklists":
		return c.Checklists
	case "labels":
		return c.Labels
	case "custom_fields":
		return c.CustomFields
	case "comments":
		return c.Comments
	case "attachments":
		return c.Attachments
	case "dependencies":
		return c.Dependencies
	case "principals":
		return c.Principals
	case "sync":
		return c.Sync
	case "webhooks":
		return c.Webhooks
	case "workspaces_write":
		return c.WorkspacesWrite
	}
	return false
}

// Config reúne a configuração por env (nunca contém segredo em log).
type Config struct {
	DatabaseURL, JWTSecret, BaseURL, Addr string
	AllowInsecureTargets, Seed            bool
	SeedConfigOut                         string
	AutoMigrate                           bool
	RatePerMin                            int
	TokenTTL                              time.Duration
	BackoffScale                          float64
	WorkerPoll                            time.Duration
	TombstoneDays                         int
	DescriptionMax                        int // limits.description_max (caracteres); default 100000
	Caps                                  Caps
}

// DefaultConfig devolve defaults seguros (webhook inseguro desligado, seed desligado).
func DefaultConfig() Config {
	return Config{Addr: ":8080", AutoMigrate: true, RatePerMin: 600, TokenTTL: time.Hour,
		BackoffScale: 1, WorkerPoll: 250 * time.Millisecond, TombstoneDays: 30, DescriptionMax: 100000, Caps: AllCaps(),
		BaseURL: "http://localhost:8080"}
}

// FromEnv lê a configuração do ambiente. Valores inválidos mantêm o default (nunca panic).
// O quê: parse de env. Onde: cmd/akserver.
func FromEnv() Config {
	c := DefaultConfig()
	c.DatabaseURL = os.Getenv("DATABASE_URL")
	c.JWTSecret = os.Getenv("JWT_SECRET")
	if v := os.Getenv("AKANBAN_BASE_URL"); v != "" {
		c.BaseURL = strings.TrimRight(v, "/")
	}
	if v := os.Getenv("AKANBAN_ADDR"); v != "" {
		c.Addr = v
	}
	if v := os.Getenv("AKANBAN_RANK_STABILITY"); v == "derived" || v == "stable" {
		c.Caps.RankStability = v
	}
	c.AllowInsecureTargets = envBool("AKANBAN_ALLOW_INSECURE_WEBHOOK_TARGETS", false)
	c.Seed = os.Getenv("AKANBAN_SEED") == "1"
	c.SeedConfigOut = os.Getenv("AKANBAN_SEED_CONFIG_OUT")
	c.AutoMigrate = envBool("AKANBAN_AUTO_MIGRATE", true)
	c.RatePerMin = envInt("AKANBAN_RATE_LIMIT_PER_MIN", c.RatePerMin)
	c.TokenTTL = time.Duration(envInt("AKANBAN_TOKEN_TTL_SECONDS", 3600)) * time.Second
	c.DescriptionMax = envInt("AKANBAN_DESCRIPTION_MAX", c.DescriptionMax)
	if v, err := strconv.ParseFloat(os.Getenv("AKANBAN_WEBHOOK_BACKOFF_SCALE"), 64); err == nil && v > 0 {
		c.BackoffScale = v
	}
	return c
}

// envBool lê um booleano de env com default.
func envBool(k string, def bool) bool {
	v, err := strconv.ParseBool(os.Getenv(k))
	if err != nil {
		return def
	}
	return v
}

// envInt lê um inteiro positivo de env com default.
func envInt(k string, def int) int {
	v, err := strconv.Atoi(os.Getenv(k))
	if err != nil || v <= 0 {
		return def
	}
	return v
}

// descriptionMax devolve limits.description_max efetivo (caracteres; default 100000 quando a config é zero/negativa).
// O quê: limite único do campo description de card. Onde: discovery e validação (checkCardData).
func (s *Server) descriptionMax() int {
	if s.cfg.DescriptionMax <= 0 {
		return 100000
	}
	return s.cfg.DescriptionMax
}
