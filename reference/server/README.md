# Servidor de referência — akanban v0.1.0 (L3)

Implementação mínima, porém completa, do contrato `spec/openapi.yaml`: todas as capabilities
(columns, checklists, labels, assignees, custom fields, dependencies, comments, attachments, subcards,
webhooks, sync/changes, idempotência, ETag, external_refs, `rank` fractional-index, `workspaces_write`).
Go (stdlib `net/http` + pgx/v5), Postgres, migrations embutidas com `down`.

## Rodar

```bash
docker run --rm -d --name akanban-pg -e POSTGRES_PASSWORD=akanban -p 5432:5432 postgres:17-alpine
export DATABASE_URL='postgres://postgres:akanban@127.0.0.1:5432/postgres?sslmode=disable'
export JWT_SECRET="$(openssl rand -hex 32)"
export AKANBAN_BASE_URL=http://127.0.0.1:8080 AKANBAN_SEED=1 AKANBAN_SEED_CONFIG_OUT=/tmp/akanban-conf.json
go run ./cmd/akserver
```

`AKANBAN_SEED=1` cria dados `.test` e os clientes `rw`, `ro`, `other_tenant`, `no_grant`; as credenciais
(aleatórias, ou `AKANBAN_SEED_SECRET_<NOME>`) saem no `AKANBAN_SEED_CONFIG_OUT` (0600) no formato da suíte de conformidade.

| Variável | Padrão | Função |
|---|---|---|
| `DATABASE_URL`, `JWT_SECRET` | — | sem `JWT_SECRET` o serviço sobe degradado (só `/healthz`) |
| `AKANBAN_ADDR` / `AKANBAN_BASE_URL` | `:8080` / `http://localhost:8080` | escuta; `iss`/`aud` e URLs absolutas |
| `AKANBAN_ALLOW_INSECURE_WEBHOOK_TARGETS` | `false` | `true` só em dev/teste (libera loopback/HTTP no webhook) |
| `AKANBAN_RATE_LIMIT_PER_MIN` | `600` | limite por cliente (`429` + `RateLimit-*`) |
| `AKANBAN_TOKEN_TTL_SECONDS`, `AKANBAN_AUTO_MIGRATE`, `AKANBAN_WEBHOOK_BACKOFF_SCALE` | `3600`, `true`, `1` | |

Sem Postgres o processo sobe: `/healthz` 200, `/readyz` 503 e a API responde 503; reconecta sozinho
(backoff + jitter). Shutdown gracioso no SIGTERM (drena as entregas em voo).

## Conformidade

```bash
go run ./conformance/cmd/akconform -config /tmp/akanban-conf.json -level 3 -strict   # na raiz do repo
```

## Testes

```bash
PGPW=$(openssl rand -hex 8)   # senha efêmera do container descartável
docker run --rm -d --name akanban-pg-test -e POSTGRES_PASSWORD="$PGPW" -e POSTGRES_DB=akanbantest -p 55432:5432 postgres:17-alpine
export AKANBAN_TEST_DATABASE_URL="postgres://postgres:$PGPW@127.0.0.1:55432/akanbantest?sslmode=disable"
go test ./... -count=1        # sem AKANBAN_TEST_DATABASE_URL a integração FALHA (não pula)
```

Unit: `rank`, `sig` (vetores oficiais), `jwtx`. Integração (Postgres descartável por teste): CRUD/ETag/paginação,
matriz de acesso (inventário derivado do openapi, M == N), idempotência, sync, webhooks (retry, DLQ, breaker,
rotação, SSRF), 7 testes de resiliência, migrations up/down/up e a suíte de conformidade completa.

## Imagem

```bash
docker build -f reference/server/Dockerfile -t akanban-reference-server .   # contexto = raiz do repo
docker run --read-only --cap-drop=ALL --security-opt no-new-privileges ... akanban-reference-server
```

Não-root (65532), sistema de arquivos somente leitura, binário estático.

## Decisões e lacunas

- Tabela genérica `resources` (jsonb) com `seq` por workspace alocado sob lock (ordem de seq = ordem de commit).
- Feed `/changes`: ressincronização completa em ordem de `seq` até a marca d'água (ver divergências no relatório).
- Board novo nasce sem colunas; modo `columns=false` (coluna implícita) não é implementado (capability declarada `true`).
- `DELETE /labels/{id}` e demais operações seguem o `openapi.yaml`; o texto da spec cita comportamentos sem rota própria.

## Modo de estabilidade de rank

`AKANBAN_DESCRIPTION_MAX` (default 100000) define limits.description_max (422 acima). `AKANBAN_RANK_STABILITY=stable` (padrao, fractional-index) ou `derived` (ordem densa de cards reescrita 0..n-1 no
move; irmaos mudam de rank sem `version++`; emite `Akanban-Reordered-Columns`, item de feed `op:"reorder"` e evento
`column.reordered`; spec 04 §4.11, 07 §7.13). A suite roda nos dois modos.

Licença: MIT-0 (SPDX `MIT-0`), ver `LICENSE` na raiz.
