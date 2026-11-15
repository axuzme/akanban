# Capítulo 1 — Convenções

## §1.1 Palavras-chave normativas

- §1.1.1 As palavras **MUST**, **MUST NOT**, **REQUIRED**, **SHALL**, **SHALL NOT**, **SHOULD**, **SHOULD NOT**, **RECOMMENDED**, **MAY** e **OPTIONAL**, quando em MAIÚSCULAS, devem ser interpretadas conforme **RFC 2119** e **RFC 8174**. Em minúsculas têm o sentido comum.
- §1.1.2 "Deve", "não deve", "pode" em português e minúsculas são explicativos, não normativos.
- §1.1.3 Blocos de código e tabelas rotulados "Exemplo" são **informativos**. Apêndices e o capítulo 15 são informativos.
- §1.1.4 Cada requisito normativo é identificável pela seção em que aparece. A suíte de conformidade referencia seções (§14.2).

## §1.2 Termos

| Termo | Definição |
|---|---|
| **Recurso** | Entidade persistida com `id` (Workspace, Board, Column, Card, ...). |
| **Representação** | JSON de um recurso conforme `spec/schemas`. |
| **Tombstone** | Marca de exclusão lógica: recurso com conteúdo apagado, restando `id`, `version`, `deleted_at`, `resource`. |
| **Capability** | Funcionalidade opcional declarada no discovery (§8). |
| **Nível** | L1, L2 ou L3 (§0.5). |
| **Espelho** | Cópia local de um recurso remoto, ligada por `external_refs`. |
| **Origem** | `system` da ferramenta que realizou uma escrita (`Akanban-Origin`). |
| **Rank** | String de ordenação (fractional index), §4. |
| **Problem** | Corpo de erro RFC 9457. |
| **Raw body** | Bytes exatos do corpo HTTP, antes de qualquer parse. |
| **Feed** | Sequência ordenada de mudanças `GET /workspaces/{wid}/changes`. |

## §1.3 Versionamento

### §1.3.1 SemVer do protocolo

- O protocolo segue **Semantic Versioning 2.0.0**. A versão atual é `0.1.0`.
- `MAJOR.MINOR.PATCH`:
  - **PATCH**: correção de redação ou de artefato sem mudar comportamento observável.
  - **MINOR**: adição compatível (novo campo opcional, novo endpoint, nova capability, novo slug de erro). Em `0.x`, também MAY conter mudança incompatível (§0.8.1).
  - **MAJOR**: mudança incompatível (≥ 1.0.0). Cria novo prefixo de caminho (`/akanban/v2`).
- §1.3.2 O host MUST declarar em `versions[]` do discovery todas as versões do protocolo que implementa, em ordem decrescente de preferência.
- §1.3.3 O cliente MUST ignorar campos desconhecidos em respostas e eventos (*tolerant reader*) e MUST NOT falhar por causa deles.
- §1.3.4 O servidor MUST rejeitar campos desconhecidos **no corpo de escrita** com `422 validation-error`, EXCETO dentro de `extensions` (§1.7). Motivo: evitar gravação silenciosa de lixo e *mass assignment* (§13.4).
- §1.3.5 Adicionar valor a um `enum` é mudança MINOR. Clientes MUST tratar valor de enum desconhecido de forma segura (preservar, não falhar).

### §1.3.6 Compatibilidade de implementação

A string de versão de implementação (`implementation.version`) é livre e independente do protocolo.

## §1.4 Política de evolução, depreciação e Sunset

- §1.4.1 Funcionalidade depreciada MUST ser anunciada no changelog (capítulo 99) com, no mínimo, **uma versão MINOR** de antecedência (em `0.x`) e **180 dias** (a partir de `1.0.0`).
- §1.4.2 Um host que serve operação depreciada MUST incluir em suas respostas os cabeçalhos `Deprecation` (RFC 9745, valor `@<unix-timestamp>` ou `true`) e `Sunset` (RFC 8594, data HTTP) e SHOULD incluir `Link: <url>; rel="deprecation"` e `Link: <url>; rel="successor-version"`.
- §1.4.3 Após a data de `Sunset`, o host MAY responder `410`-equivalente do ponto de vista do cliente; neste protocolo, usa-se `404 not-found` para rota removida, ou `501 capability-unsupported` se a capability foi desligada.
- §1.4.4 Remoções só ocorrem em MINOR (0.x) ou MAJOR (≥1.0), nunca em PATCH.
- §1.4.5 O cliente SHOULD monitorar `Deprecation`/`Sunset` e registrar alerta.

```http
HTTP/1.1 200 OK
Deprecation: @1767225600
Sunset: Wed, 01 Jul 2026 00:00:00 GMT
Link: </akanban/v1/cards>; rel="successor-version"
```

## §1.5 Formatos

### §1.5.1 Identificadores

- Todo `id` é **string opaca**, imutável, gerada pelo servidor, de 1 a 128 caracteres no alfabeto `[A-Za-z0-9._~-]` (ER: `^[A-Za-z0-9._~-]{1,128}$`).
- UUIDv7 em forma canônica minúscula é RECOMMENDED (monotonicidade ajuda índices).
- O cliente MUST tratar `id` como opaco: não parsear, não ordenar semanticamente, não presumir comprimento.
- Comparação de ids é **bytewise sensível a maiúsculas**.

### §1.5.2 Datas e horas

- Instantes: **RFC 3339**, sempre em UTC com sufixo `Z` (por exemplo `2026-11-14T12:30:00Z`). O servidor MUST emitir `Z`; MUST aceitar offsets numéricos na entrada e normalizá-los para UTC. Fração de segundos é permitida (até 9 dígitos); o servidor SHOULD emitir sem fração ou com precisão fixa.
- Datas de dia inteiro: quando `all_day=true`, `start_at` e `due_at` são `YYYY-MM-DD` (RFC 3339 `full-date`), **sem fuso** (§2.9).
- `created_at`, `updated_at`, `deleted_at`, `completed_at`, `done_at`, `edited_at` são sempre instantes.

### §1.5.3 Enumerações

- Valores de enum são strings minúsculas em `snake_case` ASCII, exatamente como definido (`finish_to_start`, `urgent`).
- Comparação é exata (sem normalização de caixa).

### §1.5.4 Strings

- UTF-8 normalizado como recebido. O servidor MUST NOT normalizar Unicode silenciosamente. Limites de comprimento contam **pontos de código Unicode** (não bytes) salvo `max_body_bytes`.
- Strings não contêm NUL (`U+0000`); o servidor MUST rejeitar com `422 validation-error`.

### §1.5.5 Números

- Inteiros em JSON sem fração. `version` é inteiro ≥ 1. Números de custom field seguem JSON number (IEEE 754 double); o host MAY recusar valores fora de ±1e15 com `422`.

### §1.5.6 `null` e ausência

- Em respostas, campos opcionais sem valor MAY ser omitidos ou `null`; o cliente MUST aceitar ambos.
- Em JSON Merge Patch (§5.6), `null` **remove/limpa** o campo.

## §1.6 Mídia

- Corpo de requisição/resposta: `application/json; charset=utf-8`.
- PATCH: `application/merge-patch+json` (RFC 7396); `application/json` também MUST ser aceito com a mesma semântica.
- Erros: `application/problem+json`.
- Eventos: `application/cloudevents+json`.
- `Accept` incompatível → `406` não é usado; o servidor responde no formato definido. Corpo com `Content-Type` não suportado → `415 unsupported-media-type`.

## §1.7 Extensões (`extensions`)

- §1.7.1 Todo recurso persistido tem `extensions`: objeto cujas chaves são **namespaces** em *reverse-DNS* (`com.example.time_entries`) ou prefixadas por `x-` (`x-minha-ferramenta`). Chaves sem esses formatos → `422 validation-error`.
- §1.7.2 O valor de cada chave é JSON arbitrário, limitado em tamanho (`limits.max_body_bytes` total; o host SHOULD limitar `extensions` a 64 KiB por recurso).
- §1.7.3 Extensões desconhecidas MUST ser **preservadas** pelo host que as armazena ou **ignoradas** com sucesso; MUST NOT causar erro. Um sincronizador MUST copiar `extensions` do lado rico sem interpretar (§7.9).
- §1.7.4 Extensões NÃO DEVEM conter dado pessoal além do que o núcleo permitiria (capítulo 12) nem segredos.
- §1.7.5 Extensão que se mostra útil a várias ferramentas SHOULD ser proposta ao núcleo em versão MINOR futura.
- §1.7.6 `PATCH` em `extensions` usa merge patch **por chave de primeiro nível**: `{"extensions":{"x-a":null}}` remove só `x-a`; outras chaves permanecem.

## §1.8 Convenções de exemplo

Exemplos usam domínios `.test`/`example.test`, ids curtos legíveis (`card_01`) e nunca dados reais. Em exemplos de HTTP, `\` em fim de linha é apenas formatação.
