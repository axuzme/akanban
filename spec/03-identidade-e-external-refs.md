# Capítulo 3 — Identidade e `external_refs`

## §3.1 Identidade de recursos

- §3.1.1 O `id` de um recurso é atribuído **pelo servidor que o hospeda** e é **imutável** durante toda a vida do recurso (inclusive como tombstone).
- §3.1.2 O `id` é **escopado ao host**. Dois hosts podem emitir o mesmo `id` para recursos distintos; por isso a ligação entre hosts nunca usa `id` local como chave global, e sim `external_refs`.
- §3.1.3 O cliente MUST NOT escolher `id` na criação. Cliente que envia `id` recebe `422 validation-error`.
- §3.1.4 Ids NÃO DEVEM ser reutilizados após exclusão. Um host MUST NOT reemitir um `id` de tombstone enquanto o tombstone existir e SHOULD nunca reemiti-lo.
- §3.1.5 Ids NÃO DEVEM codificar tenant, ordem ou dado pessoal; e-mail, telefone ou documento NUNCA servem de `id` (nem de `principal_id`).

## §3.2 Estrutura de ExternalRef

```json
{ "system": "example-crm", "id": "prj_8812", "url": "https://crm.example.test/projetos/prj_8812" }
```

| Campo | Tipo | Obrig. | Regras |
|---|---|---|---|
| `system` | string | sim | Identificador estável da ferramenta; ER `^[a-z][a-z0-9_-]{0,62}$` (minúsculo). Ex.: `example-crm`, `trello`, `example-tasks`. |
| `id` | string 1..256 | sim | Id do recurso **no sistema** `system`. Opaco. |
| `url` | URI absoluta | não | Link humano para abrir o recurso no outro sistema. `https` ou `http`; MUST NOT conter `userinfo`. |

- §3.2.1 Um recurso tem **no máximo uma** ref por `system`. Duas refs com o mesmo `system` no mesmo recurso → `422 validation-error`.
- §3.2.2 Máximo de 16 refs por recurso.
- §3.2.3 `system` NÃO precisa ser registrado; a coordenação é por convenção entre pares. Nomes reservados: `akanban` (reservado), `x-*` (livre para uso privado).
- §3.2.4 O host MAY ter uma ref para si mesmo; isso é desnecessário e SHOULD ser evitado (o `id` já é a identidade local).

## §3.3 Unicidade

- §3.3.1 A tupla `(system, id)` MUST ser única **dentro do workspace, por tipo de recurso** (`resource`). Violação → `409 conflict` com `detail` indicando `external-ref-duplicate`, sem vazar o recurso que a detém.
- §3.3.2 Unicidade é checada na criação e no PATCH. A checagem MUST ser atômica (índice único), não *read-then-write*.
- §3.3.3 Tombstones **liberam** a tupla após a retenção. Durante a retenção, recriar um recurso com a mesma `(system,id)` → `409 conflict`; o cliente SHOULD usar `PATCH` do recurso existente (se acessível) ou aguardar. Alternativa: o host MAY reaproveitar o tombstone "ressuscitando-o" **somente** se for o mesmo recurso lógico; isso é fora do núcleo.

## §3.4 Escrita

- §3.4.1 O servidor MUST aceitar `external_refs` na criação (`POST`) e no `PATCH` (capability `external_refs`; sem ela, o campo é recusado com `501 capability-unsupported`, §8.6).
- §3.4.2 No PATCH, `external_refs` **substitui o array inteiro** (merge patch RFC 7396 trata arrays como valores atômicos). Para adicionar uma ref sem perder as outras, o cliente MUST ler, mesclar e enviar com `If-Match`.
- §3.4.3 Validar formato (§3.2) e unicidade (§3.3).
- §3.4.4 Alterar `external_refs` incrementa `version` e gera evento `updated` com `changed_fields:["external_refs"]`.

## §3.5 Leitura e busca

- §3.5.1 `GET /boards/{id}/cards?external_ref=<system>:<id>` devolve cartões do board cuja ref bate. O separador é o **primeiro** `:`; `id` pode conter `:` e deve ser codificado em URL. Ex.: `external_ref=trello:5f3a`.
- §3.5.2 O filtro é suportado em todas as listagens de recursos que aceitam `external_refs` quando a capability `external_refs=true` (padrão: cards, boards, columns, checklists, items, labels, comments). Listagem sem o filtro suportado → `400 validation-error`.
- §3.5.3 Filtro com valor sem `:` → `400 validation-error`.

## §3.6 Papéis das refs no sync

```mermaid
flowchart LR
  A["Host A: card id=a1\nexternal_refs=[{system:B, id:b9}]"] <--> S[Sincronizador]
  S <--> B["Host B: card id=b9\nexternal_refs=[{system:A, id:a1}]"]
```

- §3.6.1 Ao criar no outro lado, o sincronizador MUST gravar `{system:<outro>, id:<id-do-outro>}` no recurso local **e** a ref recíproca no recurso remoto (§7.3).
- §3.6.2 A `system` usada em cada lado é a **identidade do outro** do ponto de vista de quem armazena. Em A, a ref aponta `system: "B"`; em B, aponta `system: "A"`.
- §3.6.3 Uma ref é **evidência** do par, não prova de autorização: o sincronizador SHOULD confirmar o par por configuração antes de agir sobre refs desconhecidas.

## §3.7 Hosts que não suportam `external_refs`

- §3.7.1 Hosts com `external_refs=false` NÃO PODEM participar de sync L3 como lado primário. Um sincronizador MAY mantê-los como lado "pobre" guardando o vínculo em sua própria base (tabela de mapeamento local) — fora do protocolo.
- §3.7.2 Nesse caso o sincronizador SHOULD também escrever o vínculo em `extensions` do recurso remoto se aceito (§1.7), como redundância.
