# BRIEF: kanban de referência em React (UI de referência)

> Este documento NÃO é a implementação. É o brief da UI de referência: contratos, testes e acessibilidade.

## 1. Objetivo
Componente kanban de referência, open-source, em React + TypeScript **strict**, que consome a API definida em `spec/openapi.yaml` (prefixo `/akanban/v1`). Serve de base para as ferramentas que a adotem: mesma UX, mesmos contratos, máxima compatibilidade. Deve funcionar contra o servidor de referência (`reference/server`) e passar na suíte de conformidade no lado servidor.

## 2. Estrutura de pastas sugerida
```
reference/web/
  package.json  tsconfig.json (strict, noUncheckedIndexedAccess)  vite.config.ts
  src/
    api/        client.ts (fetch + ETag + Idempotency-Key), types.ts (gerado do openapi), errors.ts (RFC 9457)
    state/      store.ts (cache normalizado, fila de mutações, rollback)
    components/ Board, Column, Card, CardDialog, Checklist, MoveMenu, LiveRegion, Toast
    hooks/      useBoard, useMoveCard, useCapabilities
    a11y/       announcer.ts, keyboard.ts
    i18n/       pt-BR (padrão), en
  tests/        unit (vitest), a11y (axe), e2e (Playwright), visual (baseline)
  bff/          exemplo mínimo de BFF (token fica no servidor)
```
Tipos TS gerados a partir de `spec/openapi.yaml` (não escreva à mão). Sem `any`, sem `@ts-ignore`, erros nunca engolidos.

## 3. Contratos de dados (cliente)
- **ETag / If-Match**: guarde `ETag` de cada GET; PATCH/DELETE sempre com `If-Match`. **412 `version-conflict`**: recarregue o recurso (o corpo traz `current`), mostre diálogo "alguém alterou isto" com diferença por campo e ofereça: manter o meu (reenvia sobre a versão atual), usar o deles, ou mesclar campo a campo. Nunca sobrescreva em silêncio. **428**: bug do cliente; reporte.
- **Idempotency-Key**: gere (UUID) por intenção de criação/ação (POST de card, move, comentário), reutilize a MESMA chave em retry de rede; nova chave só para nova intenção. Trate `Idempotent-Replayed`.
- **Paginação por cursor**: `limit` + `cursor` opaco; nunca monte nem interprete cursor. Rolagem incremental por coluna. `invalid-cursor` -> recomeçar a lista.
- **Rank**: o cliente **NUNCA calcula nem envia rank**. Mover = `POST /cards/{id}/move` com `{column_id?, before_id?, after_id?}`; use a resposta (ou recarregue os vizinhos) para a posição final.
- **Capabilities**: leia `/.well-known/akanban` ao iniciar. `columns=false` -> esconde a visão de colunas e renderiza só a lista/checklist da coluna implícita; sem criar/mover colunas. `checklists=false`, `labels=false`, `comments=false` etc. -> esconder o recurso. Modo só-checklist é cidadão de primeira classe. `write=false` -> UI somente leitura (sem handles de arrasto, sem botões de edição). `columns_mutable=false` (se existir na spec) -> colunas não editáveis.
- **Erros**: parse de `application/problem+json`; mostre `title`/`detail`, `errors[].pointer` junto ao campo; exiba `trace_id` num "copiar detalhes". 401 -> renovar sessão via BFF; 403 `insufficient-scope` -> aviso de permissão; 404 de board -> "indisponível"; 429 -> respeitar `Retry-After`.
- **Otimismo de UI**: aplique a mudança local imediatamente (mover, marcar item, editar título), mantenha uma fila de mutações por recurso (uma em voo por recurso), e **faça rollback** ao falhar, com aviso anunciado (aria-live) e opção de tentar de novo. Reconciliar com a resposta do servidor (versão/rank autoritativos).
- **Estados**: loading (esqueleto), erro (mensagem + tentar de novo), vazio (board sem cards, coluna vazia, sem permissão). Todos com texto, não só ícone.

## 4. Acessibilidade (WCAG 2.2 AA, bloqueante)
- **Mover card pelo teclado**: card focável (`tabindex` gerenciado, roving); `Espaço`/`Enter` pega o card, setas movem entre posições/colunas, `Espaço`/`Enter` solta, `Esc` cancela e devolve. Semântica ARIA: board como `region` rotulada; colunas como `list`/`group` com nome acessível e contagem; cards como `listitem`; estado de "pego" com `aria-grabbed` evitado (obsoleto) -> usar `aria-describedby`/instruções e `aria-live`.
- **Anúncios `aria-live` (polite)**: "Card X pego. Posição 2 de 5 em A fazer.", "Movido para Fazendo, posição 1 de 3.", "Movimento cancelado.", e erros/rollbacks (assertive só para erro). Região viva única e persistente (`LiveRegion`).
- **Alternativa sem arrasto (WCAG 2.5.7)**: toda ação de arrastar tem equivalente de ponteiro simples: menu "Mover para..." (coluna e posição) por botão no card, além do teclado.
- **Foco visível** (2.4.7, e 2.4.11 foco não obscurecido) com contraste >= 3:1; ordem de foco lógica; foco volta ao card movido após re-render; nada de armadilha de foco em diálogos (foco entra, `Esc` fecha, foco retorna ao gatilho).
- **Alvos >= 24x24 CSS px** (2.5.8) com espaçamento; ideal 44px em toque.
- **Contraste**: texto >= 4.5:1, UI >= 3:1, em claro e escuro; cor nunca é a única informação (categoria e prioridade com texto/ícone + nome acessível). Cores de coluna/label da paleta fechada ou `#RRGGBB` precisam ser validadas e ajustadas para contraste.
- **Reduced motion**: respeitar `prefers-reduced-motion` (sem animação de voo/rolagem suave; transições instantâneas).
- Nome acessível em todo controle; erros de formulário associados (`aria-describedby`); reflow em 320px sem rolagem bidimensional do conteúdo (o board pode rolar horizontalmente; alternativa de visão em lista por coluna no mobile); zoom 200%.

## 5. Segurança
- **Markdown sanitizado**: descrições e comentários (`description_format: markdown`) renderizados com sanitizador de allowlist (ex.: DOMPurify + parser sem HTML cru); sem `dangerouslySetInnerHTML` sem sanitização; links `rel="noopener noreferrer"` e apenas `http/https/mailto`; imagens remotas bloqueadas por padrão.
- **Sem segredo no bundle**: nenhum client_secret, token ou chave em `VITE_*`/`NEXT_PUBLIC_*`. O token fica no servidor: **BFF** com cookie `HttpOnly; Secure; SameSite=Lax`, que faz o `client_credentials`/troca e proxy para `/akanban/v1`. CSRF: token anti-CSRF ou `SameSite` estrito em mutações do BFF.
- **CSP** restritiva sem `unsafe-inline` para scripts. Nunca logar corpo de card/comentário em telemetria. Anexos são **referência por URL**: abrir em nova aba com `noopener`; não embutir conteúdo não confiável.
- PII: mostrar só `display_name`; nunca e-mail/telefone (não fazem parte do protocolo).
- Dados de demonstração e testes em domínio `.test`.

## 6. Testes (obrigatórios no gate local)
- **Unit/componente** (vitest + Testing Library): reducers, fila de mutações, rollback, 412 com merge, reuso de Idempotency-Key, capabilities escondendo UI. Teste de comportamento, visto **vermelho** antes do verde.
- **axe** (`@axe-core/playwright`/`vitest-axe`): zero violações WCAG 2.2 AA em todas as telas e estados (loading, erro, vazio, diálogo aberto, modo sem colunas).
- **Teclado** (Playwright): fluxo completo de pegar/mover/soltar/cancelar sem mouse, com asserção do conteúdo do `aria-live`; alvo >= 24px; foco visível.
- **Regressão visual** com baseline versionado (claro/escuro, mobile/desktop, reduced-motion); diff não intencional bloqueia.
- **Contra o servidor de referência**: e2e sobe `reference/server` com Postgres descartável e `AKANBAN_SEED=1`.
- Sem `.skip`, sem baixar threshold. Vitest com `--maxWorkers=2`.
- Gate em `tools/ci.sh`/local; sem CI remoto por commit (somente `workflow_dispatch` e tags).

## 7. Critérios de aceite
- [ ] Lê o discovery e adapta a UI às capabilities (inclusive só-checklist e somente leitura)
- [ ] Cria, edita, move (teclado, menu e arraste), conclui, exclui card; checklist com itens
- [ ] 412 recarrega e oferece merge; sem sobrescrita silenciosa
- [ ] Criação com Idempotency-Key estável em retry
- [ ] Cliente nunca envia `rank`
- [ ] Otimismo com rollback anunciado
- [ ] axe sem violações; teclado completo; alvos >= 24px; contraste; reduced-motion
- [ ] Markdown sanitizado; nenhum segredo no bundle; token via BFF
- [ ] TypeScript strict sem `any`/`@ts-ignore`; arquivos <= 750 linhas, funções <= ~50
- [ ] Testes verdes e baseline visual versionado

## 8. O QUE NÃO FAZER
- Não calcular, exibir nem enviar rank; não reordenar localmente sem confirmar pelo servidor.
- Não usar `X-Tenant-Id` ou qualquer header de identidade; o tenant vem do token (no BFF).
- Não guardar token em `localStorage` nem em variável de bundle.
- Não ignorar 412/428/422 nem engolir erros.
- Não depender só de arrastar; não depender só de cor.
- Não renderizar HTML de usuário sem sanitizar; não embutir anexos.
- Não implementar fora do contrato (`spec/openapi.yaml` manda); divergência vira issue na spec.
- Não introduzir lib de UI pesada sem justificar licença e versão verificadas.
- Não rodar a frota/testes em paralelo sem limite; usar `limitado.sh`.
