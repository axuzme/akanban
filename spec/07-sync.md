# Capítulo 7 — Sincronização bidirecional (capability `sync`, L3)

## §7.1 Modelo de espelho

- §7.1.1 A sincronização é feita por um **sincronizador** (cliente akanban) que lê e escreve em dois hosts, A e B, mantendo **espelhos**: cada recurso sincronizado existe nos dois lados e é ligado por `external_refs` (capítulo 3).
- §7.1.2 O sincronizador mantém, por par de recursos, o **último estado sincronizado** (`base`), usado no 3-way merge (§7.5). O `base` é estado do sincronizador, não do host.
- §7.1.3 O sincronizador MUST ser idempotente e retomável (cursor persistido). Falha parcial não pode gerar duplicata: a ligação é gravada por `external_refs` com unicidade (§3.3).
- §7.1.4 O sincronizador SHOULD preferir webhooks para latência e MUST usar o feed (`/changes`) como fonte de verdade para não perder eventos.

```mermaid
sequenceDiagram
  participant A as Host A
  participant S as Sincronizador
  participant B as Host B
  A-->>S: webhook card.updated (akanbanorigin=null, akanbanseq=10)
  S->>A: GET /cards/a1 (estado atual)
  S->>S: 3-way merge (base, A, B)
  S->>B: PATCH /cards/b1 (If-Match, Akanban-Origin: A_sync)
  B-->>S: 200 (version=7)
  B-->>S: webhook card.updated (akanbanorigin=A_sync)  # ignorado
  S->>S: atualiza base
```

## §7.2 Pré-requisitos

- Ambos os lados declaram `external_refs=true`, `etag=true`, `idempotency=true`; ao menos um lado `webhooks=true` ou feed `sync=true`, ou — como **degradação** — `polling=true` (§7.13). Lado só com polling NÃO é L3 (§7.14).
- O lado que não declara `sync` pode participar como "pobre" por **polling** REST + `updated_since` (§7.13; degradação §7.10). Com `polling=true` e `include_deleted` há tombstones dentro da retenção; sem eles, o sincronizador MUST tratar a ausência como "desconhecida", não como exclusão.

## §7.3 Criação e vinculação

1. Recurso novo detectado em A (sem ref para `B`): criar em B com `external_refs:[{system:"A", id:<id-em-A>, url?}]`.
2. Com a resposta (id em B), `PATCH` em A (com `If-Match`) para acrescentar `{system:"B", id:<id-em-B>}` em `external_refs` (arrays substituem: ler, mesclar, enviar).
3. Se o passo 2 falhar, o próximo ciclo reconcilia procurando em B por `external_ref=A:<id>` (filtro §3.5) antes de criar de novo — evitando duplicata.
4. Todas as escritas do sincronizador MUST enviar `Idempotency-Key` determinística (por exemplo, hash de `(par, id-origem, version)`), tornando o passo 1 repetível.

`system` do sincronizador em cada lado: o valor configurado do par (`Akanban-Origin`, §7.9).

## §7.4 Origem da verdade por campo (tabela normativa)

Por padrão **a ferramenta que CRIOU o recurso é dona de `id`, `created_at`, `created_by`**; ambas editam o resto; `rank` é do **board "anfitrião"** configurado no par; `completed_at` é **derivado**. O par declara `field_authority` em sua configuração.

| Campo | Autoridade padrão | Observação |
|---|---|---|
| `id`, `created_at`, `created_by` | Criador | Nunca sincronizados para o outro lado (cada lado tem os seus). |
| `version`, `updated_at` | Cada host (local) | Nunca copiados. |
| `title`, `description`, `description_format` | Ambos (last-writer-wins) | |
| `priority`, `start_at`, `due_at`, `all_day` | Ambos | |
| `assignees` | Ambos; `field_authority` típico: ferramenta de pessoas | merge por conjunto (§7.5.4) |
| `label_ids`, `custom_fields` | Ambos | merge por conjunto / por chave |
| `column_id` / `category` | Ambos | via `category` quando colunas diferem (§7.10) |
| `rank` | **Board anfitrião** | o outro lado recebe posição relativa (§7.8) |
| `completed_at` | Derivado | recalculado por cada host; nunca escrito |
| `external_refs` | Específico de cada lado | cada lado conhece apenas os seus pares |
| `extensions` | Lado dono da chave | preservar |
| `archived` | Ambos | |

`field_authority` (exemplo de configuração do par, fora do protocolo):

```json
{ "field_authority": { "assignees": "example-crm", "rank": "example-tasks", "priority": "example-tasks" }, "host_board": "example-tasks" }
```

## §7.5 Resolução de conflito: 3-way merge

### §7.5.1 Detecção

Conflito é detectado por **`version`/ETag**: uma escrita com `If-Match` desatualizado recebe `412 version-conflict` com `current` (§5.4). O sincronizador também detecta divergência comparando `base` (estado anterior sincronizado) com o estado atual de cada lado.

### §7.5.2 Algoritmo por campo

Para cada campo `f` sincronizável, sendo `b = base[f]`, `a = A[f]` (atual em A), `c = B[f]` (atual em B):

| Caso | Resultado |
|---|---|
| `a == c` | `f = a` (nenhum conflito) |
| `a != b` e `c == b` | aplica `a` em B (mudou só A) |
| `c != b` e `a == b` | aplica `c` em A (mudou só B) |
| `a != b` e `c != b` e `a != c` | **conflito**: vence a **autoridade do campo** (`field_authority`); sem autoridade → **last-writer-wins** por `updated_at` do recurso (empate: ordem lexicográfica de `system`: o menor vence); o perdedor é gravado no **log de conflito** do sincronizador (campo, valores, tempos, decisão). |

### §7.5.3 Procedimento com 412

```mermaid
sequenceDiagram
  participant S as Sincronizador
  participant B as Host B
  S->>B: PATCH /cards/b1 If-Match "3" {title: X}
  B-->>S: 412 version-conflict (current v4)
  S->>B: GET /cards/b1 (já em current)
  S->>S: refaz 3-way (base, A, current B)
  S->>B: PATCH /cards/b1 If-Match "4" {campos resolvidos}
  B-->>S: 200 (v5)
```

O sincronizador MUST limitar tentativas (ex.: 5) com backoff + jitter; esgotado, registra conflito pendente e segue com os demais recursos.

### §7.5.4 Listas (merge por conjunto)

Para `label_ids`, `assignees` e chaves de `custom_fields` do tipo `multiselect`:

- `adicionados = (A \ base) ∪ (B \ base)`
- `removidos = (base \ A) ∪ (base \ B)` **exceto** o que foi re-adicionado por outro lado (um elemento removido em um lado e mantido/adicionado no outro **permanece**: "remoção só vale se removida e não re-adicionada")
- `resultado = (base ∪ adicionados) \ removidos'`, onde `removidos' = removidos \ re-adicionados`.

### §7.5.5 Exemplos

**Exemplo 1 — campo mudado de um lado só.** `base.title="Plano"`, A: `"Plano v2"`, B: `"Plano"` → aplica `"Plano v2"` em B.

**Exemplo 2 — conflito com autoridade.** `base.priority="normal"`, A: `"high"`, B: `"low"`; `field_authority.priority="example-tasks"` e A é o `example-tasks` → `high` em ambos; log registra a perda de `low`.

**Exemplo 3 — sem autoridade, LWW.** `base.due_at="2026-11-20"`, A (alterado às `10:00:05Z`): `2026-11-21`; B (alterado às `10:00:09Z`): `2026-11-22` → vence B (`updated_at` maior); empate exato → vence o menor `system` lexicográfico (`"example-crm"` < `"example-tasks"`).

**Exemplo 4 — listas.** `base.labels={a,b}`, A: `{a,b,c}` (adicionou `c`), B: `{a}` (removeu `b`) → `{a,c}`. Se B tivesse removido `b` e A **mantido** `b` (sem alteração), `b` é removido (só B alterou). Remoção seguida de re-adição no mesmo lado, com presença líquida igual ao `base`, é indistinguível de "inalterado"; nesse caso prevalece a remoção do outro lado.

## §7.6 Exclusão e tombstones

- §7.6.1 Exclusão em A é detectada pelo feed (`op:"delete"`) ou evento `*.deleted`. O sincronizador propaga `DELETE` em B (com `If-Match` da versão conhecida, ou `204` se já tombstone).
- §7.6.2 **Modo conservador (padrão em L3)**: exclusão propagada apenas quando **confirmada** pela autoridade (feed/evento explícito). Ausência em listagem NUNCA implica exclusão.
- §7.6.3 Conflito exclusão × edição: se B editou o recurso depois do `base` e A o excluiu, o sincronizador MUST NOT apagar sem confirmação; o par registra conflito `delete-vs-edit` e aplica a política do par (padrão: **manter a edição**, recriar em A com nova ref se necessário).
- §7.6.4 Tombstone do akanban carrega só `{id, resource, version, deleted_at}` (§5.9); o sincronizador resolve o par pelo `id` local, mantido em sua tabela de mapeamento (o tombstone MAY manter `external_refs` — não dado pessoal — para ajudar).
- §7.6.5 Exclusões por pedido de titular (LGPD) MUST ser propagadas em até 30 dias (SHOULD 72 h) (§12.5).

## §7.7 Changes feed

`GET /workspaces/{wid}/changes?cursor=&limit=` (escopo R, capability `sync`).

### §7.7.1 Formato

```json
{ "items":[
    { "seq": 1042, "resource":"card", "id":"card_01", "op":"upsert", "version":4,
      "at":"2026-11-14T12:30:00Z", "origin":"example-crm",
      "data": { "...representação completa do card..." } },
    { "seq": 1043, "resource":"card", "id":"card_02", "op":"delete", "version":9,
      "at":"2026-11-14T12:31:00Z", "origin":null,
      "data": { "id":"card_02", "deleted_at":"2026-11-14T12:31:00Z" } },
    { "seq": 1044, "resource":"column", "id":"col_01", "op":"reorder", "version":null,
      "at":"2026-11-14T12:32:00Z", "origin":"example-crm",
      "data": { "ordered_ids":["card_03","card_01","card_05"] } } ],
  "next_cursor":"opaque", "has_more": false, "high_watermark": 1043 }
```

### §7.7.2 Regras

- §7.7.2.1 `seq` é inteiro monotônico por workspace, **sem repetição**; a ordem do feed é por `seq` ascendente.
- §7.7.2.2 `seq` do feed = `akanbanseq` dos eventos de webhook (mesma fonte).
- §7.7.2.3 `high_watermark` = maior `seq` já confirmado no workspace; permite ao consumidor saber que alcançou o fim (`next_cursor` sem itens novos e `high_watermark` ≤ último `seq` visto).
- §7.7.2.4 Itens `upsert` trazem a representação **completa** (não parcial). Itens `delete` trazem `{id, deleted_at}`.
- §7.7.2.5 `op:"upsert"` cobre criação e atualização; o consumidor distingue por seu estado.
- §7.7.2.6 O feed MAY compactar: ao ler, múltiplas mudanças do mesmo recurso podem aparecer coalescidas na última (`seq` maior). O consumidor MUST ser idempotente por `(resource, id, version)`; duplicados são possíveis.
- §7.7.2.8 **`op:"reorder"`** (somente host `rank_stability=derived`, §4.11): `resource:"column"`, `id` = `column_id`, `version:null`, `data:{ordered_ids:[…]}` com **todos** os ids de cards da coluna, na nova ordem. Não é `upsert` nem `delete`: o consumidor MUST substituir a ordem local da coluna (§7.8.5) e MUST NOT tratar como conflito. O `seq` é o mesmo do evento `column.reordered`. Host `stable` não emite `reorder`; consumidor que desconhece `op` desconhecido MUST ignorá-lo e reler a coluna.
- §7.7.2.9 A idempotência do consumidor para `reorder` é por `(column, id, seq)`: reaplicar a mesma lista é inofensivo; o último `seq` vence.
- §7.7.2.7 A visibilidade do feed respeita os grants do cliente: itens de boards sem grant MUST NOT aparecer (e `high_watermark` reflete apenas progresso, sem vazar contagem).

### §7.7.3 Ressincronização completa

- §7.7.3.1 **Sem `cursor`** = ressincronização completa: o servidor emite o **snapshot lógico** como eventos sintéticos de `upsert` de todo o estado do workspace (autorizado) **mais** os tombstones retidos, e então continua com o fluxo incremental **sem perda** (o `high_watermark` do início do snapshot é o ponto de corte; mudanças posteriores aparecem depois).
- §7.7.3.2 Ordem do snapshot: **pais antes de filhos** — `workspace`, `board`, `label`, `custom_field`, `column`, `card` (raízes antes de subcards), `checklist`, `checklist_item`, `comment`, `attachment`, `dependency`.
- §7.7.3.3 O snapshot é paginado como qualquer feed; os `seq` dos itens sintéticos MAY ser o `seq` corrente do recurso (não reescrevem história).

### §7.7.4 Retenção e expiração

- §7.7.4.1 O servidor retém tombstones/feed por `limits.tombstone_retention_days` (**≥ 7**; default 30).
- §7.7.4.2 Cursor referente a ponto além da retenção → `410 cursor-expired`: o cliente MUST ressincronizar do zero (sem cursor).
- §7.7.4.3 Cursor adulterado → `400 invalid-cursor`.

### §7.7.5 Reconciliação após offline longo

Ao ressincronizar do zero, o sincronizador reconcilia por diferença: recursos locais ligados por `external_refs` que **não vieram** no snapshot são apenas **candidatos a delete**; em L3 conservador NUNCA apaga sem confirmação (§7.6.2).

## §7.8 Ordem (rank) no espelho

- §7.8.1 O `rank` de um lado NÃO é copiado ao outro. O sincronizador traduz a posição como **relativa**: ao inserir/mover em B, usa `before_id`/`after_id` do vizinho espelhado (o vizinho de A traduzido pelo mapeamento de ids) via `move` (§4.6).
- §7.8.2 Só o **board anfitrião** (§7.4) origina ordem; mudanças de `rank` no lado não anfitrião são ignoradas pelo sincronizador (não são conflitos).
- §7.8.3 Mudanças de `rank` por rebalanceamento (§4.7) MUST NOT gerar propagação (a ordem relativa não mudou).
- §7.8.4 Em hosts `dense-integer`, a posição é reconstruída pela listagem ordenada (§4.9).
- §7.8.5 **Reorder no consumidor** (host `rank_stability=derived`): ao receber `op:"reorder"`/`column.reordered`, o sincronizador substitui a ordem da coluna pelo `ordered_ids` (ids desconhecidos são ignorados; ids locais ausentes da lista vão ao fim, preservando a ordem relativa, e disparam releitura da coluna). Reordenação de irmãos NÃO é conflito nem edição de usuário e NÃO se repropaga como `move` ao outro lado (como §7.8.3). Só o item efetivamente **movido** (`card.moved`) é espelhado, via `before_id`/`after_id` ou `position` (§7.8.1). Sem feed, o sincronizador relê a coluna quando o `move` devolve `Akanban-Reordered-Columns` ou quando o `order_revision` (string opaca, comparada por igualdade) mudou (§7.13.4). O `reorder` vale também para a coluna **origem** do move (§4.11.7); o consumidor não assume densidade nem monotonia de `order_revision`.

## §7.9 Anti-loop: `Akanban-Origin`

- §7.9.1 Toda escrita do sincronizador MUST enviar `Akanban-Origin: <system>` (o `system` do sincronizador/par no destino, minúsculo, §3.2).
- §7.9.2 O servidor MUST propagar o valor em `akanbanorigin` dos eventos e em `origin` dos itens do feed. O cabeçalho é **informativo**: o servidor MUST NOT usá-lo para decisões de autorização.
- §7.9.3 O sincronizador MUST ignorar eventos/itens cujo `akanbanorigin`/`origin` == **self**.
- §7.9.4 `Akanban-Origin` com valor fora do formato de `system` MUST ser ignorado e tratado como ausente (a escrita prossegue, `akanbanorigin` = `null`).
- §7.9.5 Ping-pong de ecos indiretos (A→S→B→S→A): o `akanbanorigin` é preservado por saltos apenas no salto direto; para tripla (A,B,C), cada sincronizador usa `system` próprio por par e ignora só o seu; para quebrar ciclos mais longos, o sincronizador MUST também comparar `version`/conteúdo e não escrever quando o estado destino já é igual ao alvo (escrita sem diferença não gera `version++`, §2.17.3).

## §7.10 Degradação entre ferramentas (nunca perda silenciosa)

### §7.10.1 Colunas

- Se a ponta não declara `columns` (coluna implícita), o par mapeia por `category` (`todo/doing/done`) quando possível, ou usa a coluna implícita.
- Ponta rica → pobre: o cartão vai para a coluna implícita; a informação de coluna do lado rico é **preservada** (não alterada).
- Ponta pobre → rica: cartão entra na coluna padrão da `category` correspondente configurada no par.

### §7.10.2 Campos de capability ausente

- Campos de capability que a ponta não suporta são **descartados na ponta pobre** e **preservados** em `extensions`/`external_refs` ou no `base` do lado rico.
- **O sincronizador MUST NOT apagar no lado rico por ausência no lado pobre.** Campo ausente na ponta pobre NUNCA é lido como "limpar" no lado rico.
- Valor degradado (ex.: `priority none→normal`) NÃO é tratado como alteração originada no lado pobre: ao reler de volta o valor degradado, o sincronizador o compara com `degrade(base)` e não propaga.

### §7.10.3 Autoria e dados de pessoa

- `author`/`created_by` não são escrevíveis: comentários criados via sync pertencem ao principal do cliente; a autoria original SHOULD ser preservada em `extensions` (`akanban.original_author`) apenas como `display_name` + `external_refs` do principal (sem PII).
- Assignees sem mapeamento de Principal no outro lado: preservados em `extensions` (`akanban.unmapped_assignees`) no lado que não os conhece, e mantidos no `base`.

### §7.10.4 Checklists

Ferramentas sem `checklists` ignoram itens; o lado rico retém. Ferramentas com checklists planas (uma checklist `title:""`) recebem apenas os itens da primeira checklist; as demais ficam preservadas no rico.

## §7.11 Falhas e backpressure

- §7.11.1 `429`/`503`: respeitar `Retry-After`; backoff exponencial com jitter.
- §7.11.2 Sincronizador MUST aplicar *circuit breaker* por host e persistir cursores/estado para retomar sem perda.
- §7.11.3 Mensagens que falham de forma permanente (ex.: `422` por incompatibilidade) vão para uma fila de quarentena (DLQ) com motivo e `trace_id`; o restante segue.

## §7.12 Conformidade do sync

A suíte verifica, no lado servidor: feed ordenado e sem repetição de `seq`; cursor retomável; tombstone de delete; ressincronização completa; `410`/`400` de cursor; `412 → GET → merge → 200`; `Akanban-Origin` → `akanbanorigin`; filtro e unicidade de `external_ref` (§14.4). O comportamento do sincronizador (3-way merge) é validado por vetores de teste do projeto, fora do núcleo da suíte de servidor.

## §7.13 Modo polling (capability `polling`, sem feed)

Hosts sem eventos nativos (ex.: o CRM de exemplo) podem declarar `polling=true` em vez de `sync=true`. É um modo de **leitura incremental por estado**, sem `seq` nem `high_watermark`.

- §7.13.1 **Listagens aceitam** `updated_since` (RFC 3339; estritamente `updated_at > valor`) e `include_deleted=true` (tombstones) nos recursos `board`, `column`, `card` e `label` (§5.11). Com `updated_since`, a ordem é `(updated_at ASC, id ASC)` (§5.11.2).
- §7.13.2 **Marca-d'água do cliente:** como não há `high_watermark`, o cliente guarda o maior `updated_at` visto por listagem e a cada ciclo consulta `updated_since = marca − 1s` (**sobreposição de 1 s**) para não perder itens do mesmo instante; o consumidor é idempotente por `(id, version)`.
- §7.13.3 **Tombstones:** `include_deleted=true` os devolve dentro de `limits.tombstone_retention_days` (≥ 7). Cliente offline além da retenção ressincroniza do zero por listagem completa (sem `updated_since`) e reconcilia por diferença (§7.7.5).
- §7.13.4 **Reordenação** em host `derived` (também para a coluna **origem** de um move, cuja pertença mudou): o polling por `updated_since` NÃO enxerga mudança de rank de irmãos (§5.11.5). O cliente MUST reler a listagem de cards da coluna quando (a) o `move` que enviou devolver `Akanban-Reordered-Columns`, ou (b) o `order_revision` da coluna (lido em `updated_since` de colunas, cujo `updated_at` o servidor polling MUST avançar quando `order_revision` muda — exceção deliberada a §2.2, sem `version++`) tiver mudado desde a última leitura.
- §7.13.5 `polling=true` exige `external_refs`, `etag` e `idempotency` conforme §7.2 se o host quiser participar de sync.

## §7.14 L2+polling vs L3, e degradação sem eventos

- §7.14.1 **L3 exige o feed** (`sync=true`, `/changes`), `external_refs=true`, `tombstone_retention_days ≥ 7` e `webhooks=true` (§8.4). Um servidor `level=2` com `polling=true` é **"L2+polling"**: conforme a L2, **não** é L3 (a suíte não aplica checks de feed/webhook a ele).
- §7.14.2 Servidor sem eventos NÃO é L3. A degradação é documentada: latência = intervalo de polling; sem `akanbanorigin` por evento (anti-loop depende de comparação de estado, §7.9.5); reordenação por releitura (§7.13.4); exclusões só via `include_deleted` dentro da retenção.
- §7.14.3 O servidor de referência declara `sync=true` **e** `polling=true` (ambos os modos testados).
- §7.14.4 Ordem de preferência do sincronizador: feed (`sync`) > webhooks + polling de reconciliação > polling puro.
- §7.14.5 Caminho de L2+polling para L3: outbox durável na mesma transação da mudança, `akanbanseq`, `/changes`, webhooks assinados (caso do CRM de exemplo, §16.7).
