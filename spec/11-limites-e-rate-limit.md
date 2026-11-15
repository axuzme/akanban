# Capítulo 11 — Limites e rate limit

## §11.1 Limites declarados

Os limites são publicados em `limits` no discovery (§8.1). Valores default:

| Limite | Default | Efeito ao exceder |
|---|---|---|
| `page_max` | 200 | `limit` > máximo é **clampado** (sem erro); `X-Page-Limit` informa o efetivo |
| `title_max` | 500 | `422 validation-error` |
| `description_max` | 100000 | `422 validation-error` |
| `comment_max` | 20000 | `422 validation-error` |
| `checklist_item_max` | 1000 | `422 validation-error` |
| `max_subcard_depth` | 5 | `422 validation-error` |
| `max_body_bytes` | 1048576 | `413 payload-too-large` |
| `idempotency_retention_hours` | 24 | chave expirada vira nova |
| `tombstone_retention_days` | 30 (mín. 7) | cursor além → `410 cursor-expired` |
| `webhook_max_subscriptions` | 20 | `409 conflict` |
| `rate_limit.requests_per_minute` | 600 | `429 rate-limited` |

- §11.1.1 O servidor MUST aplicar os limites que declara e MUST NOT declarar valor que não aplica.
- §11.1.2 Excesso de tamanho do corpo MUST ser detectado **antes** de ler o corpo inteiro (por `Content-Length` e leitura limitada), respondendo `413`.
- §11.1.3 Limites de comprimento contam pontos de código (§1.5.4); o limite de bytes é do corpo.

## §11.2 Paginação

- §11.2.1 `limit` default 50. Acima de `page_max`: clampa e devolve `X-Page-Limit: <efetivo>`; abaixo de 1 ou não numérico: `400 validation-error`.
- §11.2.2 Decisão (leitura final do contrato): **clamp, não erro**, para que clientes configurados com `limit` grande funcionem em hosts com máximo menor.

## §11.3 Rate limit

### §11.3.1 Política

- Por `client_id`: padrão **600 req/min**, **burst 60** (balde de fichas: capacidade 60, reposição 10/s).
- Hosts MAY aplicar limites adicionais por tenant e por IP de origem (antes da autenticação, para mitigar força bruta no `token_endpoint`).
- `healthz`/`readyz` ficam fora do limite do cliente.

### §11.3.2 Cabeçalhos em TODA resposta

| Cabeçalho | Valor |
|---|---|
| `RateLimit-Limit` | Requisições permitidas por janela (ex.: `600`) |
| `RateLimit-Remaining` | Restantes na janela corrente |
| `RateLimit-Reset` | **Segundos** até a renovação |

Estes seguem o rascunho `ratelimit-headers` do IETF com a simplificação `Reset` em segundos delta.

### §11.3.3 429

- `429 rate-limited` (problem+json), com `Retry-After` (segundos) e os cabeçalhos `RateLimit-*` (`Remaining: 0`).
- O cliente MUST respeitar `Retry-After`, usando backoff exponencial com jitter nas novas tentativas.
- Requisições `429` NÃO consomem chave de idempotência (§5.7.3).

## §11.4 Proteção contra abuso

- §11.4.1 Limite de profundidade de JSON (≤ 32), de tamanho de string (por campo) e de número de elementos em arrays (≤ 1000 em `assignees`, `label_ids`; ≤ 16 em `external_refs`).
- §11.4.2 `limit` e filtros custosos (`q`) sujeitos a limite de custo; o host MAY responder `422` ou `429`.
- §11.4.3 Resposta de listagem com tamanho máximo (ex.: 10 MiB) mesmo com `limit` pequeno e itens grandes.
- §11.4.4 Timeouts de leitura/escrita no servidor (slowloris): cabeçalhos ≤ 10 s, corpo ≤ 30 s.
