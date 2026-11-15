# Capítulo 12 — Privacidade e LGPD

Este capítulo traduz a Lei Geral de Proteção de Dados (Lei nº 13.709/2018) para requisitos de protocolo. Não substitui assessoria jurídica.

## §12.1 O que NUNCA trafega pelo akanban

O núcleo do akanban MUST NOT transportar, em nenhum campo, nem a implementação MUST aceitar:

1. **Binário de anexo** (bytes de arquivo). Só referência (`url`) (§2.16).
2. **Senhas, tokens, chaves de API, segredos** (inclusive em `extensions`, `custom_fields` ou texto de comentário *propositalmente*; o servidor MAY varrer e recusar padrões óbvios).
3. **E-mail, telefone, documento (CPF/CNPJ/RG), endereço, IP, geolocalização, user-agent** como campo do modelo.
4. **Conteúdo de mensagens de chat** fora do cartão (o akanban não é canal de mensagens).
5. **Dado pessoal sensível** (art. 5º, II: origem racial/étnica, convicção religiosa, opinião política, saúde, vida sexual, dado genético ou biométrico) sem **base legal declarada** pelo host. O akanban não oferece campo para tal; texto livre fica sob responsabilidade do controlador.

- §12.1.1 `akanbanorigin`, `trace_id`, `client_id` e ids opacos não são dado pessoal.
- §12.1.2 `Principal` expõe **apenas** id opaco + `display_name` (§2.13).

## §12.2 Dados pessoais presentes e base legal

| Dado | Onde | Base legal sugerida (art. 7º) |
|---|---|---|
| `display_name` | Principal, `assignees`, `author` | Execução de contrato (V) ou legítimo interesse (IX) |
| Texto de cartão/comentário (pode conter nome etc.) | `title`, `description`, `body` | Execução de contrato / legítimo interesse; conteúdo livre sob responsabilidade do controlador |
| Metadados de acesso | logs do host | Legítimo interesse / segurança (art. 7º IX; art. 46) |

- §12.2.1 O host (controlador ou operador) MUST declarar a base legal e finalidade em seu aviso; o akanban não as transporta.
- §12.2.2 `display_name` SHOULD permitir **pseudonimização** (apelido) pelo titular.
- §12.2.3 Hosts MUST tratar `display_name` e textos como dado pessoal em logs, backups e eventos.

## §12.3 Minimização

- §12.3.1 Eventos e respostas incluem somente o necessário. Eventos `deleted` não contêm snapshot (§6.2.4).
- §12.3.2 Logs do servidor NÃO guardam corpo de recurso, `display_name`, nem tokens; guardam `trace_id`, ids, status.
- §12.3.3 Mensagens de erro não ecoam o dado enviado (apenas o `pointer`).
- §12.3.4 O sincronizador e o receptor de webhook SHOULD armazenar somente o necessário ao espelho, não cópias completas por padrão.

## §12.4 Exclusão: tombstone com apagamento de conteúdo

- §12.4.1 `DELETE` vira **tombstone** e o servidor MUST **apagar imediatamente** o conteúdo pessoal: `title`, `description`, `text`, `body`, `name` (anexo/label), `display_name` associados, `custom_fields`, `assignees`, `extensions` (podem conter dados pessoais), restando `id`, `version`, `deleted_at`, `resource` (e, opcionalmente, `external_refs` por conter apenas ids técnicos).
- §12.4.2 O tombstone some após a retenção (`tombstone_retention_days`); então os ids deixam de existir também no feed.
- §12.4.3 Backups: o host MUST documentar o prazo de expiração dos backups que ainda contêm o conteúdo; a restauração de backup MUST reaplicar tombstones/exclusões posteriores.
- §12.4.4 Cópias em outbox: eventos `created/updated` pendentes de recursos depois excluídos MUST ser expurgados de conteúdo (ou o snapshot substituído por `null`) quando o recurso é excluído antes da entrega.

## §12.5 Direitos do titular

- §12.5.1 Pedido de exclusão/anonimização: o **host** apaga/anonimiza `display_name` e os comentários do titular (arts. 18, IV e VI). Não existe o evento `principal.erased` no núcleo: o host propaga como `updated` (ou `deleted`) dos recursos afetados.
- §12.5.2 **Espelhos** (sincronizadores e receptores) MUST propagar a exclusão em até **30 dias**; SHOULD em até **72 horas**.
- §12.5.3 Acesso/portabilidade (art. 18, II e V): o feed `/changes` e as listagens fornecem exportação completa em JSON estruturado; hosts SHOULD oferecer procedimento administrativo, fora do protocolo.
- §12.5.4 Correção (art. 18, III): via `PATCH`.

## §12.6 Retenção

- Tombstones: `tombstone_retention_days` (≥ 7; default 30).
- Chaves de idempotência: ≥ 24 h; o host SHOULD expurgar em ≤ 7 dias (a resposta guardada contém dados).
- Entregas de webhook: histórico de `deliveries` SHOULD ser retido ≤ 30 dias.
- Logs de auditoria: conforme política do host; sem conteúdo.

## §12.7 Transferência e operador

Ao sincronizar, o sincronizador age como **operador**; o contrato entre controladores (art. 39, 33 a 36) é fora do protocolo, mas implementações MUST permitir configuração de quais campos sincronizar (minimização) e DEVEM registrar quais campos de `display_name`/comentários são replicados.

## §12.8 Incidentes

Hosts MUST ter processo de resposta a incidente com comunicação à ANPD e aos titulares quando aplicável (art. 48). O akanban exige apenas que `trace_id` e `client_id` permitam reconstituir acessos.
