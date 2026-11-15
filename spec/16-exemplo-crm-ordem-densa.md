# Capítulo 16 — Exemplo: CRM com ordem densa e status fixo → akanban (apêndice informativo)

> Informativo. Exemplo de adapter para um CRM hipotético ("o CRM") que tem **dois boards por tenant**, colunas mutáveis em um e status fixo no outro, ordem em inteiro denso e nenhum evento nativo. A integração se faz por **ADAPTER** que fala akanban por cima do modelo existente, sem mudar o contrato público do CRM. Os nomes (`crm.*`, prefixos de id) são **ilustrativos**.

## §16.1 Modelo de origem (fatos do CRM)

| Conceito do CRM | Estrutura |
|---|---|
| Boards | **Dois por tenant**: projetos e tarefas. Não há `board_id` nativo. |
| Colunas de projetos | **mutáveis**; `padrao` ∈ `''`\|`backlog`\|`andamento`\|`revisao`\|`concluido`; `fechada` (bool). |
| "Projetos" | tabela de projetos (`coluna_id`, `ordem` inteiro denso). |
| Tarefas | tabela de tarefas: `status` fixo ∈ `a_fazer`\|`fazendo`\|`feito` (**somente leitura** como coluna), `responsavel_id`, `projeto_id`, `ordem`. |
| Ordem | Inteiro **denso**: todo move reescreve `0..n-1` da coluna destino. Em tarefas o escopo da ordem é **tenant + status, global**; filtrar por projeto é só uma vista. |
| Move (API do CRM) | Absoluto: `{coluna_id, ordem}` (projetos) / `{status, ordem}` (tarefas). |
| Soft delete | `apagado_em` |
| Isolamento | RLS por tenant |
| Eventos | **nenhum** nativo |
| IDs | Opacos com prefixo (`pcol_`, `prj_`, `tar_`). |
| Delete | Coluna com cards: `RESTRICT`. Card com dependentes: `RESTRICT`. |
| Checklist | inexistente |

## §16.2 Tabela CRM → akanban

| CRM | akanban | Explicação |
|---|---|---|
| (tenant do CRM) | **Workspace** | Workspace = tenant. |
| (projetos do tenant) | **Board** `crm-projects:<tenant>` | Id **sintetizado** pelo adapter (o CRM não tem `board_id`). `columns_mutable=true`. Nome lógico `crm-projects:<tenant>`; no fio o id respeita o charset de §1.5.1 (sem `:`), ex.: `crm-projects~<tenant>` (§5.15.2). |
| (tarefas do tenant) | **Board** `crm-tasks:<tenant>` | Id sintetizado (nome lógico `crm-tasks:<tenant>`; no fio `crm-tasks~<tenant>`). `columns_mutable=false` (colunas fixas, §16.4). |
| colunas de projetos | **Column** (board de projetos) | `category`, `role`, `is_terminal` conforme §16.3. `pcol_*` vira id opaco. |
| projetos | **Card** (board de projetos) | `column_id` = `coluna_id`. |
| tarefas | **Card** (board de tarefas) | Coluna fixa por `status`; `projeto_id` vira `parent_card_id` ou `extensions["x-crm.projeto_id"]` (decisão do adapter; subcards exigem o projeto no outro board, o que o akanban não permite — ver §16.4). |
| `tarefas.responsavel_id` | `assignees[]` | Principal `kind:user` com id opaco e `display_name`. Sem e-mail/telefone. |
| `apagado_em` | **tombstone** (`deleted_at`) | `DELETE` do akanban ⇒ exclusão lógica + apagamento de conteúdo pessoal (§12.4). Itens já `apagado_em` sem purga ficam invisíveis (404). |
| RLS | tenant do token | O adapter define o contexto de RLS a partir da claim `tenant` verificada, nunca de cabeçalho. |
| `ordem` (inteiro denso) | `rank` | `rank="dense-integer"`, `rank_stability="derived"` (§4.9, §4.11). |
| ids `pcol_`/`prj_`/`tar_` | `id` opaco | O cliente akanban MUST NOT parsear o prefixo (§5.15). |
| demais campos | `extensions["x-crm.*"]` | Preservados, sem perda. |

## §16.3 Colunas de projetos: `padrao`/`fechada` → `category` + `role` + `is_terminal`

As colunas de projeto são mutáveis e carregam duas informações independentes: o **padrão** (`padrao`) e o indicador **fechada**. O akanban as representa por três campos da Column (§2.5): `category` (degradação entre ferramentas), `role` (o "padrão", informativo) e `is_terminal` (a coluna "fechada").

| `padrao` | `category` | `role` | Observação |
|---|---|---|---|
| `backlog` | `todo` | `backlog` | |
| `andamento` | `doing` | `in_progress` | |
| `revisao` | `doing` | `review` | **Decisão:** `revisao` **não** ganha `category` própria; é `doing` e a nuance fica em `role=review`. `category` continua o eixo de degradação (4 valores fechados). |
| `concluido` | `done` | `done` | |
| `''` (sem padrão) | `doing` | `null` | |

- §16.3.1 `fechada=true` ⇒ `is_terminal=true`, **independente** de `padrao` (pode haver coluna fechada com `category=done` ou `cancelled`, ou até `doing` quando o CRM assim configurou). `is_terminal` não deriva de `category` nem de `role`.
- §16.3.2 `role` é **informativo**: não substitui `category`, não afeta `completed_at` (§2.6.4 continua pela `category=done`). Valor desconhecido de `padrao` ⇒ `role=null` + `extensions["x-crm.padrao"]` com o valor original.
- §16.3.3 Mapeamento inverso (akanban → CRM, na criação/edição de coluna por cliente akanban): `role` → `padrao` quando presente; senão deduz de `category` (`todo`→`backlog`, `doing`→`andamento`, `done`→`concluido`); `is_terminal` → `fechada`; `cancelled` sem equivalente ⇒ `padrao=''` + `fechada=true` + `extensions` registrando o cancelamento (nunca perda silenciosa).

## §16.4 Board de tarefas: status fixo, read-only

O status de tarefa é fixo (3 estados), exposto no board `crm-tasks:<tenant>` com `columns_mutable=false`:

| `status` | Coluna | `category` | `is_terminal` |
|---|---|---|---|
| `a_fazer` | "A fazer" | `todo` | false |
| `fazendo` | "Fazendo" | `doing` | false |
| `feito` | "Feito" | `done` | **true** |

- §16.4.1 `POST`/`PATCH`/`DELETE`/`move` de coluna nesse board ⇒ `501 capability-unsupported` (§8.3: `columns_mutable` é **por board**, `Board.columns_mutable` sobrepõe a capability global). Mover **tarefas** entre as três colunas continua permitido.
- §16.4.2 Como `columns_mutable` é por board (e não só por host), um único host expõe o board de projetos mutável e o de tarefas fixo; a capability global declara o que o host **suporta**, o board declara o **efetivo**.
- §16.4.3 Escopo da ordem de tarefa: a ordem vive em `(tenant, status)` global, ou seja, `(board, coluna)` no akanban (§4.2). Listar tarefas por projeto (`parent_card_id` ou filtro por extensão) é uma **vista** cuja ordem relativa deriva da ordem global da coluna (§4.14). O vínculo com o projeto é preservado em `extensions["x-crm.projeto_id"]` quando não puder ser `parent_card_id` (cards de boards distintos; `parent_card_id` exige o mesmo board, §2.6.2.2).

## §16.5 Ordem: inteiro denso → `rank` derivado; moves absolutos ↔ `position`

- §16.5.1 **Leitura:** `rank = base62_fixed_width_8(2·ordem + 1)`, com `ordem` 0-based (§4.9.1). Ímpar e base par ⇒ nunca termina em `'0'`.
- §16.5.2 **`rank_stability="derived"`** (§4.11): a ordem é reescrita `0..n-1` **somente na coluna destino** em toda movimentação (C1); a coluna **origem** fica com **lacunas**, sem toque (ranks e ordem relativa preservados). Os irmãos do destino mudam de `rank` **sem `version++`**. A ordem é monotônica, não necessariamente densa (§4.11.6). `Akanban-Reordered-Columns` lista origem E destino. O adapter MUST devolver `Akanban-Reordered-Columns` no response do move e, em L3 com feed, emitir `op:"reorder"`/`column.reordered`; em L2+polling o cliente relê a coluna (§4.11, §7.13).
- §16.5.3 **Move:** o CRM é absoluto; o akanban aceita `position` (§4.12). A tradução é direta:

| akanban (`POST /cards/{id}/move`) | CRM |
|---|---|
| `{column_id, position}` (projeto) | `PUT …/mover {coluna_id, ordem}` com `ordem = position` |
| `{column_id, position}` (tarefa; coluna fixa por status) | `{status, ordem}` com `ordem = position` |
| `{before_id}` / `{after_id}` | adapter resolve o vizinho para a `ordem` do CRM e reescreve `0..n-1` na transação |
| `{column_id}` (nenhum seletor) | fim da coluna: `ordem = n` (contagem da coluna destino já sem o card) |

- §16.5.4 `move_position=true`. Cliente que usa `position` SHOULD enviar `Akanban-Expected-Order-Revision` (§4.13); divergência ⇒ `409 order-conflict`. O `order_revision` é **string opaca** (C2, resposta 2): o adapter usa o **hash** (sha256 truncado, 16 bytes hex) da lista ordenada de ids vivos da coluna, recalculado na leitura (§4.13.1); consumidores não assumem monotonia. **Limitação:** a verificação do header e a escrita do move não são atômicas porque a origem não tem CAS (§4.13.5); a corrida residual só fecha com `If-Match` nativo na origem.

## §16.6 Exclusão: RESTRICT ↔ `column-not-empty` / `has-dependents`

| CRM | akanban |
|---|---|
| Delete de coluna com cards (`RESTRICT`) | `409 column-not-empty` (§5.9.8); `?move_cards_to=<column_id>` move antes de excluir (transação) |
| Delete de card com dependentes (`RESTRICT`) | `409 has-dependents` (§5.9.9); `?cascade=true` tombstona dependentes/arestas |
| `apagado_em` | tombstone (§5.9) |

## §16.7 Eventos, polling e nível

O CRM **não tem eventos nativos** (sem outbox). Consequência (decisão do contrato, §7.14):

- §16.7.1 O adapter é **L2 + polling** (`level=2`, `polling=true`, `sync=false`): listagens aceitam `updated_since` (estritamente `updated_at > valor`) e `include_deleted=true` (tombstones a partir de `apagado_em`), ordenadas por `(updated_at, id)` (§5.11, §7.13). **Não é L3** (L3 exige o feed, §8.4).
- §16.7.2 Para chegar a L3 o CRM precisa de **outbox durável** na mesma transação da mudança (`seq` por workspace, `akanbanseq`, feed `/changes` com `reorder`, webhooks). Pendência do mantenedor do CRM (§16.9).
- §16.7.3 Sem `external_refs` nativo: o adapter guarda o vínculo em tabela própria (`external_refs` L3 exige coluna dedicada). Sem `version` nativo: contador no adapter (ETag exige contador estável). Sem ETag/`Idempotency-Key`: implementados no adapter (tabela de idempotência). `description_format` do CRM é `plain` (TEXT ≤ 5000): `limits.description_max=5000`, sem conversão; markdown enviado chega como texto literal e o host devolve `description_format:"plain"` (degradação documentada, não é erro; §2.6.3).

- §16.7.4 **Sem seletor** no move ⇒ fim da coluna (confirmado). `feito` ⇔ `completed_at` (derivado; **sair** de `done` LIMPA `completed_at`). Tombstones via `include_deleted` + `(updated_at, id)` funcionam porque o delete atualiza `updated_at` (confirmado).
- §16.7.5 **Ids:** o formato `~` do id sintetizado de board é aceito; ids de tenant `tnt_…` (`[A-Za-z0-9_-]`) são **opacos**: não derive nada deles.

## §16.8 Checklist opcional

O CRM não tem checklists ⇒ `capabilities.checklists=false` ⇒ `/checklists*`, `/items*` ⇒ `501 capability-unsupported`. Na sincronização, o lado rico (a outra ferramenta) preserva seus itens; o CRM nunca os apaga por ausência (§7.10.4).

## §16.9 Onde o adapter entra: duas opções, DECISÃO DO MANTENEDOR DO CRM (em aberto)

> Decisão A vs B registrada como pendência do mantenedor do CRM. As respostas C1-C4 abaixo valem para ambas. **C3** (política do host/adapter): `409 has-dependents` e `?cascade=true` podem ser aceitos pela origem por ser soft delete; `cascade` e `move_cards_to` são sequências **não atômicas** na opção A (falha parcial retentável e idempotente); `column-not-empty` bate com o CRM (erro de coluna com projetos). **C4**: o tenant deriva da credencial verificada (claim/escopo), nunca de header do cliente; na opção A, quem traduz para o header de tenant do CRM é componente confiável do CRM, nunca a ferramenta parceira.


Esta spec **não** escolhe. As duas opções são conformes ao akanban:

| | **A. Adapter no lado da ferramenta parceira** | **B. Superfície pública `/akanban/v1` no CRM** |
|---|---|---|
| Onde roda | Na ferramenta parceira (ex.: junto ao sync), como cliente da API pública **existente** do CRM. | Dentro do CRM: rota **nova** `/akanban/v1/…`, servida por adapter interno sobre o modelo atual. |
| Credencial | **Credencial externa nova** no CRM para integração (a definir o tipo). | Credencial akanban padrão (OAuth2 client credentials, capítulo 9) emitida pelo IdP do CRM. |
| Rotas internas do CRM | **Inalcançáveis** entre sistemas; não podem ser usadas. | Não usado externamente; o adapter o consome por dentro. |
| Efeito no CRM | Mínimo (só a credencial). Polling pelo lado da ferramenta parceira. | O CRM expõe e opera um contrato novo; é o caminho para L3 (outbox no CRM). |
| Conformidade | A suíte roda contra o adapter (que fala akanban com o lado da ferramenta parceira). | A suíte roda contra o CRM. |

**Pendências do mantenedor do CRM** (bloqueiam a implementação, não a spec):

1. **Tipo de credencial** de integração (OAuth client credentials por tenant, API key de integração, outro).
2. **Mapeamento `team_id` (ferramenta parceira) ↔ `tenant` (CRM)**: quem o mantém, onde vive e como é verificado; o tenant do token akanban deve derivar dele (nunca de cabeçalho).
3. **Outbox no CRM** para eventos (hoje sem eventos ⇒ L2+polling); é o que habilita L3.

**Nunca perda silenciosa**: qualquer campo do CRM sem equivalente no akanban é preservado em `extensions["x-crm.*"]`; qualquer campo akanban sem equivalente no CRM é recusado com `501 capability-unsupported`, nunca descartado.
