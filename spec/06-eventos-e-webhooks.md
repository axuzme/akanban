# Capítulo 6 — Eventos e webhooks

A fonte máquina-legível é `spec/asyncapi.yaml` (AsyncAPI 3.0) e `spec/schemas/`. Eventos e webhooks exigem a capability `webhooks` (nível L3).

## §6.1 Visão

Toda mudança observável de um recurso gera **um evento** CloudEvents. Os eventos são entregues a **subscriptions** por HTTP POST assinado (webhook) e, em paralelo, registrados no **feed** `/changes` (capítulo 7), do qual são projeção: o mesmo `akanbanseq` é o `seq` do feed.

```mermaid
sequenceDiagram
  participant C as Cliente
  participant H as Host akanban
  participant DB as DB (mudança + outbox)
  participant W as Worker de entrega
  participant R as Receptor do webhook
  C->>H: PATCH /cards/c1 (If-Match)
  H->>DB: BEGIN; UPDATE card; INSERT outbox(event); COMMIT
  H-->>C: 200
  W->>DB: SELECT ... FOR UPDATE SKIP LOCKED
  W->>R: POST (CloudEvent + Akanban-Signature)
  alt 2xx em < 10s
    R-->>W: 200
    W->>DB: marca entregue
  else falha / timeout / 5xx
    R--xW: erro
    W->>DB: agenda retry (backoff+jitter)
  end
```

## §6.2 Envelope CloudEvents

### §6.2.1 Modo e tipo de mídia

- Modo **structured**, JSON: `Content-Type: application/cloudevents+json; charset=utf-8`.
- Atributos de contexto:

| Atributo | Obrig. | Valor |
|---|---|---|
| `specversion` | sim | `"1.0"` |
| `id` | sim | Único **e ESTÁVEL entre reentregas** do mesmo evento. |
| `source` | sim | `<base_url>/akanban/v1/workspaces/<wid>` |
| `type` | sim | `akanban.v1.<recurso>.<verbo>` **[PROVISÓRIO — namespace definitivo a decidir pelo mantenedor]** |
| `time` | sim | Instante RFC 3339 da mudança (UTC `Z`). |
| `subject` | sim | `id` do recurso. |
| `datacontenttype` | sim | `"application/json"` |
| `dataschema` | não | URI do JSON Schema de `data`. |
| `akanbanorigin` | não (null/omitido se desconhecido) | `system` de quem escreveu (anti-loop, §7.9). |
| `akanbanworkspace` | sim | `wid`. |
| `akanbanseq` | sim | Inteiro monotônico por workspace = `seq` do feed. |

- §6.2.2 Os atributos de extensão `akanban*` seguem a regra CloudEvents: nomes minúsculos alfanuméricos (≤ 20).
- §6.2.3 `data`:

```json
{ "resource": "card", "id": "card_01", "version": 4, "prior_version": 3,
  "changed_fields": ["title","due_at"], "board_id": "brd_01", "snapshot": { } }
```

| Campo | Descrição |
|---|---|
| `resource` | Nome do recurso (`card`, `board`, `column`, `checklist`, `checklist_item`, `label`, `custom_field`, `comment`, `attachment`, `dependency`, `workspace`). |
| `id` | Id do recurso (= `subject`). |
| `version` | Versão resultante. |
| `prior_version` | Versão anterior; `null` em `created`. |
| `changed_fields` | Lista de nomes de campo alterados (vazia em `created`/`deleted`). |
| `board_id` | Board do recurso (ou `null` para workspace). Permite filtro por `board_ids`. |
| `snapshot` | Representação completa do recurso **após** a mudança; `null` em `deleted`. |

- §6.2.4 O `snapshot` de `deleted` é `null` e MUST NOT conter conteúdo pessoal (§12.4). Eventos `created`/`updated` MAY conter dado pessoal do recurso (`display_name`, título): a subscription é autorizada para esses dados, mas o receptor SHOULD tratá-los conforme o capítulo 12.
- §6.2.5 O tamanho do evento SHOULD ser ≤ 256 KiB; recursos maiores têm `snapshot` omitido e `"snapshot_omitted": true` em `data` (o consumidor MUST então reler pelo REST).

Exemplo completo:

```json
{
  "specversion": "1.0",
  "id": "evt_0192f3a1",
  "source": "https://host.example.test/akanban/v1/workspaces/wsp_01",
  "type": "akanban.v1.card.updated",
  "time": "2026-11-14T12:30:00Z",
  "subject": "card_01",
  "datacontenttype": "application/json",
  "akanbanorigin": "example-crm",
  "akanbanworkspace": "wsp_01",
  "akanbanseq": 1042,
  "data": { "resource":"card","id":"card_01","version":4,"prior_version":3,
            "changed_fields":["title"],"board_id":"brd_01","snapshot":{"id":"card_01","title":"Novo"} }
}
```

## §6.3 Tipos de evento

| Tipo (sufixo após `akanban.v1.`) | Quando |
|---|---|
| `workspace.updated` | Workspace alterado (somente update). |
| `board.created` / `board.updated` / `board.deleted` | |
| `column.created` / `column.updated` / `column.deleted` | |
| `card.created` / `card.updated` / `card.deleted` | |
| `card.moved` | Coluna e/ou rank mudou. `data` acrescenta `from_column_id`, `to_column_id`. Substitui `card.updated` para a mudança de posição (não emitir ambos para a mesma operação; se uma operação mudou posição **e** outros campos, o host emite `card.moved` com `changed_fields` completo). |
| `column.reordered` | Só em host `rank_stability=derived` (§4.11) com `sync=true`: a ordem de **irmãos** de uma coluna foi reescrita por um move. `subject` = `column_id`. `data` = `{ "resource":"column", "id":"<column_id>", "board_id":"…", "ordered_ids":["<card_id>",…], "order_revision":N }` — `ordered_ids` é a ordem **completa** da coluna; `version`, `prior_version`, `changed_fields` e `snapshot` não se aplicam (omitidos). Um evento por coluna afetada, no mesmo `akanbanseq` do item de feed `op:"reorder"` (§7.7.2). O `card.moved` do item movido é emitido à parte. |
| `checklist.*`, `checklist_item.*` | `created|updated|deleted` |
| `label.*`, `custom_field.*`, `comment.*`, `attachment.*`, `dependency.*` | `created|updated|deleted` (attachment/dependency: sem `updated`) |
| `webhook.ping` | Resposta a `POST .../ping`. `akanbanseq` ausente → `0`; `subject` = id da subscription. |

- §6.3.1 O discovery lista os tipos suportados em `event_types[]`.
- §6.3.2 Uma subscription escolhe `event_types[]` ou `["*"]`. Tipo desconhecido na criação → `422 validation-error`.
- §6.3.3 Excluir uma entidade com filhos gera `deleted` do pai e de cada filho.
- §6.3.4 `column.reordered` NÃO existe em hosts `rank_stability=stable`; consumidores de webhook aplicam-no substituindo a ordem local da coluna por `ordered_ids` (§7.8.5). Itens deslocados não geram `card.updated` (§4.11.4). Receptor pode ignorar `ordered_ids` ids desconhecidos (ainda não sincronizados) e relê a coluna na dúvida.

## §6.4 Geração e outbox

- §6.4.1 O evento MUST ser **persistido na mesma transação** da mudança (outbox durável); nunca depois do `commit`, nunca somente em memória (§6.7.1). Perder o processo entre commit e envio MUST NOT perder o evento.
- §6.4.2 `akanbanseq` é atribuído **na transação** da mudança, monotônico por workspace sem repetição. Lacunas por *rollback* são permitidas **no** gerador, mas o feed MUST apresentar `seq` sem repetição e em ordem (§7.7.2).
- §6.4.3 Um evento por (recurso, mudança confirmada). Mudanças em cascata geram um evento por recurso afetado, com `akanbanseq` crescentes na ordem pais → filhos para `created` e filhos → pais para `deleted`.
- §6.4.4 `akanbanorigin` reflete o valor de `Akanban-Origin` da requisição que causou a mudança; ausente → `null`/omitido. Eventos causados pelo próprio host (rebalanceamento, expiração) usam `akanbanorigin` = o `system` do host.

## §6.5 Subscription

`POST /webhook-subscriptions` (escopo W):

| Campo | Tipo | Obrig. | Regras |
|---|---|---|---|
| `id` | string | saída | |
| `url` | URI `https` | sim | `http` só para loopback ou domínios `.test` quando o host libera em dev; ver SSRF §6.12. |
| `event_types` | array de string | sim | Tipos exatos ou `["*"]`. |
| `board_ids` | array de id | não | Filtro: só eventos desses boards (e `workspace.*` se o array estiver vazio/ausente). Boards sem grant → `422`. |
| `secret` | string | só na resposta de criação/rotação | ≥ 32 bytes aleatórios, base64url; devolvido **uma vez**. |
| `state` | `active`,`paused`,`disabled` | saída (PATCH aceita `disabled`/`active`) | |
| `created_at` | instante | saída | |
| `version`, `updated_at`, `external_refs`, `extensions` | comuns | | |

- §6.5.1 O segredo é **sempre gerado pelo servidor** (o cliente MUST NOT escolhê-lo) e retornado uma única vez; o servidor guarda-o cifrado e MUST NOT registrá-lo em log. Leituras posteriores NÃO contêm `secret`.
- §6.5.2 Limite: `limits.webhook_max_subscriptions` por cliente/tenant; excedido → `409 conflict`.
- §6.5.3 A subscription pertence ao `client_id` que a criou; outro cliente do mesmo tenant não a vê (→ `404`). Dados entregues respeitam o grant: a subscription só recebe eventos de boards aos quais o `client_id` tem grant **no momento da entrega** (§9.5.4).
- §6.5.4 `PATCH` aceita `url`, `event_types`, `board_ids`, `state` (`active`↔`disabled`). Reativar uma subscription `paused` (`state=active`) zera o contador de falhas.
- §6.5.5 `DELETE` descarta entregas pendentes.

## §6.6 Entrega HTTP

Cada tentativa é um `POST` ao `url` com:

| Header | Valor |
|---|---|
| `Content-Type` | `application/cloudevents+json; charset=utf-8` |
| `Akanban-Signature` | `t=<unix_seconds>,v1=<hex>[,v1=<hex>]` |
| `Akanban-Delivery-Id` | Único **por tentativa** |
| `Akanban-Event-Id` | = CloudEvent `id` (estável) |
| `Akanban-Attempt` | `1..N` |
| `User-Agent` | `akanban-webhook/1` |

- §6.6.1 Timeout do emissor: 10 s total. Redirecionamentos NÃO são seguidos (3xx = falha).
- §6.6.2 Sucesso = `2xx`. Qualquer outro status, falha de TLS, timeout ou reset = falha.
- §6.6.3 `410 Gone` do receptor MAY desativar a subscription (`state=disabled`) imediatamente.

## §6.7 Entrega at-least-once, retry, DLQ e circuit breaker

### §6.7.1 Semântica

Entrega **at-least-once**: um evento pode chegar mais de uma vez; nunca zero (enquanto a subscription estiver ativa). A deduplicação é responsabilidade do receptor (§6.10).

### §6.7.2 Retry

Cronograma exponencial com jitter (jitter total ±20 %):

| Tentativa | Espera até a próxima |
|---|---|
| 1 | 1 s |
| 2 | 5 s |
| 3 | 30 s |
| 4 | 2 min |
| 5 | 10 min |
| 6 | 1 h |
| 7+ | 6 h |

- Máx. **12 tentativas** ou **24 h** desde o evento, o que ocorrer primeiro → **DLQ**.
- §6.7.2.1 Reentrega: MESMO `id` de evento e MESMO `Akanban-Event-Id`; **novo** `t`, **nova** assinatura, `Akanban-Attempt` incrementado, novo `Akanban-Delivery-Id`. O **corpo** (bytes) pode ser idêntico; apenas a assinatura muda.
- §6.7.2.2 Respeitar `Retry-After` do receptor (429/503) até o teto de 6 h.

### §6.7.3 DLQ

- Entrega esgotada passa a `state=dead` e fica visível em `GET /webhook-subscriptions/{id}/deliveries`.
- `POST /webhook-subscriptions/{id}/deliveries/{did}/redeliver` (W) reagenda manualmente uma entrega `dead` (nova tentativa 1, mesmo `id` de evento).
- Estados de entrega: `pending`, `retrying`, `delivered`, `dead`.

### §6.7.4 Circuit breaker por subscription

- Após **20 falhas consecutivas** (sem sucesso entre elas), o host MUST pausar a subscription (`state=paused`), parar de tentar, manter os eventos pendentes enfileirados (até retenção do feed) e **alertar** (log com `trace_id`, métrica).
- Reativação: `PATCH state=active` ou `POST ping` bem-sucedido. Eventos enfileirados são entregues na ordem de `akanbanseq` aproximada.
- §6.7.5 O consumidor que ficou pausado recupera o estado via `/changes` (capítulo 7); o webhook é aceleração, o feed é a fonte de verdade.

## §6.8 Ordenação

- §6.8.1 **A ordem NÃO é garantida** entre eventos. O receptor MUST usar `akanbanseq` (entre recursos) e `version` (por recurso) para ordenar e MUST descartar evento com `version` ≤ a versão já aplicada daquele recurso (consumidor idempotente por `(resource,id,version)`).
- §6.8.2 O host SHOULD entregar eventos do mesmo recurso em ordem de melhor esforço (uma fila por recurso).
- §6.8.3 Ordem causal entre pai e filho NÃO é garantida; ao receber um filho cujo pai é desconhecido, o receptor MUST buscar o pai via REST ou descartar e depender do feed.

## §6.9 Assinatura HMAC passo a passo

### §6.9.1 Cálculo (emissor)

1. Serializar o CloudEvent em bytes UTF-8: `body` (esses bytes são enviados **exatamente** e usados na assinatura).
2. `t` = tempo atual em segundos Unix (inteiro decimal).
3. `payload = ASCII(t) || "." || body`.
4. `v1 = lowercase_hex( HMAC-SHA256(secret, payload) )`, onde `secret` são os **bytes** do segredo (decodificados de base64url se for a forma de transporte).
5. `Akanban-Signature: t=<t>,v1=<v1>`.

Durante rotação (§6.11) o emissor MUST incluir **uma `v1` por segredo ativo**: `t=<t>,v1=<hex_novo>,v1=<hex_antigo>`.

### §6.9.2 Verificação (receptor) — MUST

1. Ler o **corpo bruto** (bytes) antes de parsear JSON. É PROIBIDO re-serializar.
2. Extrair `t` e todas as `v1` do cabeçalho; cabeçalho malformado, sem `t` ou sem `v1` → rejeitar (401).
3. Rejeitar se `|now - t| > 300` segundos (anti-replay, §6.10).
4. Para cada segredo conhecido, calcular `expected = hex(HMAC-SHA256(secret, t||"."||body))`.
5. Comparar cada `v1` recebida com `expected` em **tempo constante** (`hmac.Equal`, `crypto.timingSafeEqual`); aceitar se alguma coincidir. Comprimentos diferentes → falha sem curto-circuito observável.
6. Só então parsear e processar. Deduplicar por `Akanban-Event-Id` (§6.10).
7. Responder `2xx` em < 10 s (processamento pesado é assíncrono).

### §6.9.3 Vetor de teste (informativo; o oficial está em `spec/test-vectors/webhook-signature.json`)

```text
secret = "whsec_test_0123456789abcdef0123456789abcdef"   (ASCII)
t      = 1700000000
body   = {"specversion":"1.0","id":"evt_1","type":"akanban.v1.webhook.ping"}
payload= 1700000000.{"specversion":"1.0","id":"evt_1","type":"akanban.v1.webhook.ping"}
v1     = 7f3df6d1ae9c36e33ce5f65fdfa1fb98380809e4a68b893a7d89f476daa54f8a
header = t=1700000000,v1=7f3df6d1ae9c36e33ce5f65fdfa1fb98380809e4a68b893a7d89f476daa54f8a
```

O valor acima foi calculado independentemente (HMAC-SHA256, hex minúsculo); uma implementação MUST reproduzi-lo bit a bit. Os vetores oficiais (incluindo casos negativos) ficam em `spec/test-vectors/webhook-signature.json`. O pacote `conformance/sigverify` expõe `Verify(secret, header, body, now, tolerance)`.

### §6.9.4 Pseudocódigo

```text
function verify(secret_list, header, raw_body, now, tol=300):
    parts = split(header, ",")
    t = int(parts["t"]); sigs = [p.value for p in parts if p.key == "v1"]
    if abs(now - t) > tol: return false
    for secret in secret_list:
        exp = hex(hmac_sha256(secret, str(t) + "." + raw_body))
        for s in sigs: if constant_time_equal(s, exp): return true
    return false
```

## §6.10 Anti-replay e deduplicação

- §6.10.1 **Janela de tempo**: tolerância de 300 s entre `t` e o relógio do receptor. Receptores SHOULD sincronizar relógio (NTP).
- §6.10.2 **Deduplicação**: o receptor MUST guardar `Akanban-Event-Id` já processados por **≥ 24 h**; reentrega de id conhecido → `2xx` **sem reprocessar**.
- §6.10.3 Um *replay* de requisição capturada com assinatura válida dentro da janela de 300 s é indistinguível de reentrega; a deduplicação por `Akanban-Event-Id` é o que o neutraliza. Fora da janela, a assinatura é rejeitada.
- §6.10.4 A verificação cobre `t` (`t.` no payload), logo `t` não pode ser adulterado sem invalidar a assinatura.

## §6.11 Rotação de segredo

1. `POST /webhook-subscriptions/{id}/rotate-secret` (W) gera `secret_novo` e devolve-o **uma vez**.
2. Por **≥ 24 h** (janela de graça) o emissor assina com **ambos** os segredos (duas `v1`).
3. O cliente atualiza o receptor para aceitar `secret_novo` (e, durante a graça, ambos).
4. Após a janela, o emissor descarta o segredo antigo e envia uma única `v1`.
5. Nova rotação durante a graça substitui o segredo "antigo" pelo anterior ao novo; no máximo **2 segredos ativos** ao mesmo tempo.

## §6.12 Segurança do destino (SSRF)

- §6.12.1 Em produção, `url` MUST ser `https` e o host MUST resolver para endereço **público**. Rejeitar `127.0.0.0/8`, `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `169.254.0.0/16` (inclui metadados em nuvem `169.254.169.254`), `100.64.0.0/10`, `0.0.0.0/8`, `::1`, `fc00::/7`, `fe80::/10`, `::ffff:0:0/96` mapeados e nomes `localhost`, `*.internal`, `*.local`.
- §6.12.2 A validação MUST ser feita na criação **e de novo a cada entrega**, resolvendo o DNS e **conectando ao IP validado** (*pin*), para impedir DNS rebinding.
- §6.12.3 Sem redirecionamentos; portas restritas a `443` (hosts MAY liberar uma lista).
- §6.12.4 `http` e IPs privados só quando `AKANBAN_ALLOW_INSECURE_WEBHOOK_TARGETS` (ou equivalente) está habilitado em **ambiente não-produtivo**.
- §6.12.5 A resposta do receptor NÃO é armazenada além de status e primeiros 1 KiB (sem reflexão em `/deliveries` de conteúdo sensível).

## §6.13 `GET /webhook-subscriptions/{id}/deliveries`

Cada item: `{ id, event_id, event_type, state, attempt, next_attempt_at?, last_status?, last_error?, created_at }`. `last_error` é uma enumeração curta (`timeout`, `tls`, `dns`, `http_5xx`, `http_4xx`, `blocked_target`), sem corpo do receptor. Paginação keyset ordenada por `(created_at DESC, id)`.

## §6.14 Ping

`POST /webhook-subscriptions/{id}/ping` enfileira um `webhook.ping` real ao destino e responde `202` com `{ "delivery_id": "..." }`. O ping segue as mesmas regras de assinatura e entrega.

## §6.15 Eventos recebidos por hosts (sincronizador como receptor)

Um sincronizador MUST: verificar assinatura; descartar `akanbanorigin == self`; checar `version`; aplicar de forma idempotente; e, sempre que o evento for inconclusivo (pai desconhecido, `snapshot_omitted`), reler via REST ou via `/changes` (capítulo 7).
