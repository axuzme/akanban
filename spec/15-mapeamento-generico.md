# Capítulo 15 — Mapeamento genérico: ferramenta de tarefas típica → akanban (apêndice informativo)

> Este capítulo é **informativo**. Mostra como o modelo de uma ferramenta de tarefas "típica" (boards, colunas, tarefas, checklists, etiquetas, campos personalizados) mapeia para o akanban e quais lacunas costumam aparecer. Os nomes de tabelas e campos da coluna "Ferramenta" são **ilustrativos**, não de um produto específico.

## §15.1 Hierarquia

| Ferramenta | akanban |
|---|---|
| organização → equipe → projeto (opcional) → quadro | **Workspace** = a equipe (unidade de isolamento de dados). Um "projeto" intermediário sem equivalente vira `extensions["x-vendor.project_id"]` do Board. |
| quadro (`boards`) | **Board** |
| coluna/estágio (`columns`) | **Column** |
| tarefa (`tasks`, com tarefa-pai opcional) | **Card** (com `parent_card_id`) |
| estados de workflow (`statuses`) | Fonte da `category` da Column; estados sem coluna ligada ficam em extensão |

O **tenant** do akanban corresponde à fronteira de isolamento que o host usar na credencial verificada (§9.6, §10).

## §15.2 Tabela campo a campo

### Board

| Ferramenta | akanban | Notas |
|---|---|---|
| `id` | `id` | |
| `team_id` | `workspace_id` | |
| `name`, `description` | `name`, `description` | |
| `deleted_at` | tombstone | Ver §15.4. |
| contador otimista | `version` | |
| `created_at`, `updated_at` | idem | |
| capa, ícone, permissões derivadas por usuário | `extensions["x-vendor.board.*"]` | Permissão por usuário não é dado do protocolo. |
| — | `archived` | **Lacuna comum**: default `false`. |

### Column

| Ferramenta | akanban | Notas |
|---|---|---|
| `id`, `board_id`, `name` | idem | akanban exige nome único case-insensitive por board. |
| `position int` | `rank` | Ver §15.5. |
| `color` | `color` | Paleta fechada (§2.5). |
| `is_done` | `category=done` | |
| estado de workflow ligado à coluna | `category` | Categorias a mais que as quatro do akanban (`todo/doing/done/cancelled`) **degradam** para `doing`, preservando a original em `extensions["x-vendor.status_category"]`. |
| — | `wip_limit` | **Lacuna comum**. |

Regra: quando a ferramenta mantém `status` e `column_id` em sincronia, o akanban expõe só a coluna; a `category` é derivada do status ligado.

### Card

| Ferramenta | akanban | Notas |
|---|---|---|
| `id`, `board_id`, `column_id` | idem | |
| `parent_task_id` | `parent_card_id` | Verificar o limite de profundidade (`max_subcard_depth`). |
| `title`, `description` | idem | `description_format` = `markdown` (padrão). |
| `position` (decimal) | `rank` | Ver §15.5. |
| `priority` | `priority` | Host sem `none` rejeita `none` com 422 (§2.10.1). |
| `status` | **`category` da coluna** | Não há campo `status` no akanban; motivo de cancelamento etc. vão para `extensions`. |
| `start_at`, `due_at`, `is_all_day` | `start_at`, `due_at`, `all_day` | |
| `completed_at` | `completed_at` | Derivado, só leitura. |
| `version` | `version` | Se a ferramenta responde 409 em versão vencida, o akanban exige **412** com `If-Match`; o adapter traduz. |
| lixeira | tombstone | Ver §15.4. |
| ícone, capa, coautores | `extensions["x-vendor.*"]` | |

### Checklist e ChecklistItem

| Ferramenta | akanban | Notas |
|---|---|---|
| checklist plana ligada direto à tarefa | **uma** Checklist `title:""` por cartão | `id` sintetizado e estável (ex.: `"<card_id>.checklist"`). |
| `text`, `is_done`, `position` | `text`, `done`, `rank` | |
| — | `done_at`, `assignee`, `due_at` do item | **Lacunas comuns**. |
| várias checklists | — | Capability `checklists` com restrição "uma por cartão" (criar segunda → `409 conflict`). |

### Label, Custom field, Dependency, Assignee, Comment, Attachment

- **Label**: `UNIQUE(board_id,name)` case-sensitive conflita com a exigência case-insensitive do akanban em hosts já populados; `card.label_ids` liga os dois.
- **Custom field**: tipos ausentes (`checkbox`, `url`) simplesmente não são declarados em `capabilities.custom_fields.types`. Opções sem id estável exigem `id` determinístico gerado pelo adapter (renomear o rótulo perde a identidade).
- **Dependency**: mapeamento direto (`task_id`→`card_id`, `depends_on_task_id`→`depends_on_card_id`; unicidade, auto-referência e ciclo conforme §2.11 → `422 dependency-cycle`).
- **Assignee**: usuário → Principal `kind:user`; assignee externo → `kind:external` (dado pessoal de terceiro: capítulo 12).
- **Comment**: direto (`author_id`→`author.principal_id`); anexos de comentário viram Attachment do cartão com extensão apontando o comentário.
- **Attachment**: o akanban exige `url` `https` absoluta que o cliente autorizado abra; o adapter emite link assinado de curta duração e nunca expõe chave interna de storage.

## §15.3 Eventos e checklists

| Evento da ferramenta | Evento akanban | Observação |
|---|---|---|
| `task.created` / `updated` / `moved` / `deleted` | `card.created` / `updated` / `moved` / `deleted` | |
| `task.restored` | `card.created` (nova aparição) | akanban não tem restore (§5.9.7). |
| `task.commented` | `comment.created` | |
| compartilhamento, espelhos, lote | extensão ou N eventos | O akanban não tem evento de lote; o adapter expande. |

O akanban exige **outbox durável** e `akanbanseq`; o adapter produz o outbox a partir do mesmo `commit` da mudança. A checklist plana é representada por **uma** checklist `title:""` por cartão (§15.2).

## §15.4 Exclusão, lixeira e tombstone

Ferramentas com **lixeira restaurável** divergem do akanban, que exige que `DELETE` **apague o conteúdo pessoal** imediatamente (§12.4) e não oferece restauração. Decisão típica do adapter:

- Item **na lixeira** é **invisível** ao akanban (`404`), sem evento.
- `DELETE` do akanban executa a exclusão **definitiva**, com apagamento de conteúdo, produzindo o tombstone e o evento `card.deleted`.
- A purga automática da lixeira também emite o tombstone.
- **Lacuna**: o sincronizador não vê a ida à lixeira como exclusão; só a purga é propagada.

## §15.5 Ordenação e extensões

- Ferramentas com `position int` ou decimal "por média" esbarram em precisão. O akanban usa `rank` string base62 (capítulo 4).
- Caminho recomendado: coluna `rank text COLLATE "C"` com índice `(board_id, column_id, rank, id)`, preenchida pelo rebalanceamento (§4.7.2) a partir da ordem atual e mantida pelo `between` (§4.4). `position` permanece durante a transição.
- Alternativa sem migração: adapter `dense-integer` que converte a ordem de leitura em ranks sintéticos de largura fixa (§4.9) — aceitável para L1/L2, não para L3. Hosts assim declaram `rank_stability=derived` e cumprem §4.11.

Itens sem equivalente no núcleo ficam em `extensions` com chave em reverse-DNS do fornecedor ou prefixo `x-` (§1.7.1), por exemplo registro de tempo (`x-vendor.time_entries`), recorrência, observadores, capa. Templates, compartilhamento externo e roadmap ficam **fora** do akanban.

**Nota sobre espelhos internos.** Grupos de tarefas espelhadas dentro do **mesmo** sistema (N ≥ 2) não cabem em `external_refs`, que admite uma ref por `system` e serve a vínculos **entre sistemas** (§3.2.1, §3.2.4). Represente-os por extensão do fornecedor (por exemplo `x-vendor.mirror` com `{group_id, sync_fields}`); o vínculo com **outra ferramenta** usa `external_refs` normalmente.

## §15.6 Lacunas comuns (resumo)

1. Sem `rank` string; migrar (§15.5).
2. Sem `archived` em boards; sem `wip_limit`.
3. Checklist sem `done_at`, `assignee`, `due_at` do item; só uma checklist por cartão.
4. Labels: unicidade case-sensitive; sem `version`/`updated_at`.
5. Custom fields: sem `checkbox`/`url`; opções sem id.
6. `priority none` inexistente.
7. Conflito de versão responde 409 (akanban exige 412 + `If-Match`).
8. Sem `Idempotency-Key`, `/changes`/`akanbanseq`/outbox, `external_refs`.
9. Lixeira restaurável vs. tombstone com apagamento (§15.4).
10. Anexos sem `https` absoluto.
11. Limites de tamanho não declarados (o akanban declara `limits`).
12. Subtarefas com posição separada da posição normal.

Nível alcançável a curto prazo: **L2** (após rank, 412/If-Match e idempotência); L3 depende de outbox, feed e `external_refs`.
