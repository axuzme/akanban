# Capítulo 14 — Conformidade

## §14.1 A suíte `conformance/`

A suíte (`conformance/`, Go, somente stdlib) é o executor de referência dos requisitos deste documento. Ela fala com um host por HTTP e produz relatório por capacidade em JSON e Markdown.

```text
go run ./conformance/cmd/akconform -config conf.json [-level 3] [-json out.json] [-md out.md] [-only cap] [-strict] [-stress]
```

- Biblioteca: `conformance/runner`. Verificador de assinatura reutilizável: `conformance/sigverify` com `Verify(secret, header, body, now, tolerance)`.
- Vetores: `spec/test-vectors/webhook-signature.json`.
- A suíte cria seus próprios dados num board de teste dedicado, prefixa nomes com `akconf-` e limpa ao final (best-effort). Nunca imprime segredos.

## §14.2 Ids de checks

- §14.2.1 Cada check tem id estável `AK-<CAP>-NNN` (por convenção) onde `<CAP>` é a capacidade (`DISC`, `CRUD`, `ETAG`, `IDEM`, `PAGE`, `ERR`, `MASS`, `RANK`, `WH`, `SYNC`, `CAPS`, `AUTHZ`, `LIM`, `PRIV`, `CHK`, `LBL`, `CF`, `DEP`, `ATT`, `CMT`, `COL`, `SUB`, `POLL`) e `NNN` é sequencial de 3 dígitos.
- §14.2.2 A convenção de id é **informativa**; o que é estável é o id publicado pela suíte. Ids nunca são reutilizados com outro significado.
- §14.2.3 Cada check referencia a seção normativa (`§x.y.z`) e traz: descrição, capacidade, nível mínimo.

Convenção de atribuição (informativa) de capítulo → capacidade:

| Capítulo / seção | `<CAP>` |
|---|---|
| §8 | `DISC`, `CAPS` |
| §2, §5.5, §5.6 | `CRUD`, `COL`, `CHK`, `LBL`, `CF`, `DEP`, `ATT`, `CMT`, `SUB` |
| §5.4 | `ETAG` |
| §5.7 | `IDEM` |
| §5.3 | `PAGE` |
| §5.8 | `ERR` |
| §5.6.4 | `MASS` |
| §4 (inclui §4.11–§4.14: `rank_stability`, `position`, `order_revision`) | `RANK` |
| §7.13 (polling) | `POLL` |
| §6 | `WH` |
| §7 | `SYNC` |
| §9, §10 | `AUTHZ` |
| §11 | `LIM` |
| §12 | `PRIV` |

## §14.3 Resultados e regra "declarado ⇒ testado"

| Resultado | Significado |
|---|---|
| **PASS** | Requisito cumprido. |
| **FAIL** | Capability **declarada** e requisito não cumprido, ou incoerência de discovery. |
| **SKIP** | Capability **não declarada** (com motivo registrado), ou pré-condição indisponível (ex.: `-stress` ausente). |

- §14.3.1 Exit code 0 somente se nenhum FAIL. `-strict` falha também em SKIP de capability de nível pedido por `-level`.
- §14.3.2 Para capability não declarada, a suíte afirma que o endpoint responde `501 capability-unsupported` (§8.6) — isso é PASS (não SKIP) do check de ausência.
- §14.3.3 O relatório de FAIL inclui request/response resumidos **sem segredos** (tokens, `client_secret`, `secret` de subscription mascarados).

## §14.4 Cobertura mínima da suíte

Discovery coerente; CRUD de cada recurso declarado; ETag/If-Match (428/412); idempotência (replay, reuse, em voo); paginação (limit/clamp, cursor, estabilidade com inserção concorrente, cursor adulterado); erros RFC 9457 (content-type e campos); mass assignment; rank/move estável (seletor único `before_id`/`after_id`/`position`; `position` absoluto; `order-conflict` por `Akanban-Expected-Order-Revision`; em host `rank_stability=derived`, `Akanban-Reordered-Columns` e, com feed, `reorder`/`column.reordered`); `column-not-empty` e `has-dependents` (com `move_cards_to`/`cascade`); polling (`updated_since` estrito e ordem `(updated_at,id)`, `include_deleted`) quando `polling=true`; `Board.columns_mutable` por board; webhooks (assinatura verificada com HMAC independente, timestamp fresco, at-least-once com falha induzida do receptor, event id estável, `akanbanseq`, ping); anti-replay do receptor (replay, skew, assinatura adulterada, segredo errado); sync (feed ordenado, cursor retomável, tombstone, ressincronização, `410`, conflito 412→GET→merge→200, `Akanban-Origin`, `external_ref` filtro e unicidade); capacidades (501); authz (anônimo, token malformado/expirado/`alg=none`, escopo, outro tenant, sem grant, `X-Tenant-Id` forjado, método trocado); limites (413, 422, 429 em `-stress`); privacidade (DELETE zera conteúdo).

## §14.5 O que significa "conforme"

- §14.5.1 Um host é **conforme ao nível N** quando, sob configuração com credenciais `rw`, `ro`, `other_tenant` (e `no_grant`, quando o host suporta grants por board), a suíte executada com `-level N` termina **sem FAIL**, e o `level` declarado no discovery é ≥ N com capabilities coerentes (§8.4).
- §14.5.2 **L1**: discovery coerente; autenticação e authz de leitura; GETs de §5.12 nível L1; paginação; erros; capacidades ausentes → 501; escrita → 501.
- §14.5.3 **L2**: L1 + CRUD de cada recurso declarado, ETag, idempotência, mass assignment, rank/move, limites, privacidade (exclusão de conteúdo). **L2+polling** (§7.14): L2 + checks `POLL`; sem checks de feed/webhook.
- §14.5.4 **L3**: L2 + webhooks, anti-replay, sync, tombstones, `external_refs`.
- §14.5.5 A conformidade é uma afirmação **datada e versionada**: relatório JSON com `protocol_version`, `implementation`, data, nível, e resultado por check.
- §14.5.6 Ser conforme **não** certifica segurança de produção: a suíte é necessária, não suficiente (pentest independente continua recomendado).
- §14.5.7 O servidor de referência MUST passar 100% da suíte L3, sem SKIP de capability que ele declara.

## §14.6 Divergência entre texto e artefatos

Quando `openapi.yaml`, `asyncapi.yaml`, `schemas/` e a suíte divergirem do texto: (1) o texto prevalece; (2) registra-se defeito; (3) o artefato divergente é corrigido em PATCH (§1.3.1) sem alterar o texto.

## §14.7 Matriz de acesso do host

Além da suíte externa, cada host MUST ter, internamente, o teste de matriz de §9.7 derivado do inventário de `openapi.yaml`, com gate M == N (rota nova sem linha na matriz quebra o CI).
