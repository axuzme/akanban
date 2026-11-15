# Capítulo 5 — API REST

A fonte máquina-legível desta API é `spec/openapi.yaml` (OpenAPI 3.1, `servers: /akanban/v1`). Este capítulo define a **semântica**; em divergência, vale o texto (§0.1).

## §5.1 Convenções HTTP gerais

- §5.1.1 Prefixo: todos os endpoints de negócio ficam sob `/akanban/v1`. `GET /.well-known/akanban`, `GET /healthz`, `GET /readyz` e `POST /oauth/token` ficam **fora** do prefixo (sem `/akanban/v1`, `oauth` conforme `token_endpoint` do discovery).
- §5.1.2 Transporte: HTTPS (TLS ≥ 1.2) em produção. HTTP puro só em loopback/desenvolvimento.
- §5.1.3 Autenticação: `Authorization: Bearer <access_token>` (capítulo 9). Exceções sem auth: discovery, `healthz`, `readyz`.
- §5.1.4 Métodos: `GET`, `HEAD` (segurança/leitura), `POST` (criação e ações), `PATCH` (atualização parcial), `DELETE`. `PUT` não é usado no núcleo. Método não suportado em rota existente → `405 method-not-allowed` com `Allow`.
- §5.1.5 `HEAD` MUST se comportar como `GET` sem corpo, incluindo `ETag`.
- §5.1.6 `trace_id`: o servidor MUST aceitar `traceparent` (W3C) e SHOULD devolver `trace_id` nos problems e em log; MAY devolver `X-Trace-Id`.
- §5.1.7 Respostas de recursos mutáveis MUST ter `ETag`; respostas autenticadas MUST ter `Cache-Control: private, no-store` (ou `private, no-cache`), nunca cache compartilhado (§13.9).
- §5.1.8 O servidor MUST ignorar cabeçalhos de identidade/tenant enviados pelo cliente (`X-Tenant-Id`, `X-User-ID`, `X-Forwarded-User` etc.) (§9.6, §10.3).
- §5.1.9 CORS: o akanban é API de máquina; `Access-Control-Allow-Origin: *` com credenciais é PROIBIDO. Hosts SHOULD NOT habilitar CORS.

## §5.2 Representação de listagem

```json
{ "items": [ ... ], "next_cursor": "opaque", "has_more": true }
```

`next_cursor` é `null` quando `has_more=false`. `items` é sempre um array (possivelmente vazio).

## §5.3 Paginação keyset

### §5.3.1 Parâmetros

- `limit`: inteiro, default **50**, máximo `limits.page_max` (default **200**).
- `cursor`: string opaca devolvida em `next_cursor`.

### §5.3.2 Regras

- §5.3.2.1 `limit` acima do máximo **é clampado** em `page_max` (não é erro); o servidor MUST devolver o `limit` efetivo em `X-Page-Limit` em toda listagem. `limit` ≤ 0 ou não numérico → `400 validation-error`.
- §5.3.2.2 O cursor é **opaco**: o cliente MUST NOT interpretar, gerar ou modificar. O servidor SHOULD assiná-lo (HMAC) ou cifrá-lo e amarrá-lo à rota, ao tenant e aos filtros.
- §5.3.2.3 Cursor inválido, adulterado, de outra rota ou de outro tenant → `400 invalid-cursor`. Cursor válido porém além da retenção (apenas `changes`) → `410 cursor-expired` (§7.7).
- §5.3.2.4 Reutilizar um cursor com **filtros diferentes** dos usados ao emiti-lo → `400 invalid-cursor`.
- §5.3.2.5 **Ordem estável** por endpoint (documentada em §5.12): recursos ordenáveis por `(rank ASC, id ASC)`; demais por `(created_at ASC, id ASC)`. A chave do cursor é o último par visto; o servidor consulta `WHERE (k1,k2) > (c1,c2) ORDER BY k1,k2 LIMIT n+1`.
- §5.3.2.6 **Estabilidade com inserção concorrente**: dado um cursor, itens inseridos *antes* da chave do cursor não aparecem nem deslocam páginas; itens após a chave aparecem em ordem. Nenhum item presente durante toda a paginação MUST ser omitido ou duplicado.
- §5.3.2.7 O servidor MUST NOT devolver `total`. Contagens não fazem parte do núcleo (custo e vazamento).

### §5.3.3 Justificativa vs OFFSET

`OFFSET/LIMIT` (a) é O(offset) no banco, (b) duplica ou omite itens quando há inserção/exclusão concorrente, (c) vaza o tamanho da coleção e (d) não é determinístico sob empate. Keyset resolve (a)–(d) com custo constante por página usando o índice `(escopo, ordem…, id)`.

## §5.4 Concorrência otimista: ETag e If-Match

- §5.4.1 Todo GET de recurso único e toda resposta de criação/atualização MUST ter `ETag: "<version>"` (ETag **forte**, aspas incluídas; ex.: `ETag: "7"`).
- §5.4.2 Listagens MAY ter `ETag` fraco; itens de listagem carregam `version`.
- §5.4.3 `PATCH` e `DELETE` MUST enviar `If-Match`:
  - ausente → `428 precondition-required`;
  - valor ≠ ETag atual → `412 version-conflict`;
  - `If-Match: *` → o servidor MAY aceitar (equivale a "qualquer versão existente") e SHOULD recusar com `428` em produção; a suíte não depende disso.
- §5.4.4 O corpo do `412` é problem com a extensão **`current`** contendo a representação atual do recurso (apenas se o chamador **tem acesso** a ela — sempre verdade quando passou na autorização) e o header `ETag` atual.
- §5.4.5 `If-None-Match: *` em `POST` de criação é OPCIONAL; se enviado, o POST só cria se não houver recurso equivalente por chave natural (por exemplo `external_ref`); caso contrário `409 conflict`. (Regra geral: conflito de unicidade é sempre `409 conflict`; `412` é reservado a `If-Match`.)
- §5.4.6 `GET` com `If-None-Match: "<version>"` igual → `304` sem corpo (RECOMMENDED).
- §5.4.7 Sequência de conflito (L2): cliente lê (ETag `"3"`) → outro altera (`"4"`) → cliente `PATCH If-Match "3"` → `412` com `current` → cliente reaplica sua mudança sobre `current` → `PATCH If-Match "4"` → `200` (`"5"`).

```http
PATCH /akanban/v1/cards/card_01 HTTP/1.1
If-Match: "3"
Content-Type: application/merge-patch+json

{"title":"Novo título"}
```

```http
HTTP/1.1 412 Precondition Failed
Content-Type: application/problem+json
ETag: "4"

{"type":"urn:akanban:problem:version-conflict","title":"Version conflict","status":412,
 "code":"version-conflict","detail":"If-Match não corresponde à versão atual.",
 "trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","current":{"id":"card_01","version":4,"title":"Outro título"}}
```

## §5.5 Criação

- §5.5.1 `POST` de criação responde `201 Created` com `Location` (URL absoluta ou relativa do novo recurso), `ETag` e o corpo completo.
- §5.5.2 Campos obrigatórios ausentes → `422 validation-error`, `errors[]` com todos os problemas (não só o primeiro).
- §5.5.3 JSON malformado → `400 validation-error` (`detail` indica parse). JSON válido semanticamente inválido → `422 validation-error`.
- §5.5.4 Recurso cujo pai não existe, é tombstone ou é inacessível → `404 not-found`.
- §5.5.5 Escrita em board `archived` → `409 conflict`.

## §5.6 Atualização: JSON Merge Patch

### §5.6.1 Semântica

`PATCH` aplica **RFC 7396**: objeto mescla recursivamente; `null` remove/limpa; arrays e escalares **substituem**. Tipos aceitos: `application/merge-patch+json` e `application/json`.

### §5.6.2 Exceções documentadas

- `custom_fields` e `extensions` mesclam **por chave de primeiro nível** (cada chave `null` limpa só ela).
- `assignees`, `label_ids`, `external_refs` são arrays: **substituem o conjunto** (o cliente lê, altera e envia o array completo).

### §5.6.3 Campos obrigatórios

`PATCH` com `{"title":null}` em campo obrigatório → `422 validation-error`.

### §5.6.4 Campos somente leitura e mass assignment

O servidor MUST rejeitar com `422 validation-error`, listando cada caminho em `errors[].pointer`, qualquer tentativa do cliente de enviar (em POST ou PATCH): `id`, `version`, `created_at`, `updated_at`, `created_by`, `deleted_at`, `completed_at`, `done_at`, `rank`, `implicit`, `tenant`, `tenant_id`, `team`, `team_id`, `workspace_id` (de cartão/board), `board_id` (em PATCH de cartão), `author`, `card_id` (em PATCH). **Nunca** ignorar em silêncio; **nunca** aplicar.

```json
{ "type":"urn:akanban:problem:validation-error","title":"Validation error","status":422,"code":"validation-error",
  "errors":[{"pointer":"/created_by","detail":"campo somente leitura"},{"pointer":"/tenant_id","detail":"campo não permitido"}] }
```

## §5.7 Idempotência: `Idempotency-Key`

### §5.7.1 Regras

- §5.7.1.1 Todo `POST` de criação ou ação (incluindo `move`, `rotate-secret`, `ping`, `redeliver`) PODE e SHOULD enviar `Idempotency-Key` (1..255 caracteres ASCII imprimíveis; recomendado UUID).
- §5.7.1.2 Sem a chave, o POST funciona normalmente (não idempotente).
- §5.7.1.3 Retenção: o servidor MUST guardar a chave e a resposta por **≥ 24 h** (`limits.idempotency_retention_hours`).
- §5.7.1.4 **Escopo** da chave: `(client_id, tenant, método, path)`. A mesma chave em path diferente é independente.
- §5.7.1.5 **Impressão digital** da requisição: hash do corpo canonicalizado (bytes JSON normalizados) e dos parâmetros relevantes.
- §5.7.1.6 `PATCH` e `DELETE` são idempotentes por natureza (`If-Match`); aceitam `Idempotency-Key` apenas se o host declara; a suíte só exige em POST.

### §5.7.2 Máquina de estados

```mermaid
stateDiagram-v2
  [*] --> Ausente
  Ausente --> EmVoo: POST com chave nova (reserva atômica)
  EmVoo --> Concluida: operação termina; resposta persistida (mesma transação do efeito)
  EmVoo --> Ausente: falha antes de efeito (5xx transitório) — reserva liberada
  Concluida --> Concluida: replay idêntico → mesma resposta + Idempotent-Replayed: true
  Concluida --> Concluida: mesma chave, corpo diferente → 422 idempotency-key-reuse
  EmVoo --> EmVoo: segunda requisição → 409 idempotency-in-progress + Retry-After
  Concluida --> Ausente: expira (≥ 24h)
```

### §5.7.3 Comportamento por estado

| Situação | Resposta |
|---|---|
| Chave nova | Executa; guarda `(status, headers relevantes, corpo)`. |
| Replay idêntico (mesma chave, mesma impressão) após conclusão | **Mesma resposta** (status + corpo), com `Idempotent-Replayed: true`. Inclui `Location` e `ETag` originais. |
| Mesma chave, impressão diferente | `422 idempotency-key-reuse`. |
| Mesma chave, operação ainda em voo | `409 idempotency-in-progress` com `Retry-After` (segundos). |
| Resposta original foi erro `4xx` de validação | O servidor MAY guardá-la e repeti-la; respostas `5xx` e `429` NÃO são guardadas (a chave é liberada). |

- §5.7.3.1 A reserva da chave e o efeito da operação MUST ser atômicos (mesma transação) para que um crash entre persistir e responder não duplique nem perca: no *retry*, o replay devolve a resposta do efeito já aplicado.
- §5.7.3.2 Uma chave reutilizada **por outro cliente** é independente (escopo inclui `client_id`) e MUST NOT vazar a resposta do primeiro.
- §5.7.3.3 Capability `idempotency=false` → o servidor ignora o cabeçalho (documentado) e L2+ não é declarável (§0.5).

## §5.8 Erros: RFC 9457

### §5.8.1 Formato

`Content-Type: application/problem+json`. Campos:

| Campo | Tipo | Obrig. | Descrição |
|---|---|---|---|
| `type` | URI (URN `urn:akanban:problem:<slug>`) | sim | |
| `title` | string | sim | Curto, estável por slug. |
| `status` | inteiro | sim | = status HTTP. |
| `detail` | string | sim | Humano; sem dado do recurso negado, sem segredos, sem stack trace. |
| `instance` | string | sim | Id da ocorrência (ex.: `urn:uuid:…`) ou path da requisição. |
| `trace_id` | string | sim | Correlação. |
| `code` | string | sim | Igual ao `<slug>`. |
| `errors` | array `{pointer, detail}` | em validação | `pointer` é JSON Pointer (RFC 6901) para o campo no corpo/parâmetro (`/title`, `?limit`). |

### §5.8.2 Tabela de slugs

| Slug | Status | Quando | Cabeçalhos |
|---|---|---|---|
| `validation-error` | 422 (corpo/semântica), 400 (sintaxe/parâmetro) | Campo inválido, somente leitura, tipo errado, limite excedido, parâmetro de query inválido | |
| `invalid-cursor` | 400 | Cursor inválido/adulterado | |
| `unauthenticated` | 401 | Token ausente, malformado, expirado, assinatura/`alg` inválidos, `aud`/`iss` errados | `WWW-Authenticate: Bearer` |
| `insufficient-scope` | 403 | Token válido sem o escopo da operação | `WWW-Authenticate: Bearer error="insufficient_scope", scope="board:write"` |
| `forbidden` | 403 | Proibição por política do host quando a existência não é sensível (raro) | |
| `not-found` | 404 | Recurso inexistente, tombstone, de outro tenant, sem grant | |
| `method-not-allowed` | 405 | Método não suportado na rota | `Allow` |
| `version-conflict` | 412 | `If-Match` divergente | `ETag` atual; extensão `current` |
| `precondition-required` | 428 | `PATCH`/`DELETE` sem `If-Match` | |
| `idempotency-key-reuse` | 422 | Chave reutilizada com corpo diferente | |
| `idempotency-in-progress` | 409 | Chave em voo | `Retry-After` |
| `conflict` | 409 | Unicidade (nome, `external_ref`), board arquivado, estado incompatível | |
| `column-not-empty` | 409 | `DELETE` de coluna com cartões (RESTRICT), sem `?move_cards_to` (§5.9.8) | |
| `has-dependents` | 409 | `DELETE` de cartão com dependentes (subcards ativos ou cartões que dependem dele), sem `?cascade=true` (§5.9.9) | |
| `order-conflict` | 409 | `Akanban-Expected-Order-Revision` divergente no `move` (§4.13) | extensão `current_order_revision` |
| `dependency-cycle` | 422 | Dependência cria ciclo | |
| `payload-too-large` | 413 | Corpo > `max_body_bytes` | |
| `unsupported-media-type` | 415 | `Content-Type` não suportado | |
| `rate-limited` | 429 | Excesso de requisições | `Retry-After`, `RateLimit-*` |
| `cursor-expired` | 410 | Cursor de `changes` além da retenção | |
| `capability-unsupported` | 501 | Recurso/endpoint de capability não declarada | |
| `internal` | 500 | Falha inesperada | |
| `unavailable` | 503 | Dependência fora / sobrecarga / manutenção | `Retry-After` |

- §5.8.3 Um host MAY definir slugs adicionais, prefixados `x-` (`urn:akanban:problem:x-meu-erro`); clientes MUST tratar slug desconhecido pelo `status`.
- §5.8.4 **O corpo de erro NUNCA vaza dado de recurso negado.** Negação por autorização MUST usar 401/403/404 sem conteúdo do recurso. `detail` MUST NOT confirmar a existência de recurso fora do alcance do chamador.
- §5.8.5 `type` é URN, não URL resolúvel; documentação dos slugs mora nesta tabela.
- §5.8.6 Erros em sub-sistemas (idempotência, rate-limit, parse) MUST também usar `application/problem+json` — inclusive em `404` de rota inexistente e `405`.

## §5.9 Exclusão, soft delete e tombstone

- §5.9.1 `DELETE` exige `If-Match` (§5.4.3) e responde **`204 No Content`** sem corpo. O recurso vira **tombstone**.
- §5.9.2 Leitura de tombstone:
  - `GET /<recurso>/{id}` de tombstone → **`404 not-found`** (anti-vazamento).
  - Listagens omitem tombstones por padrão.
  - `include_deleted=true` (escopo `board:read`) em listagens e `/changes` inclui **representação mínima** `{ "id", "resource", "version", "deleted_at" }` — nada mais.
- §5.9.3 **`DELETE` de tombstone → `204` idempotente** (a operação já está cumprida). `DELETE` de recurso que nunca existiu, de outro tenant ou sem grant → `404`. Por esse ponto, `DELETE` de tombstone com `If-Match` ausente ou desatualizado → `204` também (não há versão viva a conferir).
- §5.9.4 Ao excluir, o servidor MUST apagar o **conteúdo pessoal** imediatamente (§12.4): `title`, `description`, `text`, `body`, `name` de anexo/label, `custom_fields`, `assignees`, `extensions`, `external_refs` MAY ser preservados em tombstone **somente** se estritamente necessário para sync (recomenda-se manter apenas `external_refs` de ids, que não são dado pessoal) — ver §7.6.
- §5.9.5 `version` do tombstone = versão da exclusão (incrementada).
- §5.9.6 Tombstones são purgados após `limits.tombstone_retention_days` (≥ 7; default 30) (§7.7.4).
- §5.9.7 Não existe "restaurar" no núcleo. Recriar gera novo `id`.
- §5.9.8 **Coluna com cartões (RESTRICT):** `DELETE /columns/{id}` com ao menos um cartão ativo → `409 column-not-empty` (slug próprio; **não** usa `conflict`). `?move_cards_to=<column_id>` (coluna do mesmo board, diferente da própria) move os cartões ao **fim** da coluna destino e exclui a coluna em uma transação; coluna destino inválida → `422 validation-error`. Em host `columns_mutable=false` (do board) o `DELETE` é `501` antes de qualquer verificação (§8.3). `column-not-empty` coincide com o RESTRICT do CRM de exemplo (`ErrColunaComProjetos`). `move_cards_to` é **política do host/adapter**: na opção A do adapter (§16.9) a sequência mover-cartões + excluir **não é atômica**; falha parcial é **retentável e idempotente** (reenviar o mesmo `DELETE` conclui).
- §5.9.9 **Cartão com dependentes (RESTRICT):** `DELETE /cards/{id}` de cartão que tenha **dependentes** — subcards ativos OU outros cartões que dependem dele em `dependencies` (`depends_on_card_id` = o cartão) — → `409 has-dependents`. `?cascade=true` tombstona os dependentes: os subcards (recursivamente) e as arestas de dependência (não os cartões que apenas dependiam dele; só a aresta), cada um com seu evento `deleted` (§6.3.3). `cascade` sem dependentes é aceito (no-op). **`has-dependents` e `cascade` são POLÍTICA do host/adapter:** uma origem pode aceitar apagar o cartão com dependentes por ser soft delete (não devolver `has-dependents`); e, na opção A do adapter (§16.9), `cascade` é uma sequência **não atômica** (falha parcial retentável e idempotente).

## §5.10 Rate limit nos cabeçalhos

Ver capítulo 11. Toda resposta (inclusive erros) MUST ter `RateLimit-Limit`, `RateLimit-Remaining`, `RateLimit-Reset` (segundos até renovação). `429 rate-limited` MUST ter `Retry-After`.

## §5.11 Filtros de listagem

| Endpoint | Filtros |
|---|---|
| `GET /boards/{id}/cards` | `column_id`, `assignee` (principal_id), `label_id`, `parent_card_id` (`null` literal = raízes), `updated_since` (RFC 3339), `external_ref=<system>:<id>`, `include_deleted`, `q` (opcional, ≤ 200) |
| `GET /workspaces/{wid}/boards` | `archived` (bool), `external_ref`, `updated_since`, `include_deleted` |
| `GET /boards/{id}/columns`, `GET /boards/{id}/labels` | `external_ref`, `updated_since`, `include_deleted` |
| Demais listagens | `external_ref`, `include_deleted` quando aplicável |

- §5.11.1 Filtro desconhecido → `400 validation-error`. Filtro de capability não declarada (ex.: `assignee` sem `assignees`) → `501 capability-unsupported`.
- §5.11.2 `updated_since` compara **estritamente** `updated_at > valor` (RFC 3339). Quando `updated_since` está presente, a listagem é ordenada por **`(updated_at ASC, id ASC)`** (e o cursor segue essa ordem), em vez da ordem padrão do endpoint — é o modo **polling** (§7.13). Sem `updated_since`, vale a ordem do endpoint.
- §5.11.4 `include_deleted=true` devolve também os tombstones (representação mínima, §5.9.2) das listagens que o suportam; exige `sync=true` **ou** `polling=true` (senão `501`, §8.3). Em polling, o tombstone entra no mesmo fluxo ordenado por `(updated_at,id)` com `updated_at` = instante da exclusão.
- §5.11.5 Em host `rank_stability=derived` (§4.11) o rank de itens deslocados muda sem `updated_at` deles; o polling NÃO enxerga reordenação por `updated_since`: o consumidor relê a coluna (§7.13.4).
- §5.11.3 Valor de filtro de id inexistente → lista vazia (não 404), exceto o próprio recurso pai do path.

## §5.12 Endpoints por nível

Convenção: **R** = `board:read`, **W** = `board:write`. Nível = menor nível em que o endpoint é exigido. Ordem de listagem entre colchetes.

| Método e caminho | Escopo | Nível | Capability | Ordem |
|---|---|---|---|---|
| `GET /.well-known/akanban` | — | L1 | — | — |
| `GET /healthz`, `GET /readyz` | — | L1 | — | — |
| `POST /oauth/token` | — | L1 | — | — |
| `GET /workspaces` | R | L1 | — | `(created_at,id)` |
| `GET /workspaces/{wid}` | R | L1 | — | |
| `POST /workspaces` | W | L2 | `workspaces_write` | |
| `GET /workspaces/{wid}/boards` | R | L1 | — | `(created_at,id)` |
| `POST /workspaces/{wid}/boards` | W | L2 | `write` | |
| `GET /boards/{id}` | R | L1 | — | |
| `PATCH /boards/{id}` | W | L2 | `write` | |
| `DELETE /boards/{id}` | W | L2 | `write` | |
| `GET /boards/{id}/columns` | R | L1 | `columns` (senão coluna implícita) | `(rank,id)` |
| `POST /boards/{id}/columns` | W | L2 | `columns` (+`columns_mutable`) | |
| `GET /columns/{id}` | R | L1 | `columns` | |
| `PATCH /columns/{id}` | W | L2 | `columns` | |
| `DELETE /columns/{id}` | W | L2 | `columns` (409 `column-not-empty`, §5.9.8) | |
| `POST /columns/{id}/move` | W | L2 | `columns`, `rank≠none` (+ `move_position` p/ `position`) | |
| `GET /boards/{id}/cards` | R | L1 | — | `(rank,id)` por escopo; sem `column_id`, `(column.rank, rank, id)` |
| `POST /boards/{id}/cards` | W | L2 | `write` | |
| `GET /cards/{id}` | R | L1 | — | |
| `PATCH /cards/{id}` | W | L2 | `write` | |
| `DELETE /cards/{id}` | W | L2 | `write` (409 `has-dependents`, §5.9.9) | |
| `POST /cards/{id}/move` | W | L2 | `rank≠none` (+ `move_position` p/ `position`) | |
| `GET /cards/{id}/checklists` | R | L1 | `checklists` | `(rank,id)` |
| `POST /cards/{id}/checklists` | W | L2 | `checklists` | |
| `PATCH`/`DELETE /checklists/{id}` | W | L2 | `checklists` | |
| `GET /checklists/{id}/items` | R | L1 | `checklists` | `(rank,id)` |
| `POST /checklists/{id}/items` | W | L2 | `checklists` | |
| `PATCH`/`DELETE /items/{id}` | W | L2 | `checklists` | |
| `POST /items/{id}/move` | W | L2 | `checklists`, `rank≠none` | |
| `GET /boards/{id}/labels` | R | L1 | `labels` | `(created_at,id)` |
| `POST /boards/{id}/labels` | W | L2 | `labels` | |
| `PATCH`/`DELETE /labels/{id}` | W | L2 | `labels` | |
| `GET /boards/{id}/custom-fields` | R | L1 | `custom_fields` | `(rank,id)` |
| `POST /boards/{id}/custom-fields` | W | L2 | `custom_fields` | |
| `PATCH`/`DELETE /custom-fields/{id}` | W | L2 | `custom_fields` | |
| `GET /cards/{id}/comments` | R | L1 | `comments` | `(created_at,id)` |
| `POST /cards/{id}/comments` | W | L2 | `comments` | |
| `PATCH`/`DELETE /comments/{id}` | W | L2 | `comments` | |
| `GET /cards/{id}/attachments` | R | L1 | `attachments` | `(created_at,id)` |
| `POST /cards/{id}/attachments` | W | L2 | `attachments` | |
| `DELETE /attachments/{id}` | W | L2 | `attachments` | |
| `GET /cards/{id}/dependencies` | R | L1 | `dependencies` | `(created_at,id)` |
| `POST /cards/{id}/dependencies` | W | L2 | `dependencies` | |
| `DELETE /dependencies/{id}` | W | L2 | `dependencies` | |
| `GET /workspaces/{wid}/principals` | R | L1 | `principals` | `(id)` |
| `GET /workspaces/{wid}/changes` | R | L3 | `sync` | `seq` |
| `GET\|POST /webhook-subscriptions` | R / W | L3 | `webhooks` | `(created_at,id)` |
| `GET /webhook-subscriptions/{id}` | R | L3 | `webhooks` | |
| `PATCH`/`DELETE /webhook-subscriptions/{id}` | W | L3 | `webhooks` | |
| `POST /webhook-subscriptions/{id}/rotate-secret` | W | L3 | `webhooks` | |
| `POST /webhook-subscriptions/{id}/ping` | W | L3 | `webhooks` | |
| `GET /webhook-subscriptions/{id}/deliveries` | R | L3 | `webhooks` | `(created_at DESC,id)` |
| `POST /webhook-subscriptions/{id}/deliveries/{did}/redeliver` | W | L3 | `webhooks` | |

- §5.12.1 `GET|POST /webhook-subscriptions` usam R para GET e W para POST; **gestão de webhooks** exige `board:write` mesmo para operações que não escrevem dados de board, e `GET .../deliveries` usa `board:read`.
- §5.12.2 Endpoint de capability desligada → `501 capability-unsupported` (nunca `404` mudo), §8.6. Em L1, métodos de escrita → `501 capability-unsupported`.
- §5.12.3 **Deny-by-default**: toda rota exige política declarada (escopo + regra de grant); rota sem política falha o teste de matriz do host (§9.7).
- §5.12.4 `GET /boards/{id}/columns` em host `columns=false` devolve a coluna implícita (§2.4.1) com `200`; `POST`/`DELETE` → `501`.
- §5.12.6 O corpo de `POST …/move` aceita **exatamente um** de `before_id`, `after_id`, `position` (§4.6.2, §4.12); `Akanban-Expected-Order-Revision` (§4.13) e a resposta `Akanban-Reordered-Columns` (§4.11) são cabeçalhos do `move`.
- §5.12.5 Em `webhook-subscriptions`, o escopo de dados é o **tenant do token**: o cliente só vê subscriptions do próprio `client_id` (§6.9).

## §5.13 Saúde

- §5.13.1 `GET /healthz` → `200 {"status":"ok"}` quando o processo vive (liveness); sem dependências.
- §5.13.2 `GET /readyz` → `200` quando pronto; `503` quando uma dependência crítica está indisponível. Ambos sem auth, sem dados de tenant e sem versões internas.

## §5.14 Exemplos

### Criação idempotente

```http
POST /akanban/v1/boards/brd_01/cards HTTP/1.1
Authorization: Bearer eyJ...
Idempotency-Key: 6b0d2a5e-4a3c-4a1f-9d3d-0b1e2a3c4d5e
Content-Type: application/json

{"title":"Escrever relatório","column_id":"col_todo","priority":"high","due_at":"2026-11-20","all_day":true}
```

```http
HTTP/1.1 201 Created
Location: /akanban/v1/cards/card_01
ETag: "1"
RateLimit-Limit: 600
RateLimit-Remaining: 599
RateLimit-Reset: 42
Content-Type: application/json

{"id":"card_01","version":1,"board_id":"brd_01","column_id":"col_todo","rank":"V","title":"Escrever relatório",
 "priority":"high","due_at":"2026-11-20","all_day":true,"description_format":"markdown",
 "assignees":[],"label_ids":[],"custom_fields":{},"external_refs":[],"extensions":{},
 "created_by":"prn_01","created_at":"2026-11-14T12:00:00Z","updated_at":"2026-11-14T12:00:00Z"}
```

### Anônimo

```http
HTTP/1.1 401 Unauthorized
WWW-Authenticate: Bearer
Content-Type: application/problem+json

{"type":"urn:akanban:problem:unauthenticated","title":"Unauthenticated","status":401,"code":"unauthenticated",
 "detail":"Credencial ausente ou inválida.","instance":"/akanban/v1/boards/brd_01","trace_id":"..."}
```

## §5.15 Identificadores opacos (prefixos)

- §5.15.1 Todo `id` é **string opaca** (§1.5.1). O cliente MUST NOT interpretar, parsear, ordenar nem inferir tipo ou origem a partir do conteúdo do id (ex.: os prefixos `pcol_`, `prj_`, `tar_` do CRM de exemplo, ou `card_` de exemplos), nem assumir que ids de um host servem em outro.
- §5.15.2 Hosts MAY usar ids prefixados por tipo ou por origem; o charset de §1.5.1 (`[A-Za-z0-9._~-]`) já inclui `_`. Ids sintetizados por adapter (ex.: `crm-projects:<tenant>` do §16.2) MUST obedecer ao charset do protocolo: o adapter troca `:` por `.` ou `~` (p.ex. `crm-projects~<tenant>`) — o dois-pontos NÃO é caractere de id válido.
- §5.15.3 O id de um recurso é imutável e estável entre chamadas (inclusive os sintetizados).

## §5.16 Cabeçalhos de ordem

| Cabeçalho | Direção | Onde | Significado |
|---|---|---|---|
| `Akanban-Expected-Order-Revision: <valor>` | requisição | `POST …/move` com `position` (SHOULD) | `order_revision` (string opaca) esperado da coluna destino; divergente → `409 order-conflict` (§4.13). |
| `Akanban-Reordered-Columns: <column_id>[,<column_id>]` | resposta | `POST …/move` em host `rank_stability=derived` | Colunas cuja pertença/ordem mudou: origem E destino (§4.11). |
