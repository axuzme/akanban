# Changelog

Formato: [Keep a Changelog](https://keepachangelog.com/pt-BR/1.1.0/); versionamento [SemVer 2.0.0](https://semver.org/lang/pt-BR/).

## [0.1.0] — 2026-11-14 (renomeado em 2026-11-15)

### Alterado (renomeação para akanban, quebra; rascunho não publicado, sem bump)
Nome **akanban**, licença **MIT-0**.

| Antes | Depois |
|---|---|
| Board Protocol / BP | akanban |
| `/bp/v1` | `/akanban/v1` |
| `/.well-known/board-protocol`, `"protocol": "board-protocol"` | `/.well-known/akanban`, `"protocol": "akanban"` |
| headers `BP-*` | `Akanban-*` |
| atributos CloudEvents `bpseq`, `bporigin`, `bpworkspace` | `akanbanseq`, `akanbanorigin`, `akanbanworkspace` |
| ids de check `BP-<CAP>-NNN` | `AK-<CAP>-NNN` |
| `urn:bp:problem:<slug>` | `urn:akanban:problem:<slug>` |
| extensões OpenAPI `x-bp-*` | `x-akanban-*` |
| env `BP_*` | `AKANBAN_*` |
| CLIs `bpconform`, `bpserver`; prefixo de fixture `bpconf-` | `akconform`, `akserver`, `akconf-` |

### Domínio dos schemas (pendente)
Todo `$id` usa o placeholder **provisório** `https://akanban.dev/schemas/v1/...`. O domínio definitivo de publicação dos schemas é **decisão do mantenedor** e ainda não foi tomada; quando for, basta trocar o prefixo em `spec/schemas/*.json`, `spec/openapi.yaml` e `scripts/validate-examples.mjs`.

### Licença
- Licença **MIT-0** (`LICENSE`); vale para código, schemas, spec e exemplos.

### Adicionado
- Primeira versão da especificação normativa (capítulos 0 a 14), mapeamentos informativos (capítulos 15 e 16).
- Modelo: Workspace, Board, Column, Card, Checklist, ChecklistItem, Label, Comment, Attachment (por referência), Dependency, CustomField, Principal.
- Níveis L1/L2/L3; discovery em `/.well-known/akanban`.
- `rank` por fractional index base62; `rank` `dense-integer` para adapters; `columns_mutable`.
- REST com keyset, ETag/If-Match, Merge Patch, Idempotency-Key, RFC 9457, tombstones.
- CloudEvents, webhooks com HMAC-SHA256 (`Akanban-Signature`), at-least-once, DLQ, circuit breaker.
- Sync bidirecional com changes feed, 3-way merge e anti-loop `Akanban-Origin`.
- Privacidade (LGPD), segurança, conformidade.

### Revisão do CRM de exemplo (rascunho)
Revisão contra o modelo real de um CRM de exemplo, incorporada **in-place** na `0.1.0` (ainda rascunho; sem bump de versão). Contexto: dois boards por tenant (projetos com colunas mutáveis; tarefas com status fixo), ordem inteira densa reescrita `0..n-1`, move absoluto `{coluna_id, ordem}`/`{status, ordem}`, sem eventos nativos, ids opacos prefixados, delete RESTRICT.
- **Column** ganha `is_terminal`, `role` (`backlog|in_progress|review|done`, informativo; `revisao` ⇒ `category=doing` + `role=review`) e `order_revision` (§2.5). **Board** ganha `columns_mutable` read-only por board (§2.4.3).
- **`rank_stability`** `stable|derived` (§4.11): em `derived` o move pode alterar o rank de irmãos sem `version++`; obrigações `Akanban-Reordered-Columns`, `op:"reorder"` no feed (§7.7.2.8) e evento `column.reordered` (§6.3). Escopo da ordem do card passa a `(board, coluna)`; filtros são vistas (§4.14).
- **`position`** absoluto (0-based) no `move`, exatamente um-de `before_id|after_id|position` (§4.6.2, §4.12); capability `move_position`; `Akanban-Expected-Order-Revision` e `409 order-conflict` (§4.13).
- **`polling`** (§7.13): `updated_since` estrito (`>`) com ordem `(updated_at,id)`, `include_deleted`; **L2+polling** não é L3 (§7.14).
- **RESTRICT**: slugs `column-not-empty` e `has-dependents` (`?cascade=true`) (§5.9.8–§5.9.9); `order-conflict`; ids opacos (§5.15).
- `rank=dense-integer`: ordem 0-based (`2·ordem+1`) e reescrita `0..n-1` (§4.9).
- Cap. 16 reescrito (hoje "Exemplo: CRM com ordem densa e status fixo"; o cap. 15 virou mapeamento genérico): modelo real, duas opções de lugar do adapter (A lado da ferramenta parceira / B `/akanban/v1` no CRM) como **decisão do mantenedor do CRM**, com pendências (tipo de credencial, `team_id`↔tenant, outbox no CRM).
- Ainda **não refletido** na suíte/servidor de referência (Go): o texto prevalece (§14.6). Os artefatos máquina-legíveis foram atualizados (ver abaixo).

### Correções do CRM de exemplo 2 (rascunho, in-place na 0.1.0)
Decisões finais após conferir o cap. 16 contra o CRM de exemplo.
- **C1** Ordem em `derived` é **monotônica**, não necessariamente densa: o move reescreve `0..n-1` só na coluna **destino**; a **origem** fica com lacunas, sem toque. `Akanban-Reordered-Columns` lista origem E destino; o feed emite `reorder` também para a origem (§4.11.2, §4.11.6, §4.11.7, §4.9.2).
- **C2** `order_revision` passa de inteiro a **string opaca** (schemas `column`, `event-data`, `change-item`, `problem`; header `Akanban-Expected-Order-Revision`; ext `current_order_revision`; openapi, asyncapi e exemplos). Forma recomendada: sha256 truncado (16 bytes, hex) da lista ordenada de ids vivos, recalculado na leitura; contador também é válido; consumidores não assumem monotonia (§4.13.1). Limitação registrada: corrida residual entre verificação e escrita em derived/L2 sem CAS na origem, só fecha com `If-Match` nativo (§4.13.5).
- **C3** `has-dependents`, `cascade` e `move_cards_to` são **política do host/adapter**, não atômicos na opção A (falha parcial retentável e idempotente); `column-not-empty` bate com o CRM (§5.9.8, §5.9.9).
- **C4** Tenant deriva da credencial verificada, nunca de header do cliente; na opção A quem traduz para o header de tenant do CRM é componente confiável do CRM, nunca a ferramenta parceira (§9.6.3, §10.2.1a).
- `description_format` plain-only no CRM: `limits.description_max=5000`, markdown vira texto literal, host devolve `plain` (§2.6.3, §16.7.3). Ids `tnt_…` opacos; formato `~` aceito (§16.7.5). Decisão §16.9 fica com o mantenedor do CRM.
- **Impacto Go:** suíte e servidor de referência ainda tratam `order_revision` como inteiro e densidade como obrigatória; ajustar em tarefa própria.

### Provisório
- Namespace de `type` de CloudEvents (`akanban.v1.*`).

### Política
- Série `0.x`: mudanças incompatíveis podem ocorrer em MINOR com aviso.
