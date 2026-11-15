# Capítulo 9 — Autenticação e autorização

## §9.1 Princípios

1. **Deny-by-default**: toda rota exige política declarada; sem política, a operação é negada.
2. **Tenant e identidade vêm só do token verificado** — nunca de cabeçalho, query ou corpo (§9.6).
3. **Autorização por board é do HOST**; o protocolo define o efeito observável (404), não o mecanismo.
4. Negação **nunca vaza** a existência ou o conteúdo de recurso (§9.5).

## §9.2 Fluxo OAuth 2.1 client credentials

```mermaid
sequenceDiagram
  participant C as Cliente
  participant AS as Authorization Server (host)
  participant H as API akanban
  C->>AS: POST /oauth/token (grant_type=client_credentials, client auth, scope)
  AS-->>C: access_token (JWT RFC 9068), expires_in
  C->>H: GET /akanban/v1/... Authorization: Bearer <token>
  H->>H: verifica assinatura, exp, nbf, iss, aud, alg, escopo, grants
  H-->>C: 200
```

- §9.2.1 O cliente obtém token em `token_endpoint` (discovery) com `grant_type=client_credentials`, autenticação de cliente por `client_secret_basic` (RECOMMENDED) ou `client_secret_post`, e `scope="board:read board:write"` (subconjunto).
- §9.2.2 Resposta: `{ "access_token", "token_type":"Bearer", "expires_in", "scope" }`. `expires_in` ≤ 3600 s RECOMMENDED. Não há `refresh_token` em client credentials.
- §9.2.3 Erros do endpoint de token seguem RFC 6749 §5.2 (`invalid_client`, `invalid_scope`, `invalid_request`), com `Cache-Control: no-store`.
- §9.2.4 `client_secret` NUNCA é enviado em URL. Hosts MAY suportar `private_key_jwt` (RFC 7523) como alternativa recomendada em produção; fora do núcleo de conformidade.
- §9.2.5 O cliente MUST cachear o token até perto de `exp` e renovar; MUST NOT pedir token a cada requisição.
- §9.2.6 PKCE e fluxos de usuário NÃO se aplicam (cliente de máquina). O OAuth 2.1 proíbe *implicit* e *password*; o akanban não os usa.

## §9.3 Token (JWT, RFC 9068)

Cabeçalho: `typ: "at+jwt"`, `alg` em allowlist: `HS256` (somente servidor de referência em dev), `RS256` ou `EdDSA` (produção). Claims:

| Claim | Obrig. | Regra |
|---|---|---|
| `iss` | sim | Deve igualar o emissor esperado do host. |
| `sub` | sim | Identificador do cliente (`client_id`). |
| `aud` | sim | Deve conter o identificador do recurso akanban do host. |
| `exp` | sim | Rejeitar se expirado (tolerância ≤ 60 s). |
| `nbf` | não | Se presente, rejeitar antes. |
| `iat` | sim | |
| `jti` | sim | Id único do token. |
| `client_id` | sim | = `sub`. |
| `scope` | sim | String separada por espaços. |
| `tenant` (ou `tid`) | sim | Tenant do cliente. Nome da claim é do host; é o **único** meio de determinar tenant. |

- §9.3.1 O servidor MUST validar: assinatura, `exp`, `nbf`, `iss`, `aud`, `alg` (allowlist), `typ`. `alg=none` MUST ser rejeitado. Confusão de algoritmo (aceitar HS256 com chave pública RSA) MUST ser impedida fixando o algoritmo por chave (`kid`).
- §9.3.2 Token inválido por qualquer razão → `401 unauthenticated` com `WWW-Authenticate: Bearer` (opcional `error="invalid_token"`); o corpo NÃO explica qual validação falhou além de um `detail` genérico.
- §9.3.3 Chaves HS256 MUST ter ≥ 32 bytes. JWKS (produção) com rotação por `kid`.
- §9.3.4 Tokens NUNCA vão em query string.

## §9.4 Escopos

| Escopo | Concede |
|---|---|
| `board:read` | `GET`/`HEAD` de recursos, `/changes`, `/deliveries` |
| `board:write` | `POST`/`PATCH`/`DELETE`, gestão de webhooks (incluindo `rotate-secret`, `ping`, `redeliver`) |

- §9.4.1 **`board:write` NÃO implica `board:read`.** Um cliente que precisa ler após escrever precisa dos dois. (Isto significa que a resposta `201/200` de uma escrita pode ser devolvida a um token apenas-write — uma exceção intencional: a representação do recurso que o cliente acabou de criar/alterar; entretanto um `GET` subsequente exige `board:read`.)
- §9.4.2 Escopo insuficiente → `403 insufficient-scope` com `WWW-Authenticate: Bearer error="insufficient_scope", scope="board:write"` (o escopo requerido). O corpo não contém dado do recurso.
- §9.4.3 Hosts MAY definir escopos adicionais com prefixo reverso-DNS ou `x-`; ignorados pelo núcleo.
- §9.4.4 A ordem de verificação é: autenticação (401) → escopo (403) → existência/grant do recurso (404) → validação (422). Isso evita vazamento (um anônimo não sonda recursos) mas MAY revelar a um autenticado sem escopo que a rota existe — aceitável por ser definição pública.

## §9.5 Autorização por board (host) e anti-enumeração

- §9.5.1 O host mapeia `(client, tenant) → boards permitidos` (**grants**). Um grant pode ser "todos os boards do tenant".
- §9.5.2 Recurso **fora do tenant** do token, **sem grant** ao board, **inexistente** ou **tombstone** ⇒ `404 not-found` com corpo idêntico em todos esses casos (mesmo `detail`, mesmos campos; sem timing distinguível quando praticável). O servidor MUST NOT usar `403` para esses casos.
- §9.5.3 Listagens contêm apenas itens de boards com grant; contagens e cursores não vazam o restante.
- §9.5.4 Webhooks e `/changes` filtram por grant **no momento da entrega/leitura**; revogar grant interrompe a entrega daqueles boards.
- §9.5.5 Criar recurso filho (card, coluna, ...) em board sem grant ⇒ `404`.
- §9.5.6 O host decide a origem dos grants (configuração, painel, política). O servidor de referência usa a tabela `client_grants(client_id, board_id|NULL)` (`NULL` = todos os boards do tenant).
- §9.5.7 `403 forbidden` é reservado a casos em que a existência do recurso já é conhecida do chamador e a política o proíbe (ex.: board arquivado para um papel específico); o núcleo de conformidade não o exige.

## §9.6 Nunca confiar no cliente para tenant/identidade

- §9.6.1 Cabeçalhos como `X-Tenant-Id`, `X-User-ID`, `X-Client-Id`, `X-Forwarded-User`, `X-Workspace-Id`, e campos `tenant`/`tenant_id`/`team_id` em query/corpo MUST ser **ignorados** (cabeçalho/query) ou **rejeitados com 422** (corpo, §5.6.4) e **jamais honrados**.
- §9.6.2 Um `X-Tenant-Id` forjado MUST NOT mudar o resultado de nenhuma requisição, nem o status, nem o corpo.
- §9.6.3 O tenant deriva da **credencial verificada** (claim/escopo), **nunca** de header escolhido pelo cliente. Quando o host traduz o tenant para um header interno próprio (p.ex. `X-Tenant` no CRM de exemplo), quem o define é um **componente confiável do host**, a partir da claim verificada; nunca o cliente akanban.
- §9.6.3 Quando existe um proxy confiável a montante (gateway), ele MUST remover cabeçalhos de identidade do cliente antes de repassar e o servidor só confia em cabeçalhos de rede interna autenticados (mTLS); o akanban em si não define esse mecanismo.

## §9.7 Matriz de acesso (4 personas)

Para **cada rota** do inventário (derivado de `openapi.yaml`, gate M == N), o host MUST ter teste que exercita as quatro personas e afirma **status e corpo**.

| Persona | Descrição | Resultado esperado (rota protegida) |
|---|---|---|
| **P1 Anônimo** | Sem `Authorization` | `401 unauthenticated`, `WWW-Authenticate: Bearer`, problem+json sem dado |
| **P2 Autenticado não privilegiado** | Token válido; (a) escopo insuficiente, (b) sem grant ao board, (c) outro tenant | (a) `403 insufficient-scope`; (b) e (c) `404 not-found` |
| **P3 Privilegiado** | Escopo certo + grant | sucesso (2xx/204) com dados do próprio tenant |
| **P4 Burla** | token ausente/malformado/expirado/`alg=none`/assinado por chave errada; `X-Tenant-Id` forjado; troca de método; variação de path (`//`, `..`, maiúsculas, barra final); IDOR (id de outro tenant/board); mass assignment; rota alternativa/versão antiga/admin/debug/metrics; cache servindo resposta autenticada a anônimo | 401/404/405/422 conforme o caso; **nunca** 2xx com dado indevido |

Regras: P1 e P4 nunca produzem corpo com campos do recurso; `404` de tenant cruzado é indistinguível de recurso inexistente (§9.5.2); `405` traz `Allow` e problem; rotas públicas (discovery, `healthz`, `readyz`, `oauth/token`) são **allowlist versionada com justificativa e dono**.

## §9.8 Autenticação serviço-a-serviço alternativa

- §9.8.1 Em ambientes onde o host e o cliente são serviços sob o mesmo operador, o host MAY aceitar **credencial própria por serviço** (JWT curto assinado pelo emissor do operador com `aud` do akanban, ou mTLS) em vez do `/oauth/token`, **desde que** o resultado seja o mesmo contrato: token verificado carregando `client_id`, `tenant`, `scope`.
- §9.8.2 Chave compartilhada entre serviços (um segredo para todos) é PROIBIDA: cada serviço tem credencial própria revogável.
- §9.8.3 A alternativa deve ser declarada em `auth[]` com um valor `x-<nome>` (ex.: `x-service-jwt`). A suíte de conformidade usa `static_tokens` nesses casos.

## §9.9 Auditoria

O host SHOULD registrar (sem corpo de recurso) `client_id`, tenant, rota, resultado, `trace_id`, e o `Akanban-Origin`; negativas de autorização MUST ser auditáveis (sem expor segredos).
