# Capítulo 8 — Capacidades (discovery)

## §8.1 Documento de descoberta

`GET /.well-known/akanban` na **raiz do host**, **sem autenticação**, `Content-Type: application/json`, `Cache-Control: public, max-age=300` (o único documento cacheável publicamente).

```json
{
  "protocol": "akanban",
  "versions": ["0.1.0"],
  "implementation": { "name": "akanban-reference", "version": "0.1.0" },
  "base_path": "/akanban/v1",
  "token_endpoint": "https://host.example.test/oauth/token",
  "auth": ["oauth2_client_credentials"],
  "level": 3,
  "capabilities": {
    "workspaces_write": false, "columns": true, "columns_mutable": true, "checklists": true,
    "labels": true, "assignees": true, "principals": true, "dates": true, "priority": true,
    "dependencies": true, "attachments": true, "comments": true, "subcards": true,
    "custom_fields": { "types": ["text","number","date","checkbox","url","select","multiselect","user"] },
    "webhooks": true, "sync": true, "idempotency": true, "etag": true,
    "rank": "fractional-index", "rank_stability": "stable", "move_position": true,
    "polling": true, "external_refs": true, "write": true
  },
  "limits": { "page_max": 200, "title_max": 500, "description_max": 100000, "comment_max": 20000,
    "checklist_item_max": 1000, "max_subcard_depth": 5, "max_body_bytes": 1048576,
    "idempotency_retention_hours": 24, "tombstone_retention_days": 30,
    "webhook_max_subscriptions": 20, "rate_limit": { "requests_per_minute": 600 } },
  "event_types": ["akanban.v1.card.created", "akanban.v1.card.updated"]
}
```

- §8.1.1 O documento MUST NOT conter segredos, dados de tenant ou versões internas.
- §8.1.2 `versions` lista versões SemVer do protocolo suportadas. `base_path` é relativo à origem do host (`/akanban/v1`).
- §8.1.3 `auth` lista métodos aceitos; v0.1.0 define `oauth2_client_credentials`. `token_endpoint` é o AS do host (em produção, o IdP do operador do host); o servidor de referência fornece `POST /oauth/token`.
- §8.1.4 Campos extras desconhecidos MUST ser ignorados pelo cliente.
- §8.1.5 Se o documento é inalcançável/malformado, o cliente MUST tratar o host como não-akanban.

## §8.2 Campos de `capabilities`

| Capability | Tipo | Significado | Endpoints afetados |
|---|---|---|---|
| `workspaces_write` | bool | Criar/alterar workspaces | `POST /workspaces`, `PATCH` |
| `columns` | bool | Colunas reais. `false` ⇒ coluna implícita única | `/columns*` |
| `columns_mutable` | bool (default `true` quando `columns=true`) | Suporte/default do host. `false` ⇒ colunas **fixas** (read-only) em todos os boards. **O efetivo é `Board.columns_mutable`** (por board, §2.4.3), que sobrepõe esta capability | `POST/PATCH/DELETE/move` de coluna → 501 |
| `checklists` | bool | Checklists e itens | `/checklists*`, `/items*` |
| `labels` | bool | Labels | `/labels*`, `label_ids`, filtro |
| `assignees` | bool | Atribuídos em cartões | `assignees`, filtro `assignee` |
| `principals` | bool | Listagem de principais | `/principals` |
| `dates` | bool | `start_at`, `due_at`, `all_day` | campos |
| `priority` | bool | `priority` | campo |
| `dependencies` | bool | Dependências | `/dependencies*` |
| `attachments` | bool | Anexos por referência | `/attachments*` |
| `comments` | bool | Comentários | `/comments*` |
| `subcards` | bool | `parent_card_id` | campo, filtro |
| `custom_fields` | objeto `{types:[…]}` ou `false` | Custom fields e tipos suportados | `/custom-fields*`, `custom_fields` |
| `webhooks` | bool | Webhooks e eventos | `/webhook-subscriptions*` |
| `sync` | bool | Changes feed (inclui `op:"reorder"` em host `derived`), webhooks de reordenação e tombstones (L3) | `/changes`, `include_deleted` |
| `polling` | bool (default `false`) | Leitura incremental: `updated_since` (`>` estrito, ordem `(updated_at,id)`) e `include_deleted` nas listagens de boards, colunas, cards e labels (§7.13). Não implica L3 | `updated_since`, `include_deleted` |
| `idempotency` | bool | `Idempotency-Key` | todos os POST |
| `etag` | bool | ETag/If-Match | PATCH/DELETE |
| `rank` | `"fractional-index"` \| `"dense-integer"` \| `"none"` | Mecanismo de ordenação (§4.9) | `move` |
| `rank_stability` | `"stable"` \| `"derived"` (default `stable`) | `derived` ⇒ um move pode alterar o rank de irmãos sem `version++` (§4.11). `dense-integer` ⇒ `derived`; `fractional-index` ⇒ `stable` | `move`, `Akanban-Reordered-Columns`, `column.reordered`, `op:"reorder"` |
| `move_position` | bool (default `false`) | `position` absoluto 0-based no corpo do `move` (§4.12) e `Akanban-Expected-Order-Revision` (§4.13) | `POST …/move` |
| `external_refs` | bool | `external_refs` e filtro | campo, filtro |
| `write` | bool | Escrita habilitada. `false` ⇒ L1 | POST/PATCH/DELETE |

- §8.2.1 Capability ausente no documento equivale a **falsa**.
- §8.2.2 `rank="none"`: listas sem ordem definida; `move` → `501`. Itens SHOULD ser ordenados por `(created_at,id)`; o campo `rank` ainda é emitido com valor sintético fixo (`"V"`).

## §8.3 Semântica por capability e degradação

### `write`
`false` ⇒ todos os métodos de escrita → `501 capability-unsupported`. É o único modo L1.

### `columns` / `columns_mutable`
- `columns_mutable` é **por board** também: `Board.columns_mutable` (read-only) é o valor efetivo; a capability global é o default/suporte. Um host com a capability `true` pode ter boards `false` (ex.: board de tarefas com status fixo do CRM de exemplo, §16.4); capability `false` implica todos os boards `false`. Operação de coluna num board `false` → `501`.
- `columns=false`: `GET /boards/{id}/columns` devolve **a coluna implícita única** `{implicit:true}`; `POST`/`DELETE`/`PATCH`/`move` → `501`. Cartões referenciam essa coluna por `column_id`.
- `columns=true`, `columns_mutable=false`: colunas reais, **fixas** (ex.: `todo/doing/done`); leitura normal; criação/alteração/exclusão/move de coluna → `501`.
- Cartões ainda podem ser movidos entre colunas fixas (`POST /cards/{id}/move`).

### `checklists`
Ausente ⇒ `/checklists*`, `/items*` → `501`; o card não expõe checklist. Presente sem rank (`rank=none`) ⇒ itens ordenados por `(created_at,id)`.

### `labels`, `assignees`, `dates`, `priority`, `attachments`, `comments`, `dependencies`, `subcards`, `custom_fields`
Campos e endpoints da capability ausente: leitura **não os emite**; escrita que os inclui → `501 capability-unsupported` (não `422`, não ignorar). Um sincronizador MUST conferir o discovery do destino antes de enviar.

### `principals`
Sem a capability, `assignees[].principal_id` ainda aparece, mas não há listagem.

### `custom_fields`
`{types:[…]}` ⇒ somente os tipos listados são aceitos; outro → `422 validation-error`. `false` ⇒ `501` nos endpoints.

### `webhooks`
`false` ⇒ `/webhook-subscriptions*` → `501`. `event_types` do documento pode ser vazio.

### `sync`
`false` ⇒ `/changes` → `501`; `include_deleted=true` → `501` **a menos que** `polling=true`.

### `polling`
`false`/ausente ⇒ `updated_since` e `include_deleted` nas listagens → `501` (salvo `sync=true` para `include_deleted`). `true` ⇒ aceitos e com a ordem `(updated_at,id)` (§5.11.2, §7.13). Servidor L2+polling não é L3 (§7.14).

### `rank_stability` / `move_position`
`rank_stability=derived` obriga `Akanban-Reordered-Columns` no `move` e, com `sync=true`, `op:"reorder"`/`column.reordered` (§4.11). `move_position=false` ⇒ `position` no corpo → `501`; `Akanban-Expected-Order-Revision` é aceito/ignorado.

### `idempotency` / `etag`
`etag=false` ⇒ sem `ETag` e sem `If-Match` (L2 inviável). `idempotency=false` ⇒ cabeçalho ignorado.

### `external_refs`
`false` ⇒ campo `external_refs` na escrita → `501`; filtro `external_ref` → `501`; na leitura emite `[]`.

## §8.4 Coerência nível × capabilities

A suíte reprova (FAIL em `AK-DISC-*`) discovery incoerente. Regras mínimas:

| `level` | Obrigatório |
|---|---|
| **1** | `write=false`; `etag` irrelevante; `webhooks=false`, `sync=false` (ou ausentes); os GET de §5.12 em nível L1 funcionam |
| **2** | `write=true`, `etag=true`, `idempotency=true`; se `columns=true` ou há ordenação de cartões, `rank ∈ {fractional-index, dense-integer}`. `polling=true` é permitido (**L2+polling**, §7.14) |
| **3** | L2 + `webhooks=true`, `sync=true`, `external_refs=true`, `tombstone_retention_days ≥ 7`, `event_types` não vazio |

- §8.4.4b `rank_stability` MUST ser coerente com `rank`: `dense-integer` ⇒ `derived`; `fractional-index` ⇒ `stable` (FAIL de coerência em `AK-DISC-*`). `rank_stability=derived` com `sync=true` exige `column.reordered` em `event_types`.
- §8.4.1 `level=3` com `sync=false` (ou outra falta) ⇒ FAIL de coerência. `level=1` com `write=true` ⇒ FAIL.
- §8.4.2 `limits` MUST estar presente, com `page_max ≥ 1`, `title_max ≥ 1` e `max_body_bytes ≥ 1`; os demais são opcionais com os defaults dos exemplos.
- §8.4.3 `limits.tombstone_retention_days ≥ 7` quando `sync=true`.
- §8.4.4 `versions` não vazio e contendo ao menos uma versão SemVer válida.

## §8.5 Declarado ⇒ testado

A suíte **só testa o que foi declarado**: capability declarada e falha ⇒ **FAIL**; não declarada ⇒ **SKIP** com motivo (e, para o endpoint correspondente, a suíte afirma `501 capability-unsupported`). Ver §14.3.

## §8.6 Endpoints de capability desligada: 501

- §8.6.1 Qualquer endpoint (ou campo, ou filtro) de capability não declarada MUST responder `501 capability-unsupported` (problem+json, `code:"capability-unsupported"`), **nunca `404` mudo** e nunca ignorar silenciosamente.
- §8.6.2 O `detail` SHOULD nomear a capability (`"capability 'checklists' not supported"`).
- §8.6.3 Distinção: `404 not-found` = recurso inexistente/inacessível; `501` = funcionalidade inexistente neste host.
- §8.6.4 A verificação de autenticação e autorização acontece **antes** do 501 (anônimo recebe 401, não 501), evitando vazar a topologia a não autenticados — exceto o discovery, que é público.

## §8.7 Exemplos de ferramenta "só checklist"

Uma ferramenta que só tem listas de verificação por tarefa (sem quadros reais) pode ser um host akanban **L1** ou **L2**:

```json
{ "protocol":"akanban","versions":["0.1.0"],"implementation":{"name":"mini-checklist","version":"1.2.0"},
  "base_path":"/akanban/v1","token_endpoint":"https://mini.example.test/oauth/token","auth":["oauth2_client_credentials"],
  "level":2,
  "capabilities":{"workspaces_write":false,"columns":false,"checklists":true,"labels":false,"assignees":false,
    "principals":false,"dates":true,"priority":false,"dependencies":false,"attachments":false,"comments":false,
    "subcards":false,"custom_fields":false,"webhooks":false,"sync":false,"idempotency":true,"etag":true,
    "rank":"fractional-index","external_refs":false,"write":true},
  "limits":{"page_max":100,"title_max":200,"description_max":5000,"comment_max":1000,"checklist_item_max":500,
    "max_subcard_depth":0,"max_body_bytes":262144,"idempotency_retention_hours":24,"tombstone_retention_days":30,
    "webhook_max_subscriptions":0,"rate_limit":{"requests_per_minute":120}},
  "event_types":[] }
```

Mapeamento: cada "tarefa" = um Card na coluna implícita; sua lista = uma Checklist `title:""`; `GET /boards/{id}/columns` devolve a coluna implícita; `POST /cards/{id}/comments` → `501 capability-unsupported`.

Variante **L1 somente leitura**: `write:false`, `level:1`, `idempotency:false`, `etag:false` aceitos.

Variante **CRM de exemplo** (§16; `description_max` 5000 e `description_format` sempre `plain`, §2.6.3): dois boards — projetos (`columns_mutable=true` no board) e tarefas (`columns_mutable=false` no board); `level:2`, `polling:true`, `sync:false`, `webhooks:false`, `rank:"dense-integer"`, `rank_stability:"derived"`, `move_position:true`, `checklists:false` (L2+polling, §7.14).

## §8.8 Evolução

Nova capability em MINOR: clientes antigos a ignoram; hosts antigos não a declaram (⇒ falsa).
