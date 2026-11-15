# Capítulo 13 — Considerações de segurança

## §13.1 Modelo de ameaças resumido

Atores: cliente legítimo; cliente de outro tenant; anônimo na internet; receptor de webhook malicioso ou comprometido; atacante de rede (replay, MITM); conteúdo malicioso dentro de campos de texto.

## §13.2 SSRF

- §13.2.1 O único vetor de requisição de saída iniciada por dados do cliente é a `url` de subscription de webhook. Aplicam-se §6.12 (bloqueio de redes privadas, validação na criação **e** a cada entrega, *pin* do IP resolvido, sem redirect, portas restritas).
- §13.2.2 `url` de anexo e de external_ref **não são buscadas pelo servidor** (apenas armazenadas). O servidor MUST NOT fazer *fetch* de `Attachment.url` (nem para preview, nem para calcular `sha256`).
- §13.2.3 Mensagens de erro de entrega não refletem conteúdo da resposta do alvo (§6.12.5).

## §13.3 Replay e integridade de webhooks

HMAC-SHA256 com `t` assinado; janela de 300 s; dedupe por `Akanban-Event-Id` ≥ 24 h; comparação em tempo constante (§6.9, §6.10). Segredos ≥ 32 bytes, rotação com dupla assinatura, nunca em log.

## §13.4 Mass assignment e BOLA/IDOR

- §13.4.1 Campos somente-leitura ou de controle (`id`, `version`, `created_*`, `tenant*`, `rank`, `deleted_at`, `completed_at`...) enviados pelo cliente ⇒ `422` (nunca aplicados, nunca ignorados em silêncio) (§5.6.4).
- §13.4.2 Validação estrita de corpo: campos desconhecidos fora de `extensions` ⇒ `422`.
- §13.4.3 Toda rota com id verifica pertencimento ao tenant **e** grant (BOLA/IDOR). Ids em corpos também (§10.2.4).
- §13.4.4 Operações em lote inexistentes no núcleo evitam amplificação; o `move` valida ambos os ids.

## §13.5 Enumeração

- `404` uniforme para inexistente/outro tenant/sem grant/tombstone (§9.5.2).
- Erros de autenticação genéricos; sem distinção de "cliente inexistente" vs "segredo errado" no `token_endpoint`.
- Cursores opacos e assinados; `X-Page-Limit` não vaza contagem.
- Sem `total` em listagens.

## §13.6 XSS e conteúdo ativo

- §13.6.1 Markdown (`description`, `body`) MUST ser sanitizado **na renderização**: HTML bruto removido ou escapado; `javascript:`, `data:` (exceto imagens seguras opcionais), `vbscript:` em links bloqueados; `rel="noopener noreferrer nofollow"` em links externos; sem scripts, `iframe`, `style` inline. O servidor NÃO armazena HTML renderizado como verdade.
- §13.6.2 Respostas JSON com `Content-Type: application/json` e `X-Content-Type-Options: nosniff`.
- §13.6.3 URLs de campos (`url` de custom field e de anexo) devem ser `https` (ou `http` sob política) sem `userinfo`; esquemas perigosos rejeitados (`422`).
- §13.6.4 Clientes que renderizam conteúdo akanban (UI) MUST tratá-lo como não confiável.
- §13.6.5 Cores aceitam apenas tokens ou `#RRGGBB` (evita injeção em CSS).

## §13.7 Anexos por referência

URL de anexo é conteúdo de terceiro: abrir só com cliente autorizado; verificar `sha256` quando presente; não presumir validade de links assinados; nunca baixar automaticamente no servidor.

## §13.8 DoS

- Limites de corpo (`413`), profundidade JSON, arrays, strings (§11).
- Rate limit por cliente (`429`).
- Paginação keyset limitada; `limit` clampado.
- Timeouts de entrada e de saída (webhook 10 s).
- Idempotência: chave com tamanho máximo; armazenamento limitado por cliente.
- Cascatas (excluir board com milhares de cartões) executadas de forma assíncrona/limitada, com `409`/`503` e `Retry-After` quando saturado.
- Custo de `q` e de `include_deleted` controlado.
- Argon2/hash de segredos de cliente com limite de concorrência no `token_endpoint`.

## §13.9 Cache

Respostas autenticadas: `Cache-Control: private, no-store` (ou `private, no-cache` + `ETag`); `Vary: Authorization`. Nunca servir, por cache compartilhado, resposta autenticada a anônimo. Apenas o discovery é cacheável publicamente.

## §13.10 Segredos

- Segredos de cliente e de subscription: gerados com CSPRNG, ≥ 32 bytes; armazenados com hash (cliente) ou cifrados (subscription); mostrados uma única vez.
- Nunca em log, em URL, em mensagens de erro, em eventos, em `extensions`.
- Rotação suportada (§6.11); revogação imediata de clientes.
- Ambientes não produtivos usam credenciais distintas das de produção.

## §13.11 Transporte

TLS ≥ 1.2, HSTS em produção, ciphers modernos. Webhooks só `https` em produção.

## §13.12 Efeitos externos fora de produção

Um host em ambiente não produtivo MUST NOT permitir que webhooks alcancem destinos reais não autorizados (rota nula/sink por padrão, lista de permissão pequena), para que testes de conformidade jamais disparem efeito externo real.

## §13.13 Cabeçalhos de segurança

`X-Content-Type-Options: nosniff`, `Cache-Control` adequado, `Strict-Transport-Security` (produção), `Content-Security-Policy: default-src 'none'` nas respostas de erro/JSON (defesa em profundidade).

## §13.14 Dependências

Implementações verificam nome, licença e versão de dependências; mantêm gates de vulnerabilidade em CI.
