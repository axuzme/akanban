# Capítulo 4 — Ordenação (`rank`, fractional index)

## §4.1 Motivação e justificativa

Cards, colunas, itens de checklist, checklists e custom fields são **listas ordenadas** que várias ferramentas reordenam concorrentemente. O akanban usa **fractional index em string** (`rank`).

Alternativas consideradas:

| Alternativa | Problema |
|---|---|
| **Inteiro denso** (`1,2,3…`) | Inserir no meio reescreve O(n) linhas (e eventos); concorrência exige lock da lista; duas ferramentas inserindo ao mesmo tempo colidem e exigem renumeração. |
| **Decimal por média** (ex.: `numeric(20,10)` de uma ferramenta típica) | Média sucessiva esgota a precisão (após ~30–40 inserções na mesma fresta) e exige renormalização por *job*; comparação em outros sistemas depende de ponto flutuante/decimal diferente. |
| **LexoRank** (Jira) | Mesmo princípio (strings), mas com *buckets*, marcadores e rebalanceamento por bucket — mais complexo de operar e de especificar. |
| **Fractional index em string base62** (escolhido) | Inserção entre dois vizinhos **toca uma só linha**; sem lock global; strings comparáveis bytewise em qualquer linguagem/banco (`COLLATE "C"`); mescla entre ferramentas trivial; crescimento de comprimento é lento e corrigível por rebalanceamento raro. |

- §4.1.1 O `rank` é um **detalhe de ordenação opaco ao negócio**: o cliente MUST NOT interpretar nem gerar ranks (§4.6).

## §4.2 Escopo de ordenação

Os ranks são comparáveis **somente dentro de um mesmo escopo**:

| Recurso | Escopo |
|---|---|
| Column | `board_id` |
| Card | `(board_id, column_id)` (a ordem é **da coluna**; filtros como `parent_card_id` ou projeto são **vistas**, §4.14) |
| Checklist | `card_id` |
| ChecklistItem | `checklist_id` |
| CustomField | `board_id` |

- §4.2.1 Listagens por escopo MUST ordenar por `(rank ASC bytewise, id ASC bytewise)` (§4.5).
- §4.2.2 Ao mover um cartão de coluna, o rank é recalculado no escopo destino; o rank antigo perde significado.
- §4.2.3 Em hosts `rank_stability=derived` (§4.11) o rank dos **irmãos** também pode ser recalculado por um move; ver §4.11 para as obrigações de notificação.

## §4.3 Definição formal

### §4.3.1 Alfabeto

O alfabeto é `Σ = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"` (62 símbolos ASCII). O **valor** de um símbolo é seu índice em `Σ` (`'0'=0 … '9'=9, 'A'=10 … 'Z'=35, 'a'=36 … 'z'=61`). A ordem de `Σ` coincide com a ordem de bytes ASCII (`0x30–0x39 < 0x41–0x5A < 0x61–0x7A`).

### §4.3.2 Rank válido

Um rank é uma string não vazia sobre `Σ` que **NÃO termina em `'0'`**. Comprimento máximo absoluto: 255.

Um rank `r = d₁d₂…dₖ` representa a fração `0.d₁d₂…dₖ` em base 62, em `[0,1)`. Como não termina em `'0'`, a representação é **canônica** (sem zeros finais redundantes). A fração `0` (string vazia) é o limite inferior e **nunca é um rank válido**; serve apenas como "antes de tudo" na notação.

### §4.3.3 Ordem

A ordem entre ranks é a **ordem lexicográfica bytewise** (`memcmp`, com o prefixo menor antes). Por §4.3.2, a ordem lexicográfica coincide com a ordem numérica das frações. Implementações MUST usar comparação bytewise, NÃO *locale-aware* (em PostgreSQL, `COLLATE "C"`).

### §4.3.4 Propriedade fundamental

Para quaisquer ranks válidos `a < b` (ou `a` ausente = fim inferior, ou `b` ausente = fim superior), existe um rank válido `c` com `a < c < b`. O comprimento de `c` é no máximo `max(len(a), len(b)) + 1`.

## §4.4 Algoritmo `between`

`between(a, b)` devolve um rank estritamente entre `a` e `b`:

- `between(null, null)` → rank inicial de lista vazia.
- `between(null, b)` → antes de `b`.
- `between(a, null)` → depois de `a`.
- Pré-condição: se ambos presentes, `a < b` (senão **erro**: `invalid argument`).

### §4.4.1 Pseudocódigo (normativo)

```text
ALPHABET = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
val(c)   = indexOf(ALPHABET, c)
chr(v)   = ALPHABET[v]

function between(a, b):                       # a, b: string ou null
    if a == null: a = ""
    if b != null and not (a < b): raise InvalidArgument
    r = midpoint(a, b)
    assert r > a and (b == null or r < b) and not r.endswith("0")
    return r

function midpoint(a, b):                      # a: string (pode ser ""), b: string não vazia ou null
    if b != null:
        n = 0                                  # prefixo comum, preenchendo a com '0' à direita
        while (a[n] if n < len(a) else "0") == b[n]:
            n = n + 1
        if n > 0:
            return b[0:n] + midpoint(a[n:], b[n:])
    da = val(a[0]) if len(a) > 0 else 0
    db = val(b[0]) if b != null else 62        # 62 = "um acima de 'z'"
    if db - da > 1:
        return chr((da + db) div 2)            # divisão inteira (floor)
    # dígitos consecutivos
    if b != null and len(b) > 1:
        return b[0:1]                          # prefixo de 1 símbolo de b: a < b[0:1] < b
    return chr(da) + midpoint(a[1:], null)     # b == null ou b de 1 símbolo
```

Notas:

- A recursão termina porque, no ramo final, `b` torna-se `null` e cada passo consome um símbolo de `a` até que `a = ""` (onde `da = 0`, `db = 62`, `db - da > 1`).
- O laço de prefixo comum termina antes de `len(b)` porque `a < b` e `b` não termina em `'0'`: se `a` (preenchido com `'0'`) igualasse todos os símbolos de `b`, `a` seria igual a `b` ou `b` terminaria em zeros, ambos impossíveis.
- O resultado **nunca termina em `'0'`**: no ramo `db - da > 1` o dígito sai de `(da+db) div 2 ≥ da+1 ≥ 1`; no ramo `b[0:1]` o símbolo é `db > da ≥ 0`; no ramo final o sufixo recursivo termina em um desses dois.

### §4.4.2 Exemplos numéricos (conferidos)

Valores: `V=31`, `F=15`, `k=46`, `s=54`, `w=58`, `c=38`, `7=7`, `3=3`, `z=61`.

| Chamada | Passo | Resultado |
|---|---|---|
| `between(null, null)` | `da=0, db=62` → `(0+62) div 2 = 31` | `"V"` |
| `between("V", null)` | `da=31, db=62` → `46` | `"k"` |
| `between("k", null)` | `(46+62) div 2 = 54` | `"s"` |
| `between("s", null)` | `(54+62) div 2 = 58` | `"w"` |
| `between(null, "V")` | `a=""`, prefixo 0; `da=0, db=31` → `15` | `"F"` |
| `between("V", "k")` | `da=31, db=46` → `38` | `"c"` |
| `between("V", "W")` | `da=31, db=32` consecutivos; `b` de 1 símbolo → `"V" + midpoint("", null)` = `"V"+"V"` | `"VV"` |
| `between("a", "a1")` | prefixo `"a"` (n=1) → `"a" + midpoint("", "1")`; `da=0, db=1` consecutivos, `b` de 1 símbolo → `"0"+midpoint("",null)="0V"` | `"a0V"` |
| `between(null, "1")` | `da=0, db=1` consecutivos → `"0"+"V"` | `"0V"` |
| `between(null, "0V")` | prefixo `"0"` → `"0"+midpoint("","V")` = `"0"+"F"` | `"0F"` |
| `between("z", null)` | `da=61, db=62` consecutivos, `b=null` → `"z"+"V"` | `"zV"` |
| `between("zz", null)` | → `"z"+midpoint("z",null)` = `"z"+"zV"` | `"zzV"` |
| `between("V", "W1")` (do §4.4.1: `b` longo) | `da=31, db=32`, `len(b)=2` → `"W"` | `"W"` |

Verificação da ordem: `"V" < "VV" < "W"`; `"a" < "a0V" < "a1"`; `"0V" < "1"`; `"0F" < "0V"`.

Sequências:

- Anexar ao fim repetidamente a partir de lista vazia: `V → k → s → w` (cada anexo é `between(último, null)`).
- Inserir sempre antes do primeiro, a partir de `"V"`: `F → 7 → 3 → 1 → 0V` (cada um é `between(null, primeiro)`).
- Inserir repetidamente na mesma fresta entre `"V"` e `"W"`, sempre antes do último inserido: `VV → VF → V7 → V3` (cada um é `between("V", anterior)`), crescimento de **um símbolo na primeira vez**, depois estabiliza até que a fresta de dígitos se esgote.

### §4.4.3 Complexidade

`between` é O(len(a) + len(b)) tempo e produz string de comprimento ≤ `max(len(a), len(b)) + 1`.

## §4.5 Empate e desempate

- §4.5.1 Dois recursos do mesmo escopo MAY ter o mesmo `rank` (concorrência: dois clientes inserem entre os mesmos vizinhos ao mesmo tempo, ou fusão entre ferramentas).
- §4.5.2 A ordem total é `(rank ASC bytewise, id ASC bytewise)`. O desempate por `id` MUST ser aplicado em **toda** listagem, em cursores e no feed de sincronização.
- §4.5.3 O servidor SHOULD evitar empates na criação: ao calcular `between` MUST consultar os vizinhos dentro da mesma transação que grava (bloqueio de linha dos vizinhos ou `SERIALIZABLE`/retry), e se mesmo assim detectar `rank` igual ao vizinho, MUST recalcular.
- §4.5.4 Empates não são erro. Rebalanceamento (§4.7) os resolve opcionalmente.

## §4.6 Movimento relativo (cliente nunca escreve rank)

### §4.6.1 Regra

O cliente MUST NOT enviar `rank` em `POST`/`PATCH`; presente → `422 validation-error` (campo somente leitura). A reordenação ocorre por endpoints `move`.

### §4.6.2 `POST /cards/{id}/move`

Corpo: `{ "column_id"?: id, <um-de>: ... }` onde **exatamente UM** (ou nenhum) de `before_id`, `after_id`, `position`:

| Combinação | Efeito |
|---|---|
| somente `column_id` (nenhum seletor) | Move ao **fim** da coluna destino. |
| `after_id` | Posiciona imediatamente **depois** do cartão `after_id` (que MUST estar na coluna destino). |
| `before_id` | Posiciona imediatamente **antes** do cartão `before_id`. |
| `position` (inteiro ≥ 0) | Posição absoluta 0-based na coluna destino **já sem o cartão** (§4.12). Exige `move_position=true`. |
| `before_id` + `after_id`, ou qualquer outra combinação de dois ou mais seletores | `422 validation-error` (`pointer:/`; use apenas um). |
| corpo vazio `{}` | Fim da coluna **atual** do cartão. |

- `column_id` ausente com `before_id`/`after_id`: coluna destino = a coluna do cartão referência. `column_id` ausente com `position` (ou sem seletor): coluna destino = a coluna atual do cartão.
- `before_id`/`after_id` que não existe, é tombstone, é o próprio cartão ou está em outro escopo → `422 validation-error` (ou `404` se inacessível por grant; o servidor MUST NOT vazar a existência).
- Resposta `200` com o cartão atualizado (`version` incrementada, `ETag`). Evento `card.moved` (§6.3). Em servidor `rank_stability=derived`, a resposta inclui `Akanban-Reordered-Columns` (§4.11).
- O endpoint aceita `If-Match`; ausente é permitido (move é *last-writer-wins* da posição); com `If-Match` divergente → `412 version-conflict`. O conflito de **ordem** é tratado à parte por `Akanban-Expected-Order-Revision` → `409 order-conflict` (§4.13).
- `Idempotency-Key` aplicável (§5.7).

### §4.6.3 Demais `move`

- `POST /columns/{id}/move` `{before_id | after_id | position}` (um-de, ou nenhum = fim); `POST /items/{id}/move` `{before_id | after_id | position, checklist_id?}` (um-de). A mesma regra de §4.6.2 vale em todos.
- Criação de recurso ordenado aceita opcionalmente `before_id`/`after_id` no corpo (hosts MAY). Sem eles, o recurso é anexado ao fim.

### §4.6.4 Cálculo no servidor

1. Dentro de uma transação, ler os ranks vizinhos conforme o pedido (`before_id`: `lo = predecessor(before)`, `hi = rank(before)`; `after_id`: `lo = rank(after)`, `hi = sucessor(after)`).
2. `r = between(lo, hi)`.
3. Se `len(r) > 64`, programar rebalanceamento (§4.7).
4. Gravar, `version++`, emitir evento na mesma transação (outbox, §6.7).

## §4.7 Rebalanceamento

- §4.7.1 O servidor MAY rebalancear um escopo quando algum rank passar de **64 símbolos**, ou periodicamente. Rebalancear reescreve os ranks do escopo preservando a ordem total vigente (inclusive o desempate por `id`).
- §4.7.2 Algoritmo normativo de geração uniforme para `n` itens:
  1. `k` = menor inteiro tal que `62^k ≥ 2·(n+1)`.
  2. `passo = floor(62^k / (n+1))`.
  3. Para `i = 1..n`: `x = i·passo`; codificar `x` em base 62 com **largura fixa `k`** (zero-pad à esquerda); **remover zeros finais**. O resultado é o novo rank do i-ésimo item na ordem vigente.
- §4.7.3 Exemplos: `n=3` → `k=1`, `passo=15`: ranks `"F"`, `"U"`, `"j"` (15, 30, 45). `n=100` → `k=2`, `passo=floor(3844/101)=38`: primeiros ranks `"0c"` (38), `"1E"` (76), `"1q"` (114).
- §4.7.4 Os recursos afetados MUST ter `version++`, e o servidor MUST emitir `updated` (ou `moved` para cartões) de cada afetado, na mesma transação lógica do rebalanceamento (podem ser em lotes, mas o feed `seq` reflete a ordem). Rebalancear NÃO muda `updated_by`/autoria; o evento tem `akanbanorigin` = o `system` do próprio host e `changed_fields:["rank"]`.
- §4.7.5 Um rebalanceamento NÃO DEVE trocar a ordem relativa percebida por nenhum cliente; clientes MUST reordenar suas cópias ao receber os novos ranks.
- §4.7.6 Sincronizadores MUST NOT tratar mudança só de `rank` por rebalanceamento como conflito nem repropagá-la ao outro host como edição de usuário: `rank` pertence ao board anfitrião (§7.4) e é derivado da ordem relativa (ver §7.8).

## §4.8 Interoperabilidade de ordem

- §4.8.1 A ordem é **portável**: dois hosts akanban exibem a mesma sequência de cartões se compararem ranks bytewise e desempatarem por id. Para um espelho, porém, os `rank` não são necessariamente iguais entre hosts; o sincronizador traduz posição por `before_id`/`after_id` (§7.8).
- §4.8.2 Hosts que não usam fractional index (capability `rank` diferente) ainda emitem **string** `rank` no fio; o valor é sintético e **só vale para ordenar**.

## §4.9 Capability `rank` e hosts de inteiro denso (adapter)

A capability `rank` assume os valores:

| Valor | Significado |
|---|---|
| `"fractional-index"` | Host armazena e calcula §4.4. |
| `"dense-integer"` | Host armazena inteiro denso por escopo; o **adapter** akanban converte (§4.9.1–4.9.3). |
| `"none"` | Host não ordena (só aceitável em L1 com listas não ordenadas; `move` → `501`). |

### §4.9.1 Rank no fio para inteiro denso

O fio MUST sempre carregar `rank` como **string** válida (§4.3.2). Para hosts com inteiro denso `ordem ≥ 0` (posição **0-based** no escopo, p.ex. a coluna `ordem` do CRM de exemplo, reescrita `0..n-1`), o adapter emite:

```text
rank = base62_fixed_width_8( 2*ordem + 1 )
```

onde `base62_fixed_width_8(x)` codifica `x` no alfabeto `Σ` com **zero-pad à esquerda até 8 símbolos**.

- Ordem preservada: largura fixa torna a ordem lexicográfica igual à numérica.
- Nunca termina em `'0'`: `2·ordem+1` é ímpar e 62 é par, logo `(2·ordem+1) mod 62` é ímpar, portanto ≠ 0.
- Capacidade: `62^8 ≈ 2,18×10^14`; hosts MUST NOT ter escopos com `ordem` tal que `2·ordem+1 ≥ 62^8`.
- Os números pares ficam "vagos" e permitem que um cliente ainda **compare** posições, mas o adapter NÃO inventa ranks entre eles: ranks fracionários externos não são aceitos (cliente nunca escreve rank).

Exemplos: `ordem=0 → 1 → "00000001"`; `ordem=1 → 3 → "00000003"`; `ordem=2 → 5 → "00000005"`; `ordem=30 → 61 → "0000000z"`; `ordem=31 → 63 → 62+1 → "00000011"`.

### §4.9.2 Caminho inverso: move → reescrita densa

Dado `move` com `before_id`/`after_id`/`position`/`column_id`, o adapter MUST, **em uma única transação**:

1. Bloquear as linhas do escopo destino (`SELECT … FOR UPDATE` ordenado) e, se a coluna mudou, também do escopo origem.
2. Determinar a posição destino `p` (0-based) a partir do seletor (`position` é direto; `before_id`/`after_id` pelo vizinho de referência).
3. Remover o item da posição antiga e inserir na posição `p`, **reescrevendo a `ordem` de todos os itens da coluna destino** (`0..n-1`). A coluna origem (se diferente) **não é tocada**: fica com lacunas e ordem relativa preservada (§4.11.6).
4. Incrementar `version` do item movido, recalcular o `order_revision` das colunas afetadas (§4.13) e emitir `card.moved` **somente** do item movido. Os demais **não** têm `version++` (§4.11), mas o adapter MUST sinalizar a reescrita: `Akanban-Reordered-Columns` no response e, em L3, `op:"reorder"`/`column.reordered` com a ordem completa (§4.11).
5. Responder com o item movido já com `rank` novo.

Consequência: um movimento custa O(n) escritas — é o preço do inteiro denso (§4.1); o host MUST documentar essa característica em `implementation`.

### §4.9.3 Regras adicionais

- §4.9.3.1 O `rank` de um host `dense-integer` MUST NOT ser reutilizado como ordem em outro host; sincronizadores usam `before_id/after_id` (§7.8).
- §4.9.3.2 O `rank` dos itens **deslocados** muda sem `version++` (§4.11). Hosts `dense-integer` MUST declarar `rank_stability="derived"` e cumprir as obrigações de §4.11; clientes MUST reler a coluna (ou consumir `reorder`) antes de calcular `before_id`/`after_id` de movimentos seguintes (ou preferir `position` com `Akanban-Expected-Order-Revision`, §4.13).
- §4.9.3.3 Hosts `dense-integer` MUST aceitar `move` no mesmo escopo e entre colunas com a mesma semântica de §4.6 e SHOULD declarar `move_position=true` (a API nativa do CRM de exemplo já é absoluta, §16.5).

## §4.10 Erros

| Situação | Resposta |
|---|---|
| `rank` presente em corpo de escrita | `422 validation-error` (`pointer:/rank`) |
| `before_id` e `after_id` inconsistentes | `422 validation-error` |
| Referência inexistente/sem acesso | `404 not-found` (sem vazar) |
| `move` em host `rank=none` | `501 capability-unsupported` |
| `position` sem `move_position` | `501 capability-unsupported` |
| mais de um seletor (`before_id`/`after_id`/`position`) | `422 validation-error` |
| `Akanban-Expected-Order-Revision` divergente | `409 order-conflict` (§4.13) |

## §4.11 Estabilidade do rank: `rank_stability` (`stable` | `derived`)

A capability `rank_stability` (§8.2) distingue dois comportamentos de ranks irmãos num `move`:

| Valor | Quando | Garantia |
|---|---|---|
| `stable` (default) | `rank="fractional-index"` | Um `move` altera **apenas** o rank do item movido; irmãos **nunca** mudam de rank (salvo rebalanceamento §4.7, que gera `version++` e eventos). |
| `derived` | `rank="dense-integer"` (ordem derivada, reescrita) | Um `move` PODE alterar o rank de **irmãos** da coluna destino SEM `version++` deles. O rank é derivado da posição; a fonte de verdade é a **ordem**. A ordem é **monotônica** (relativa estável), não necessariamente densa. |

- §4.11.1 `rank="dense-integer"` ⇒ `rank_stability="derived"` (MUST). `rank="fractional-index"` ⇒ `stable` (MUST). `rank="none"` ⇒ irrelevante.
- §4.11.2 Servidor `derived` MUST:
  - (a) devolver, no response de cada `move`, o header `Akanban-Reordered-Columns: <column_id>[,<column_id>]`, listando as colunas cuja pertença ou ordem mudou: **origem E destino** (a origem entra porque sua pertença e seu `order_revision` mudaram, mesmo sem mudança de rank);
  - (b) em L3 com feed (`sync=true`), emitir um item de feed `op:"reorder"` (`resource:"column"`, `id` = column_id, `data:{ordered_ids:[…]}` com **todos** os ids de cards na nova ordem completa da coluna, §7.7.2) e o evento CloudEvents `akanban.v1.column.reordered` com o mesmo `data` (§6.3), por coluna afetada, na mesma transação do move.
- §4.11.3 Cliente de servidor `derived` que **não** consome o feed MUST reler a listagem de cards da coluna (`GET /boards/{id}/cards?column_id=…`) após cada `move` que devolva `Akanban-Reordered-Columns`. Consumidores do feed aplicam `reorder` **substituindo** a ordem local da coluna por `ordered_ids` (§7.8.5).
- §4.11.4 Itens deslocados (sem `version++`) NÃO geram `updated`/`card.moved` próprios; a notificação é o `reorder`. Isto é a única exceção a §2.2.1/§2.17.2, restrita a `rank` em hosts `derived`.
- §4.11.5 Em `stable`, `Akanban-Reordered-Columns` MUST NOT ser emitido e `op:"reorder"`/`column.reordered` MUST NOT existir.
- §4.11.6 **Monotônica, não densa.** Em `derived` a ordem é monotônica: o rank só precisa preservar a ordem relativa. O move reescreve a sequência `0..n-1` **apenas na coluna DESTINO** (densa SÓ ali, logo após o move). A coluna **ORIGEM** fica com **lacunas**, sem nenhum toque: ranks inalterados, ordem relativa preservada. A spec de `rank_stability=derived` NÃO exige densidade; servidor, adapter, consumidor e suíte MUST aceitar lacunas.
- §4.11.7 **Reorder da origem.** O feed emite `reorder` para a coluna destino (`ordered_ids` completo) e também para a origem, com o novo `ordered_ids` (mesma ordem relativa menos o card movido), para o consumidor atualizar a pertença.

## §4.12 Posição absoluta: `position`

- §4.12.1 `position` é inteiro ≥ 0, **índice 0-based na coluna destino já sem o cartão** movido. `position ≥ n` (n = nº de itens da coluna destino sem o movido) ⇒ **fim**. Negativo ou não inteiro ⇒ `422 validation-error`.
- §4.12.2 Vale em `POST /cards/{id}/move`, `POST /columns/{id}/move` (escopo: colunas do board) e `POST /items/{id}/move` (escopo: checklist).
- §4.12.3 Capability `move_position` (bool, §8.2). `false`/ausente ⇒ `position` no corpo → `501 capability-unsupported`. Em hosts `fractional-index` o servidor converte `position` em `between(rank[p-1], rank[p])` e o resultado é equivalente a `before_id`/`after_id` do vizinho.
- §4.12.4 Exemplo (coluna `[A,B,C]`; mover `D` de outra coluna com `position:1`): resultado `[A,D,B,C]`. Mover `A` com `position:1` na própria coluna `[A,B,C]` → sem `A` fica `[B,C]`, índice 1 ⇒ `[B,A,C]`.

## §4.13 Conflito de ordem: `order_revision` e `order-conflict`

- §4.13.1 Toda Column expõe `order_revision` (**string opaca**, read-only, §2.5): MUST mudar quando a pertença **ou** a ordem dos seus cards mudam (inserir, remover, mover, reordenar), em **hosts `stable` também**, e MUST ser o mesmo valor se nada mudou. Forma **RECOMENDADA** (válida e sem estado): `sha256` truncado (16 bytes, hex) da lista ordenada de ids vivos da coluna, **recalculado na leitura**; por isso o valor pode voltar a um valor anterior se a ordem for restaurada. Um contador (string do número) também é válido. Consumidores MUST NOT assumir monotonia nem interpretar o valor: só comparam por igualdade.
- §4.13.2 Cliente que usa `position` SHOULD enviar `Akanban-Expected-Order-Revision: <valor>` com o `order_revision` (string opaca) da coluna **destino** lido por último. Se o servidor tiver revisão diferente ⇒ `409 order-conflict` (problem; extensão `current_order_revision`, string), **sem aplicar** o move. O cliente relê a coluna e reenvia.
- §4.13.3 O header é opcional; ausente ⇒ *last-writer-wins* da posição. Não se aplica a `before_id`/`after_id` (já relativos a um vizinho; vizinho que mudou de coluna ⇒ `422`).
- §4.13.4 `order-conflict` (409) é distinto de `version-conflict` (412, `If-Match` do recurso): o primeiro é sobre a **lista**, o segundo sobre o **cartão**. Ambos podem ser enviados no mesmo `move`; `412` é avaliado antes.
- §4.13.5 **Limitação de corrida residual (derived/L2).** Em host `derived` sem CAS na origem (p.ex. adapter L2 sobre uma API que só move de forma absoluta), a verificação de `Akanban-Expected-Order-Revision` e a escrita do move **não são atômicas**: outra escrita pode entrar entre as duas. A janela é residual e só fecha com `If-Match` (ou equivalente) **nativo** na origem. O adapter MUST documentar essa limitação em `implementation`. O servidor de referência calcula o hash na leitura/transação para exercitar o caso.

## §4.14 Escopo da ordem e vistas

- §4.14.1 O escopo da ordem de cards é **(board, coluna)** (§4.2). A ordem é **global na coluna**.
- §4.14.2 Listagens filtradas (por `parent_card_id`, projeto, `assignee`, `label_id`…) são **vistas**: a ordem relativa dos itens na vista MUST ser a mesma ordem relativa que eles têm na coluna. O servidor NÃO mantém ordem separada por filtro.
- §4.14.3 Consequência (CRM de exemplo, §16.4.3): tarefas ordenam por `(tenant, status)` global; "tarefas do projeto X" é vista. `position` é sempre posição **na coluna inteira**, não na vista; clientes de vista calculam via `before_id`/`after_id` de itens visíveis (que o servidor traduz) ou releem a coluna.
