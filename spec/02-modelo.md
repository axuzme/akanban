# Capítulo 2 — Modelo de recursos

## §2.1 Visão geral e hierarquia

```mermaid
erDiagram
  WORKSPACE ||--o{ BOARD : contem
  BOARD ||--o{ COLUMN : tem
  BOARD ||--o{ CARD : tem
  COLUMN ||--o{ CARD : agrupa
  CARD ||--o{ CARD : subcards
  CARD ||--o{ CHECKLIST : tem
  CHECKLIST ||--o{ CHECKLIST_ITEM : tem
  BOARD ||--o{ LABEL : define
  BOARD ||--o{ CUSTOM_FIELD : define
  CARD ||--o{ COMMENT : tem
  CARD ||--o{ ATTACHMENT : referencia
  CARD ||--o{ DEPENDENCY : depende
  WORKSPACE ||--o{ PRINCIPAL : conhece
```

- §2.1.1 Todo recurso pertence a exatamente um Workspace, que pertence a exatamente um tenant (capítulo 10).
- §2.1.2 O cliente MUST NOT enviar `tenant`, `team` ou equivalente em nenhum corpo (§5.6.4).

## §2.2 Campos comuns (todo recurso persistido)

Aplicam-se a Board, Column, Card, Checklist, ChecklistItem, Label, Comment, Attachment, Dependency, CustomField e Workspace (este sem `external_refs` obrigatório). Principal tem `id`, `kind`, `display_name`, `external_refs`.

| Campo | Tipo | Obrig. | Mutável | Descrição / regras |
|---|---|---|---|---|
| `id` | string (§1.5.1) | sim (saída) | não | Gerado pelo servidor. Cliente NÃO envia em criação (422 se enviar). |
| `version` | inteiro ≥ 1 | sim (saída) | não (servidor) | Começa em 1; incrementa em **toda** mudança observável do recurso, inclusive mudança de `rank` por rebalanceamento (§4.7) e `external_refs`. ETag forte = `"<version>"`. |
| `created_at` | instante | sim (saída) | não | Fixado na criação. |
| `updated_at` | instante | sim (saída) | não | Atualizado em toda mudança que incrementa `version`. |
| `external_refs` | array de ExternalRef | não (default `[]`) | sim | §3. Máx. 16 itens. |
| `extensions` | objeto | não (default `{}`) | sim | §1.7. |
| `deleted_at` | instante | só em tombstone | não | Presente apenas na representação de tombstone (§5.9). |

Regras:

- §2.2.1 `version` MUST ser estritamente crescente por recurso e MUST NOT repetir valor após reversão de conteúdo (mudar de A para B e de volta A gera versões 2 e 3).
- §2.2.2 Dois GET sucessivos sem escrita intermediária MUST devolver o mesmo `version` e o mesmo `ETag`.
- §2.2.3 Campos somente-leitura enviados pelo cliente → `422 validation-error` com `errors[].pointer` (NUNCA ignorar em silêncio; NUNCA aplicar), ver §5.6.4.

## §2.3 Workspace

| Campo | Tipo | Obrig. | Mutável | Descrição |
|---|---|---|---|---|
| `id` | string | sim | não | |
| `name` | string 1..200 | sim | sim se `workspaces_write` | |
| `description` | string ≤ 2000 | não | sim se `workspaces_write` | |
| comuns | | | | §2.2 |

- §2.3.1 Workspace é, por padrão, somente leitura. `POST /workspaces` e `PATCH` exigem a capability `workspaces_write`; sem ela, `501 capability-unsupported`.
- §2.3.2 O tenant do token determina quais workspaces são visíveis; workspace de outro tenant ou sem grant → `404`.

## §2.4 Board

| Campo | Tipo | Obrig. | Mutável | Descrição / regras |
|---|---|---|---|---|
| `workspace_id` | id | sim | não | Imutável após criação. |
| `name` | string 1..200 | sim | sim | Não precisa ser único. |
| `description` | string ≤ 5000 | não | sim | |
| `columns_mutable` | bool | sim (saída) | **não** (read-only) | Se as colunas **deste** board podem ser criadas/alteradas/removidas/movidas. Sobrepõe a capability global `columns_mutable` (§8.3): a capability é o suporte/default do host; o board é o **efetivo** (§2.4.3). |
| `archived` | bool | não (default false) | sim | Board arquivado é legível; escrita em seus filhos MUST ser recusada com `409 conflict` (`detail` indica `board-archived`). |
| comuns | | | | |

- §2.4.1 Um Board SEM colunas (`columns=false`) expõe exatamente UMA coluna **implícita** (`implicit:true`), sintetizada, com `id` estável derivado do board (RECOMMENDED: `"<board_id>.implicit"`), `category` = `todo`, `name` = nome do board ou "Itens". A coluna implícita MUST ser idêntica entre chamadas.
- §2.4.2 Excluir um Board gera tombstones em cascata (eventos `deleted` para cada filho, §6.4.4).
- §2.4.3 `columns_mutable` por board: um host pode ter um board de colunas livres (`true`) e outro de colunas fixas (`false`, ex.: status `a_fazer|fazendo|feito` do CRM de exemplo, §16.4). Board com `columns=false` (coluna implícita) reporta `false`. Quando `false`, `POST`/`PATCH`/`DELETE`/`move` de coluna **daquele** board respondem `501 capability-unsupported`; a capability global `columns_mutable=false` força `false` em todos.

## §2.5 Column

| Campo | Tipo | Obrig. | Mutável | Descrição / regras |
|---|---|---|---|---|
| `board_id` | id | sim | não | |
| `name` | string 1..100 | sim | sim | Único por board, case-insensitive (409 `conflict`). |
| `rank` | string (§4) | sim (saída) | só via `move` | Cliente NÃO escreve. |
| `category` | enum `todo`,`doing`,`done`,`cancelled` | sim | sim | Semântica de estado do trabalho. Permite degradar entre ferramentas (§2.5.2). |
| `color` | string | não | sim | Token da paleta fechada (`slate gray red orange amber yellow lime green teal cyan blue indigo violet purple pink rose`) ou `#RRGGBB` (maiúsculas ou minúsculas aceitas; servidor SHOULD emitir minúsculas). |
| `wip_limit` | inteiro ≥ 1 | não | sim | Limite de cartões da coluna. O host MAY impor (recusando movimento com `409 conflict`) ou tratá-lo como informativo; deve ser consistente. |
| `implicit` | bool | sim | não | `true` só para coluna sintetizada (§2.4.1). Default `false`. |
| `is_terminal` | bool | não (default `false`) | sim | Coluna **encerrada** ("fechada"): cards nela são considerados encerrados. **Independente** de `category` (pode haver terminal com `category=done` ou `cancelled`; não-terminal com `done`). |
| `role` | enum `backlog`,`in_progress`,`review`,`done` ou `null` | não (default `null`) | sim | Papel **informativo** (o "padrão" da coluna). **Não substitui** `category` (que segue sendo o eixo de degradação e de `completed_at`). |
| `order_revision` | string opaca (1..128) | sim (saída) | **não** (servidor) | MUST mudar a cada mudança de **pertença ou ordem** da coluna (card entra, sai ou é reordenado) e MUST ser o mesmo se nada mudou; forma recomendada: sha256 truncado (hex) da lista ordenada de ids vivos, recalculado na leitura (§4.13.1). Sem monotonia. Base do controle de conflito do `position` (§4.13). Mudar só `order_revision` NÃO incrementa a `version` da coluna. |
| comuns | | | | |

- §2.5.1 Apenas uma coluna por board SHOULD ter `category=done` de forma "canônica"; hosts MAY ter várias. Mover um cartão para coluna `done` define `completed_at` (§2.6.4).
- §2.5.2 **Degradação por categoria**: uma ferramenta com 3 estados fixos mapeia `todo/doing/done`; `cancelled` é mapeado para `done` com `extensions` indicando cancelamento, ou para a coluna `done` quando não existir equivalente, sem perda (§7.10).
- §2.5.3 Colunas **fixas**: um host (ou um board, §2.4.3) MAY ter colunas pré-definidas imutáveis (`columns=true`, `columns_mutable=false`, §8.3). Nesse caso `POST /boards/{id}/columns`, `PATCH`, `DELETE` e `move` de coluna respondem `501 capability-unsupported`; `GET` funciona.
- §2.5.4 Excluir coluna com cartões → `409 column-not-empty` (RESTRICT, §5.9.8), salvo `?move_cards_to=<column_id>` (coluna do mesmo board, não a própria).
- §2.5.5 `role`, `is_terminal` e `category` são ortogonais. Exemplo CRM (§16.3): `revisao` ⇒ `category=doing`, `role=review`; coluna `fechada` ⇒ `is_terminal=true`. Consumidores que não conhecem `role`/`is_terminal` MUST ignorá-los (degradam por `category`).
- §2.5.6 `PATCH` de `is_terminal`/`role`/`category` em coluna não altera `completed_at` de cards existentes retroativamente; vale para movimentos seguintes (§2.6.4).

## §2.6 Card

| Campo | Tipo | Obrig. | Mutável | Descrição / regras |
|---|---|---|---|---|
| `board_id` | id | sim | não (use mover de board = fora do núcleo) | |
| `column_id` | id | sim (default: 1ª coluna `todo`) | via `move` ou PATCH | PATCH de `column_id` equivale a `move` sem posição (vai ao fim). |
| `parent_card_id` | id | não | sim | Subcard; capability `subcards`. Mesmo board; sem ciclo; profundidade ≤ `limits.max_subcard_depth` (422). |
| `title` | string 1..`title_max` | sim | sim | Default máx. 500. Sem quebras de linha (o host MAY substituí-las por espaço). |
| `description` | string ≤ `description_max` | não | sim | Default máx. 100000. |
| `description_format` | `plain`\|`markdown` | não (default `markdown`) | sim | Ver §2.6.3. |
| `rank` | string | sim (saída) | só `move` | Escopo: dentro de `(board_id, column_id, parent_card_id)`; ver §4.2. |
| `priority` | `none`,`low`,`normal`,`high`,`urgent` | não (default `normal`) | sim | Host sem `none` (ex.: uma ferramenta de tarefas típica) rejeita `none` com `422`; ver §2.10. |
| `start_at` | instante ou data | não | sim | §2.9. |
| `due_at` | instante ou data | não | sim | §2.9. |
| `all_day` | bool | não (default false) | sim | |
| `completed_at` | instante | não | **não** (derivado) | §2.6.4. |
| `assignees` | array de PrincipalRef | não | sim (substitui) | `{principal_id, display_name?}`. Ver §2.13. |
| `label_ids` | array de id | não | sim (substitui) | Labels do mesmo board. Sem duplicatas. |
| `custom_fields` | objeto `{field_id: valor}` | não | sim (merge patch por chave) | §2.12. |
| `created_by` | principal_id | sim (saída) | não | |
| comuns | | | | |

### §2.6.1 Estados

O "estado" do cartão é a `category` da sua coluna. Não há campo `status` separado no núcleo: simplifica o espelhamento (§7.10). Hosts com status independente da coluna (como `tasks.status` de uma ferramenta típica) mapeiam via coluna (ver §15.2).

```mermaid
stateDiagram-v2
  [*] --> todo
  todo --> doing: move para coluna doing
  doing --> done: move para coluna done (completed_at := agora)
  done --> doing: reabrir (completed_at := null)
  todo --> cancelled
  doing --> cancelled
  done --> todo: reabrir
  cancelled --> todo: reabrir
  todo --> [*]: DELETE (tombstone)
```

### §2.6.2 Invariantes

- §2.6.2.1 `column_id` MUST pertencer ao mesmo `board_id`.
- §2.6.2.2 `parent_card_id`, se presente, MUST referenciar cartão do mesmo board e não pode ser o próprio nem descendente (422 `validation-error` com `pointer:/parent_card_id`).
- §2.6.2.3 Um subcard SHOULD residir na mesma coluna que o pai quando o host o exige; senão, é livre. O host declara sua política em `implementation` (informativo); o cliente MUST NOT depender dela.
- §2.6.2.4 Excluir cartão com **dependentes** (subcards ativos OU outros cartões que dependem dele em `dependencies`) → `409 has-dependents` (RESTRICT, §5.9.9), a menos que `?cascade=true` (tombstona os subcards e as arestas de dependência, com eventos em cascata).
- §2.6.2.5 `label_ids`/`custom_fields` com ids de outro board → `422 validation-error`.

### §2.6.3 Descrição, Markdown e sanitização

- `description_format=markdown` significa CommonMark; hosts MAY suportar extensões GFM. O servidor MUST sanitizar ao **renderizar** e MUST NOT confiar em HTML embutido; clientes MUST sanitizar ao exibir (§13.6).
- `description_format=plain` (host sem markdown, p.ex. o CRM de exemplo): o host declara `limits.description_max` próprio (CRM de exemplo: **5000**) e **devolve sempre `description_format:"plain"`**. Markdown enviado a esse host é armazenado como **texto literal** (sem conversão) e a resposta traz `plain`: degradação documentada, **não é erro**. O cliente MUST tratar o formato devolvido como o efetivo.
- O texto armazenado MUST ser devolvido **como enviado** (sem reescrita), para não gerar falsos conflitos de sync.

### §2.6.4 `completed_at`

- Setado pelo servidor quando o cartão entra em coluna com `category=done`; limpo (`null`) ao sair de `done`. Cliente que envia `completed_at` → 422.
- Em hosts sem colunas (coluna implícita), `completed_at` não é derivável pelo núcleo e permanece ausente; esses hosts SHOULD expor colunas fixas (§2.5.3) quando precisam representar conclusão.

## §2.7 Checklist

| Campo | Tipo | Obrig. | Mutável | Descrição |
|---|---|---|---|---|
| `card_id` | id | sim | não | |
| `title` | string ≤ 200 | não (default `""`) | sim | Pode ser vazio. |
| `rank` | string | sim (saída) | não | Não há `move` de checklist na v0.1.0; a checklist é anexada ao fim na criação. Hosts MAY aceitar `before_id`/`after_id` na criação (§4.6.3). |
| comuns | | | | |

- §2.7.1 A **checklist plana** de uma ferramenta típica é representada por **uma** checklist com `title:""` por cartão (§15.3).
- §2.7.2 Limite de checklists por cartão: SHOULD ≥ 20.

## §2.8 ChecklistItem

| Campo | Tipo | Obrig. | Mutável | Descrição |
|---|---|---|---|---|
| `checklist_id` | id | sim | via `move` (`checklist_id`) | |
| `text` | string 1..`checklist_item_max` | sim | sim | Default máx. 1000. |
| `done` | bool | não (default false) | sim | |
| `done_at` | instante | não | **não** (derivado) | Setado quando `done` passa a true; limpo ao voltar a false. |
| `rank` | string | sim (saída) | via `move` | Escopo: dentro da checklist. |
| `assignee` | principal_id | não | sim | Um único responsável. |
| `due_at` | instante ou data | não | sim | Aceita `YYYY-MM-DD` (dia inteiro) ou instante RFC 3339, discriminado pelo formato (independe de `all_day` do cartão). |
| comuns | | | | |

- §2.8.1 Mover item entre checklists do mesmo cartão é permitido (`checklist_id` no move); entre cartões diferentes MUST ser `422`.
- §2.8.2 Alterar `done` MUST incrementar `version` do item e MUST NOT incrementar a `version` do cartão. Eventos do item usam `checklist_item.updated` (§6.4).

## §2.9 Datas e dia inteiro

- §2.9.1 Se `all_day=true`: `start_at`/`due_at` MUST ser `YYYY-MM-DD`; instante completo → `422`.
- §2.9.2 Se `all_day=false`: MUST ser instante RFC 3339.
- §2.9.3 Alterar `all_day` MUST vir junto de `start_at`/`due_at` compatíveis no mesmo PATCH, ou o servidor converte: `true→false` interpreta a data como `00:00:00Z`; `false→true` usa a data UTC do instante. A conversão MUST ser determinística e documentada; clientes SHOULD enviar valores explícitos.
- §2.9.4 Não há restrição `start_at ≤ due_at` (rascunhos); o host MAY aplicar `422` se declarar. O cliente MUST tolerar `start_at > due_at`.
- §2.9.5 Dia inteiro **não tem fuso**: a data é a mesma para todos os observadores (evita deslocamento de um dia em UTC−3).

## §2.10 Prioridade

- Enumeração fechada: `none < low < normal < high < urgent`.
- §2.10.1 Host que não suporta `none` (ex.: uma ferramenta de tarefas típica) MUST declarar `priority=true` e rejeitar `none` na escrita com `422 validation-error`; na LEITURA nunca emite `none`.
- §2.10.2 Sincronizador mapeando `none` para host sem `none` MUST usar `normal` no host pobre e MUST NOT sobrescrever o `none` do lado rico com `normal` ao ler de volta (§7.10.2: valor derivado da degradação não é conflito).

## §2.11 Dependency

| Campo | Tipo | Obrig. | Mutável | Descrição |
|---|---|---|---|---|
| `card_id` | id | sim | não | Cartão dependente. |
| `depends_on_card_id` | id | sim | não | Cartão do qual depende. |
| `type` | `finish_to_start`,`start_to_start`,`finish_to_finish`,`start_to_finish` | não (default `finish_to_start`) | não | |
| comuns | | | | Sem PATCH: para mudar, exclua e recrie. |

- §2.11.1 Sem auto-laço (`card_id == depends_on_card_id` → 422 `validation-error`).
- §2.11.2 Sem ciclo (direto ou transitivo): `422 dependency-cycle`.
- §2.11.3 Ambos os cartões no mesmo workspace (podem ser de boards distintos se o host permitir; senão 422).
- §2.11.4 Unicidade por `(card_id, depends_on_card_id)`: duplicata → `409 conflict`.
- §2.11.5 Dependência é listada via `GET /cards/{id}/dependencies` do cartão **dependente**. O host MAY também listar as inversas via filtro `?direction=dependents` (opcional).
- §2.11.6 Excluir o cartão **dependente** (`card_id`) remove suas arestas (tombstone + evento). Excluir o cartão do qual outros dependem (`depends_on_card_id`) → `409 has-dependents` salvo `?cascade=true`, que tombstona as arestas (§5.9.9).

## §2.12 Custom fields

### §2.12.1 Definição (CustomField)

| Campo | Tipo | Obrig. | Mutável | Descrição |
|---|---|---|---|---|
| `board_id` | id | sim | não | |
| `name` | string 1..100 | sim | sim | Único por board (409). |
| `type` | `text`,`number`,`date`,`checkbox`,`url`,`select`,`multiselect`,`user` | sim | **não** | Mudar tipo exige recriar. |
| `options` | array `{id,label,color?}` | obrigatório para `select`/`multiselect` | sim | `id` gerado pelo servidor para novos; remover opção em uso MUST limpar o valor nos cartões (eventos `updated` dos afetados). |
| `rank` | string | sim (saída) | — | Ordem de exibição. |
| comuns | | | | |

### §2.12.2 Valores (`card.custom_fields[field_id]`)

| `type` | Valor JSON |
|---|---|
| `text` | string (≤ 5000) |
| `number` | number |
| `date` | string `YYYY-MM-DD` ou RFC 3339 |
| `checkbox` | bool |
| `url` | string URI absoluta `https`/`http` (sem `userinfo`) |
| `select` | `option.id` |
| `multiselect` | array de `option.id` (sem duplicatas) |
| `user` | `principal_id` |

- §2.12.2.1 `null` limpa o valor.
- §2.12.2.2 Tipo errado → `422 validation-error` com `pointer:/custom_fields/<field_id>`.
- §2.12.2.3 Field id inexistente no board → `422 validation-error`.
- §2.12.2.4 O discovery lista tipos suportados em `capabilities.custom_fields.types`; usar tipo não declarado → 422.
- §2.12.2.5 Um host SHOULD limitar a 50 campos por board.
- §2.12.2.6 URL de custom field e de anexo MUST rejeitar esquemas perigosos (`javascript:`, `data:`, `file:`), §13.6.

## §2.13 Principal e atribuição

| Campo | Tipo | Obrig. | Descrição |
|---|---|---|---|
| `id` | string | sim | Opaco, estável. |
| `kind` | `user`,`bot`,`external` | sim | |
| `display_name` | string ≤ 200 | sim | É dado pessoal (§12.2). |
| `external_refs` | array | não | |

- §2.13.1 **PII (e-mail, telefone, documento) NÃO faz parte do núcleo.** Nenhum campo de Principal carrega contato.
- §2.13.2 `assignees[]` contém `{principal_id, display_name?}`. Na escrita só `principal_id` é considerado; `display_name` enviado é ignorado SEM erro (única exceção à regra de §1.3.4, por ser campo de leitura embutido em objeto referência) — o host MAY validar 422 se divergente.
- §2.13.3 `principal_id` desconhecido no workspace → `422 validation-error`.
- §2.13.4 Hosts sem capability `principals` ainda expõem `assignees` com `principal_id`; apenas não oferecem a listagem.
- §2.13.5 Um sincronizador mapeia Principals entre hosts por `external_refs` do Principal; sem mapeamento, o atribuído é preservado em `extensions` do lado que não o conhece e MUST NOT ser descartado (§7.10).

## §2.14 Label

| Campo | Tipo | Obrig. | Mutável | Descrição |
|---|---|---|---|---|
| `board_id` | id | sim | não | |
| `name` | string 1..60 | sim | sim | Único por board, case-insensitive (409 `conflict`). |
| `color` | token ou `#RRGGBB` | sim (default servidor) | sim | |
| comuns | | | | |

- Excluir label em uso remove-a dos cartões; os cartões afetados recebem `card.updated` com `changed_fields:["label_ids"]`.

## §2.15 Comment

| Campo | Tipo | Obrig. | Mutável | Descrição |
|---|---|---|---|---|
| `card_id` | id | sim | não | |
| `author` | PrincipalRef | sim (saída) | não | Definido pelo servidor a partir do token/ator; nunca escrito pelo cliente. Em sync, a autoria original é preservada em `extensions` (§7.10.3). |
| `body` | string 1..`comment_max` | sim | sim | Default máx. 20000. |
| `body_format` | `plain`\|`markdown` | não (default markdown) | sim | |
| `edited_at` | instante | não | derivado | Setado quando `body` muda após criação. |
| comuns | | | | |

- §2.15.1 Comentários são ordenados por `(created_at, id)`.
- §2.15.2 Excluir comentário vira tombstone sem corpo.
- §2.15.3 Menções (`@nome`) não têm semântica no núcleo.

## §2.16 Attachment (por referência)

| Campo | Tipo | Obrig. | Mutável | Descrição |
|---|---|---|---|---|
| `card_id` | id | sim | não | |
| `name` | string 1..255 | sim | não | |
| `media_type` | string (`type/subtype`) | sim | não | |
| `size_bytes` | inteiro ≥ 0 | não | não | |
| `url` | URI `https` | sim | não | O cliente autorizado abre; o servidor NÃO precisa hospedar. |
| `sha256` | string hex 64 | não | não | |
| comuns | | | | |

- §2.16.1 **O binário NUNCA trafega pelo protocolo** (§12.1). Um host MUST NOT aceitar upload multipart neste recurso (`415`).
- §2.16.2 `url` MUST NOT conter credenciais embutidas (`userinfo`) nem token de acesso de longa duração; links assinados de curta duração são permitidos, mas o consumidor MUST NOT presumir que continuem válidos (§13.7).
- §2.16.3 Anexos são imutáveis; para alterar, exclua e recrie. `PATCH` → `405`.

## §2.17 Regras transversais

- §2.17.1 Cascatas: excluir Board, Column (com `move_cards_to`), Card, Checklist remove filhos conforme §2.4.2/§2.6.2.4.
- §2.17.2 Toda mudança observável gera exatamente uma `version++` e um evento (capítulo 6) e, em L3, uma linha no feed (§7.7).
- §2.17.3 Mudanças que não alteram nenhum campo (PATCH idempotente com mesmos valores) MUST NOT incrementar `version` nem gerar evento; MUST responder `200` com representação atual e mesmo `ETag`.
