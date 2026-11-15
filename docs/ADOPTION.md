# Guia de adoção do akanban v0.1.0

Público: quem mantém uma ferramenta (kanban, checklist, to-do) e quer integrá-la às demais ferramentas pelo akanban. Normativo: a spec em `spec/` (RFC 2119). Este guia é prático; em dúvida, a spec e o `spec/openapi.yaml` vencem.

## 1. Escolha o nível

| Sua ferramenta... | Nível |
|---|---|
| só precisa expor checklists/cards para leitura | **L1** |
| precisa criar/editar cards e checklists a partir de fora | **L2** |
| precisa manter espelho bidirecional com outra ferramenta | **L3** |

Declare o nível em `level` no discovery. Cada nível inclui o anterior. A suíte só testa o que você declara: declarou e falhou = FAIL.

## 2. Mínimo de endpoints por nível

Todos sob `/akanban/v1` (exceto discovery e healthz).

**L1 (somente leitura, `write=false`)**
- `GET /.well-known/akanban` (raiz do host, sem auth)
- `GET /workspaces`, `GET /workspaces/{wid}`
- `GET /workspaces/{wid}/boards`, `GET /boards/{id}`
- `GET /boards/{id}/columns` (sem colunas: uma coluna implícita)
- `GET /boards/{id}/cards`, `GET /cards/{id}`
- `GET /cards/{id}/checklists`, `GET /checklists/{id}/items`
- `GET /healthz`, `GET /readyz`
- Endpoints de capability não suportada respondem **501 `capability-unsupported`**, nunca 404 mudo.

**L2 (acrescenta)**
- `POST/PATCH/DELETE` de boards, columns (se `columns=true`), cards, checklists, items; `POST /cards/{id}/move`, `POST /columns/{id}/move`, `POST /items/{id}/move`
- ETag em GET; `If-Match` obrigatório em PATCH/DELETE (428/412)
- Paginação por cursor (`limit`, `cursor`, `next_cursor`, `has_more`)
- `Idempotency-Key` em todo POST (capability `idempotency`)
- Erros `application/problem+json` (RFC 9457) com os slugs do contrato
- Labels, comments, attachments (por referência), dependencies, custom fields: opcionais, por capability
- Token via OAuth2 client_credentials (`token_endpoint` no discovery)

**L3 (acrescenta)**
- `GET /workspaces/{wid}/changes` (feed com `seq` monotônico)
- `external_refs` aceitos na criação e no PATCH, único por `(system,id)` no workspace (409 `conflict`)
- Tombstones retidos (>= 7 dias, padrão 30)
- `GET|POST /webhook-subscriptions` e demais rotas de subscription; entrega CloudEvents assinada (`Akanban-Signature`)
- Header `Akanban-Origin` em escritas e `akanbanorigin` nos eventos e no feed

## 3. Passo a passo

### L1
1. Publique o discovery (exemplo na seção 4).
2. Implemente autenticação Bearer (JWT RFC 9068 verificado: assinatura, `exp`, `nbf`, `iss`, `aud`, `alg` em allowlist; `alg=none` rejeitado). Tenant e identidade vêm **só do token**.
3. Mapeie seus dados para o modelo (seção 6) e exponha os `GET` com paginação por cursor.
4. Respeite o escopo `board:read` e o grant por board: sem grant, **404** (anti-enumeração).
5. Rode a suíte com `-level 1`.

### L2
1. Gere ids opacos e imutáveis no servidor (recomendado UUIDv7).
2. Mantenha `version` inteiro que incrementa a cada mudança; ETag forte `"<version>"`.
3. PATCH como JSON Merge Patch (RFC 7396). Sem `If-Match`: 428 `precondition-required`; divergente: 412 `version-conflict` com a representação atual em `current`.
4. Campos somente leitura (`id`, `version`, `created_at`, `updated_at`, `created_by`, `deleted_at`, `workspace_id` de card, tenant) enviados pelo cliente: **422 `validation-error`** com `errors[].pointer`. Nunca ignore em silêncio e nunca aplique.
5. Idempotency-Key: armazene (client, tenant, método+path, chave) -> resposta por >= 24h. Replay idêntico devolve a mesma resposta com `Idempotent-Replayed: true`; corpo diferente: 422 `idempotency-key-reuse`; em voo: 409 `idempotency-in-progress` + `Retry-After`.
6. Rank: use fractional index base62; o cliente nunca grava rank, usa `POST .../move`.
7. DELETE vira tombstone; GET de tombstone responde 404; conteúdo pessoal é apagado na hora.
8. Rate limit com `RateLimit-*` e 429 com `Retry-After`.
9. Rode a suíte com `-level 2`.

### L3
1. Persista o evento no **mesmo commit** da mudança (outbox durável). Nunca publique em memória.
2. Alimente o feed `/changes` com `seq` monotônico por workspace.
3. Implemente subscriptions e o worker de entrega (retry exponencial com jitter, DLQ, circuit breaker; ver spec de eventos).
4. Aceite `external_refs` e o header `Akanban-Origin`; propague `akanbanorigin`.
5. Rode a suíte com `-level 3 -strict`.

## 4. Discovery

```bash
curl -s https://ferramenta.example.test/.well-known/akanban
```

```json
{
  "protocol": "akanban",
  "versions": ["0.1.0"],
  "implementation": {"name": "minha-ferramenta", "version": "1.4.2"},
  "base_path": "/akanban/v1",
  "token_endpoint": "https://ferramenta.example.test/oauth/token",
  "auth": ["oauth2_client_credentials"],
  "level": 1,
  "capabilities": {"columns": false, "checklists": true, "labels": false, "dates": true,
    "comments": false, "custom_fields": false, "webhooks": false, "sync": false,
    "idempotency": false, "etag": false, "rank": "none", "external_refs": false, "write": false},
  "limits": {"page_max": 200, "title_max": 500}
}
```

Preencha as capabilities que não aparecem acima com `false` (a lista completa está em `spec/`). O endpoint de uma capability `false` responde 501.

## 5. Autenticação

```bash
curl -s -X POST https://ferramenta.example.test/oauth/token \
  -d grant_type=client_credentials -d client_id=$CLIENT_ID -d client_secret=$CLIENT_SECRET -d scope=board:read
```

- Escopos: `board:read` e `board:write`. Escrita **não implica** leitura: peça os dois.
- Negado por escopo: 403 `insufficient-scope` com `WWW-Authenticate: Bearer error="insufficient_scope", scope="board:write"`.
- Sem token: 401 `unauthenticated` com `WWW-Authenticate: Bearer`.
- Segredo só em servidor; nunca em bundle de browser. Use BFF.
- `X-Tenant-Id` forjado deve ser **ignorado**.

## 6. Mapeamento típico

| Sua ferramenta tem | akanban |
|---|---|
| lista de tarefas plana (to-do) | 1 Board, 1 coluna implícita, 1 Card por tarefa **ou** 1 Card + 1 Checklist (`title: ""`) + Items |
| checklist dentro de um card | Checklist + ChecklistItems (`text`, `done`) |
| kanban com colunas | Board + Columns (`category` todo/doing/done/cancelled) + Cards |
| etiquetas/tags | Labels (`label_ids`) |
| prioridade própria | `priority` (`none|low|normal|high|urgent`); mapeie os níveis mais próximos |
| campo livre | CustomField; se não suportado, guarde em `extensions` |
| VTODO (iCalendar/CalDAV) | Card com `due_at`/`completed_at`; `STATUS` -> `category` da coluna implícita |

### Degradação: ferramenta só-checklist, sem colunas
- Declare `columns: false`. `GET /boards/{id}/columns` devolve **exatamente uma** coluna `{implicit: true}`; `POST`/`DELETE` de coluna: 501.
- Mapeie `done` do seu item para `category` `done` quando houver ponte para uma ferramenta com colunas.
- Campos que você não suporta: descarte na sua ponta e **preserve no lado rico** (`extensions`/`external_refs`). O sincronizador nunca apaga no lado rico por ausência no lado pobre.

## 7. Exemplos curl

Listar cards com paginação:

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  "https://ferramenta.example.test/akanban/v1/boards/$BID/cards?limit=50&cursor=$CURSOR"
```

Criar card idempotente:

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -H "Idempotency-Key: $(uuidgen)" -H "Akanban-Origin: minha-ferramenta" \
  -d '{"column_id":"'$CID'","title":"Revisar proposta","external_refs":[{"system":"minha-ferramenta","id":"t-123"}]}' \
  "https://ferramenta.example.test/akanban/v1/boards/$BID/cards"
```

Atualizar com concorrência otimista (merge patch):

```bash
curl -s -i -X PATCH -H "Authorization: Bearer $TOKEN" -H "If-Match: \"3\"" \
  -H "Content-Type: application/merge-patch+json" -d '{"priority":"high"}' \
  "https://ferramenta.example.test/akanban/v1/cards/$ID"
```

Mover (o cliente nunca escreve rank):

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -H "Idempotency-Key: $(uuidgen)" \
  -d '{"column_id":"'$DONE'","after_id":"'$OUTRO'"}' "https://ferramenta.example.test/akanban/v1/cards/$ID/move"
```

Criar subscription de webhook:

```bash
curl -s -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"url":"https://receptor.example.test/akanban","event_types":["*"]}' \
  "https://ferramenta.example.test/akanban/v1/webhook-subscriptions"
# o campo "secret" volta UMA vez: guarde em cofre.
```

## 8. Receptor de webhook (receita)

Cabeçalhos: `Akanban-Signature: t=<unix>,v1=<hex>[,v1=<hex>]`, `Akanban-Event-Id`, `Akanban-Delivery-Id`, `Akanban-Attempt`. `v1 = hex(HMAC-SHA256(secret, t + "." + raw_body))`.

```text
handler(request):
  raw = request.raw_body                      # bytes EXATOS, antes de parsear
  hdr = parse(request.header["Akanban-Signature"]) # t, lista de v1
  if falta t ou nenhum v1:                    return 400
  if abs(now() - t) > 300:                    return 400   # anti-replay
  esperado = hex(HMAC_SHA256(secret, t + "." + raw))
  if nenhum v1 em hdr onde constant_time_equal(v1, esperado):  return 401
  # (durante rotação, tente cada segredo ativo)
  id = request.header["Akanban-Event-Id"]
  if dedupe_store.seen(id):                   return 200   # reentrega: sem reprocessar
  persistir(evento) e dedupe_store.add(id, ttl >= 24h)  # atomicamente
  enfileirar para processamento assíncrono
  return 200                                  # responder em < 10 s
```

Regras: comparação em tempo constante; o mesmo evento chega de novo com **mesmo `id`**, nova assinatura e `Akanban-Attempt` maior; a ordem não é garantida (use `akanbanseq`/`version`). Há uma implementação pronta e vetores de teste: pacote `conformance/sigverify` e `spec/test-vectors/webhook-signature.json`.

## 9. Receita de sync (L3)

```text
estado: cursor (persistido), base[(resource,id)] = último estado sincronizado

loop:
  page = GET /workspaces/{wid}/changes?cursor=cursor&limit=200
  se 410 cursor-expired: ressincronizar do zero (sem cursor), reconciliar por diferença
  para cada item (em ordem de seq):
    se item.origin == SELF: pular                     # anti-loop
    aplicar upsert/delete ao lado local de forma idempotente por (resource,id,version)
  cursor = page.next_cursor (persistir DEPOIS de aplicar)
  se !has_more: dormir/aguardar webhook como gatilho

escrita local -> remoto:
  enviar com header "Akanban-Origin: SELF", If-Match = versão base
  se 412: re-GET; merge 3-way (base, local, remoto); PATCH de novo
```

Conflito, em ordem: campo mudado só de um lado aplica; dos dois com valores diferentes, vence a autoridade do campo (`field_authority` do par); sem autoridade, last-writer-wins por `updated_at` (empate pela ordem lexicográfica de `system`), e o perdedor entra no log de conflito. Listas (labels, assignees) mesclam por conjunto. O `rank` é do board anfitrião configurado no par.

Ligação entre espelhos: ao criar no outro lado, grave `{system: <outro>, id: <id-do-outro>}` em `external_refs` do recurso local e vice-versa. Consulte por `?external_ref=<system>:<id>`.

Ao ressincronizar do zero, itens locais ligados por `external_ref` que não vieram são candidatos a delete: **nunca apague sem confirmação** (modo conservador).

## 10. Armadilhas

- Tratar `email` ou telefone como id: ids são opacos; PII fora do núcleo.
- Calcular rank no cliente: use `move`.
- Ignorar `If-Match`: sem ele, 428.
- Ignorar silenciosamente campo read-only: o correto é 422.
- Parsear o JSON antes de verificar a HMAC: verifique o corpo bruto.
- Confiar em `X-Tenant-Id`: nunca; tenant sai do token.
- Responder 403 para recurso de outro tenant: o correto é 404 sem corpo revelador.
- Publicar evento fora da transação da mudança: perde evento em crash.
- Eco no sync: sem `Akanban-Origin`/`akanbanorigin`, dois espelhos entram em loop.
- Apagar do lado rico por ausência no lado pobre.
- Sanitizar markdown só no cliente: sanitize ao renderizar, sempre.
- Hospedar anexo no protocolo: anexos são referência (`url`), o binário nunca trafega.
- Alvo SSRF em webhook: rejeite IP privado, link-local e metadata em produção.
- Segredo de webhook em log.

## 11. Rodando a suíte contra a sua ferramenta

1. Crie clientes de teste: `rw`, `ro` (só `board:read`), `other_tenant` (rw em outro tenant) e, para L2+, `no_grant` (rw sem grant ao board de teste).
2. Escreva o `conf.json` (modelo em `conformance/conf.example.json`):

```json
{"base_url":"https://staging.ferramenta.example.test",
 "clients":{"rw":{"client_id":"...","client_secret":"..."},"ro":{"client_id":"...","client_secret":"..."},
            "other_tenant":{"client_id":"...","client_secret":"..."}},
 "webhook_receiver":{"listen":"127.0.0.1:0","public_url":"https://tunel.example.test"}}
```

3. Execute: `go run ./conformance/cmd/akconform -config conf.json -level 2 -json out.json -md out.md`.
4. Leia o relatório: cada check tem id estável `AK-<CAP>-NNN`, capacidade, resultado PASS/FAIL/SKIP e a referência à seção da spec. Em FAIL vêm o request e o response resumidos, sem segredos. SKIP vem com o motivo (capability não declarada). Exit code 0 somente sem FAIL; `-strict` também falha SKIP de capability do nível pedido.
5. A suíte cria dados num board dedicado com prefixo `akconf-` e limpa ao final (melhor esforço). **Nunca aponte para produção** com dados reais; use ambiente de teste.

## 12. Registrando-se

Escolha um identificador estável de ferramenta em `external_refs.system`: minúsculo, `[a-z0-9._-]`, sem versão (`example-crm`, `trello`, `example-tasks`). Ele é o seu `Akanban-Origin` e o `akanbanorigin` dos eventos. Registre-o no catálogo de sistemas do repositório (abra PR em `spec/` ou combine com o mantenedor); duplicidade de `system` quebra o anti-loop. Ao ficar conforme, anexe o relatório JSON da suíte e o hash do commit testado.

## 13. Checklists de conformidade

### L1
- [ ] Discovery em `/.well-known/akanban` sem auth, com `level`, `capabilities` e `limits` coerentes
- [ ] `write=false` e nenhuma rota de escrita ativa (405/501 conforme o caso)
- [ ] Bearer verificado (assinatura, exp, nbf, iss, aud, alg em allowlist; `alg=none` rejeitado)
- [ ] Tenant só do token; `X-Tenant-Id` ignorado
- [ ] GET de workspaces, boards, columns (coluna implícita se sem colunas), cards, checklists, items
- [ ] Paginação por cursor com `limit` clampado em `page_max` e `X-Page-Limit`
- [ ] Cursor adulterado: 400 `invalid-cursor`
- [ ] Sem grant ao board: 404; sem token: 401 com `WWW-Authenticate`; sem escopo: 403
- [ ] Erros em `application/problem+json` com `type` `urn:akanban:problem:*`, `code`, `trace_id`
- [ ] Capability desligada: 501 `capability-unsupported`
- [ ] `/healthz` e `/readyz` sem auth
- [ ] Nenhuma PII fora do núcleo (e-mail, telefone, IP) nas respostas

### L2 (inclui L1)
- [ ] CRUD de board, column (se declarado), card, checklist, item
- [ ] ETag forte em GET; PATCH/DELETE sem `If-Match` -> 428; divergente -> 412 com `current`
- [ ] PATCH como merge patch (RFC 7396)
- [ ] Campo read-only/mass assignment -> 422 com `errors[].pointer`
- [ ] `Idempotency-Key`: replay, reuse (422), em voo (409), retenção >= 24h
- [ ] 201 com `Location` e `ETag` na criação
- [ ] `move` com rank fractional; cliente nunca grava rank; empate desempata por id
- [ ] DELETE como tombstone: 204 idempotente, GET do tombstone 404, conteúdo pessoal apagado
- [ ] `RateLimit-*` em toda resposta; 429 com `Retry-After`
- [ ] 413 corpo grande; 422 título/descrição acima do limite
- [ ] Markdown sanitizado ao renderizar
- [ ] Dependência: sem laço e sem ciclo (422 `dependency-cycle`), se declarada
- [ ] Teste de matriz de acesso por rota (anônimo, sem escopo, privilegiado, burla), M == N

### L3 (inclui L2)
- [ ] `/changes` com `seq` monotônico, `high_watermark`, cursor retomável, ressincronização completa
- [ ] 410 `cursor-expired` além da retenção de tombstones (>= 7 dias)
- [ ] `external_refs` aceitos, únicos por (system,id), filtro `?external_ref=`
- [ ] `Akanban-Origin` aceito e propagado em `akanbanorigin` (eventos e feed)
- [ ] Subscriptions: CRUD, `rotate-secret`, `ping`, `deliveries`, secret devolvido uma vez
- [ ] Envelope CloudEvents structured com `akanbanseq`, `akanbanworkspace`, `akanbanorigin`
- [ ] Assinatura `Akanban-Signature` HMAC-SHA256 verificável por implementação independente; várias `v1` na rotação
- [ ] Entrega at-least-once via outbox na mesma transação; reentrega com mesmo event id, novo `t`
- [ ] Retry com backoff e jitter, DLQ visível, circuit breaker por subscription
- [ ] Rejeita alvo de webhook privado/metadata em produção (SSRF)
- [ ] Sobe e responde `/healthz` sem o banco; desligamento gracioso sem perda
- [ ] Relatório da suíte `-level 3 -strict` sem FAIL anexado

## 14. Exemplo: CRM com ordem densa e status fixo (adapter)

Modelo de um CRM hipotético (detalhe informativo em `spec/16-exemplo-crm-ordem-densa.md`). Fatos: **dois boards por tenant** (projetos e tarefas), sem `board_id` nativo (o adapter sintetiza `crm-projects:<tenant>` e `crm-tasks:<tenant>`; no fio, ids sem `:`, §5.15.2; workspace = tenant); colunas de projetos **mutáveis** (`padrao` ∈ `''|backlog|andamento|revisao|concluido`, `fechada`); tarefas com `status` fixo `a_fazer|fazendo|feito` (read-only); ordem inteira **densa** reescrita `0..n-1` a cada move (em tarefas o escopo é tenant + status, global; filtro por projeto é só vista); API de move absoluta `{coluna_id, ordem}` / `{status, ordem}`; RLS; soft delete `apagado_em`; ids opacos com prefixo (`pcol_`, `prj_`, `tar_`); delete `RESTRICT` (coluna com cards, card com dependentes); **sem eventos nativos**; sem checklist. Restrição: contrato público do CRM inalterado; rotas internas inalcançáveis entre sistemas.

| CRM | akanban | Nota |
|---|---|---|
| tenant | Workspace | |
| projetos / tarefas | Board `crm-projects:<tenant>` / Board `crm-tasks:<tenant>` | `columns_mutable` **por board**: `true` / `false` |
| colunas de projeto (`padrao`, `fechada`) | Column (`category` + `role` + `is_terminal`) | `backlog`→todo/backlog; `andamento`→doing/in_progress; **`revisao`→doing + `role=review`**; `concluido`→done/done; `''`→doing/`null`; `fechada`→`is_terminal=true` |
| projetos | Card | `apagado_em` -> tombstone |
| tarefas (`status`) | Card em coluna fixa | `a_fazer/fazendo/feito` -> `todo/doing/done` (`feito` `is_terminal`); vínculo ao projeto em `extensions` |
| `ordem` inteira densa | `rank` (`dense-integer`, `rank_stability=derived`) | `2·ordem+1` em base62 de largura 8 (§4.9) |
| move `{coluna_id, ordem}` / `{status, ordem}` | `POST …/move` com `position` | `move_position=true`; `Akanban-Expected-Order-Revision` -> `409 order-conflict` |
| delete `RESTRICT` | `409 column-not-empty` / `409 has-dependents` | `?move_cards_to` / `?cascade=true` |
| `responsavel_id` | `assignees[].principal_id` | id opaco, sem PII |

Pontos de decisão (resolvidos na spec):
- **Correções do CRM de exemplo 2**: ordem `derived` é monotônica (densa só no destino; origem com lacunas; `Akanban-Reordered-Columns` = origem E destino); `order_revision` é **string opaca** (hash sha256 truncado da lista ordenada de ids vivos recalculado na leitura; corrida residual sem CAS na origem); `has-dependents`/`cascade`/`move_cards_to` são política do host e não atômicos na opção A; tenant vem da credencial verificada (quem traduz para o header de tenant do CRM é componente confiável do CRM, nunca a ferramenta parceira); `description_format=plain` com `description_max=5000`; ids `tnt_…` opacos. Decisão A vs B: do mantenedor do CRM.
- **Ordem densa é `derived`**: um move reescreve a coluna; o adapter devolve `Akanban-Reordered-Columns` e, em L3, `reorder`/`column.reordered`. Cliente sem feed relê a coluna (§4.11).
- **Sem eventos**: o adapter é **L2+polling** (`updated_since` estrito + `include_deleted`); **não é L3** até haver outbox no CRM (§7.13, §7.14).
- **Checklist**: opcional; `checklists=false` e os endpoints respondem 501.

**Onde o adapter roda é decisão do mantenedor do CRM** (spec/16 §16.9):
- **Opção A**: adapter no lado da ferramenta parceira, falando com a API pública **existente** do CRM com uma **credencial externa nova** (rotas internas não são alcançáveis entre sistemas).
- **Opção B**: superfície pública `/akanban/v1` no CRM (rota nova), servida por adapter interno.
- **Pendências do mantenedor do CRM**: (1) tipo de credencial; (2) mapeamento `team_id` (ferramenta parceira) ↔ `tenant` (CRM); (3) outbox no CRM para eventos.
