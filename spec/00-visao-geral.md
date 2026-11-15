# akanban — Especificação v0.1.0

# Capítulo 0 — Visão geral

> Status: **rascunho normativo, versão 0.1.0 (instável)**. Idioma: português; termos técnicos e identificadores em inglês.

## §0.1 Objetivo

O **akanban** é um protocolo aberto e agnóstico de fornecedor para que ferramentas que organizam trabalho em *quadros* (boards), *colunas* (columns) e *cartões* (cards) — gerenciadores de tarefas, kanbans, listas de verificação, ferramentas de atendimento, CRMs, calendários — troquem esse trabalho de forma **interoperável, segura e auditável**.

O akanban resolve três problemas distintos, com custo de adoção crescente:

1. **Ler** o que uma ferramenta tem (checklists, cartões, prazos) sem conhecer a API proprietária dela (nível L1).
2. **Escrever** de modo seguro (concorrência otimista, idempotência, erros padronizados, paginação estável) (nível L2).
3. **Sincronizar** duas ou mais ferramentas de forma bidirecional, sem laços, sem perda silenciosa de dado e com resolução determinística de conflito (nível L3).

O akanban é descrito por quatro artefatos que juntos formam o contrato:

| Artefato | Papel | Natureza |
|---|---|---|
| Esta especificação (`spec/*.md`) | Semântica, regras, justificativas | **Normativa** (texto) |
| `spec/openapi.yaml` | Forma máquina-legível da API REST | **Normativa** (formato) |
| `spec/asyncapi.yaml` | Forma máquina-legível de eventos/webhooks | **Normativa** (formato) |
| `spec/schemas/*.json` | JSON Schema dos recursos e eventos | **Normativa** (formato) |

Em caso de divergência entre o texto e um artefato máquina-legível, o **texto desta especificação prevalece** e a divergência MUST ser tratada como defeito do artefato; ver §14.6.

## §0.2 Escopo

Dentro do escopo da v0.1.0:

- Modelo de dados: Workspace, Board, Column, Card, Checklist, ChecklistItem, Label, Comment, Attachment (por referência), Dependency, CustomField, Principal (capítulo 2).
- Identidade de recursos e vínculo entre ferramentas por `external_refs` (capítulo 3).
- Ordenação estável por *fractional index* (capítulo 4).
- API REST sob `/akanban/v1` (capítulo 5).
- Eventos CloudEvents e webhooks assinados (capítulo 6).
- Sincronização bidirecional por feed de mudanças (capítulo 7).
- Descoberta de capacidades (capítulo 8).
- Autenticação, autorização, multi-tenancy, limites, privacidade e segurança (capítulos 9 a 13).
- Conformidade (capítulo 14).

## §0.3 Não-objetivos

Os itens abaixo estão **fora** do escopo da v0.1.0 e uma implementação NÃO DEVE presumir que o protocolo os cobre:

- Transporte de **binários** de anexo. Anexos trafegam **por referência** (URL); o akanban nunca carrega bytes de arquivo.
- Chat, mensagens, e-mail, notificações push. O akanban não define canal de conversa; só comentários de cartão.
- Gestão de identidade de usuário final (cadastro, login, MFA de pessoas). O akanban autentica **clientes de máquina** (OAuth 2.1 client credentials); a identidade humana é do host.
- Time tracking, recorrência, templates, watchers, capas e compartilhamento: são **extensões** (`extensions`), não núcleo (ver §15.5).
- Edição colaborativa em tempo real (CRDT/OT) de texto. A concorrência é otimista por `version`.
- Protocolo de federação entre hosts sem cliente intermediário. A sincronização é feita por um *sincronizador* que fala akanban com ambos os lados.
- Busca textual avançada. O parâmetro `q` é opcional e sua semântica é *best effort*.
- Faturamento, planos, cotas comerciais.

## §0.4 Papéis

- **Host** (ou *servidor akanban*): sistema que implementa a API e é fonte de dados de um ou mais tenants.
- **Cliente**: aplicação que consome a API usando credenciais de máquina (`client_id`).
- **Sincronizador**: cliente que fala com dois hosts e mantém espelho entre eles (L3).
- **Receptor de webhook**: endpoint HTTPS do cliente que recebe eventos.
- **Principal**: referência opaca a uma pessoa, bot ou identidade externa (§2.14).
- **Tenant**: fronteira de isolamento de dados do host (capítulo 10).

## §0.5 Níveis de conformidade L1, L2, L3

Um host declara **um** nível em `GET /.well-known/akanban` (campo `level`). Os níveis são cumulativos.

| Nível | Nome | Garante | Requer (capabilities mínimas) |
|---|---|---|---|
| **L1** | Leitura | Ler boards, colunas (ou coluna implícita) e cartões/checklists. `write=false`; só `GET`/`HEAD`. | `write=false`; ao menos `checklists` OU cartões legíveis; descoberta; paginação keyset; erros RFC 9457; autenticação. |
| **L2** | CRUD | L1 + criar/alterar/excluir; ETag/`If-Match`; paginação; erros; idempotência. | `write=true`, `etag=true`, `idempotency=true`, `rank` ≠ `none` se `columns=true` ou cartões ordenáveis. |
| **L3** | Sync | L2 + webhooks assinados + changes feed + `external_refs` + tombstones. | `webhooks=true`, `sync=true`, `external_refs=true`. |

Regras:

- §0.5.1 O `level` declarado MUST ser coerente com as capabilities (ver §8.4). A suíte de conformidade verifica essa coerência.
- §0.5.2 Um host L1 MUST responder `501 capability-unsupported` a qualquer método de escrita; MUST NOT responder 404 mudo (ver §8.6).
- §0.5.3 Um host MAY declarar capabilities de nível superior ao seu `level` (por exemplo `webhooks=true` em um host L2); nesse caso a suíte as testa, e a falha delas é FAIL do nível declarado apenas se a capability foi declarada (ver §14.3).
- §0.5.4 Uma ferramenta "só checklist" (ver §8.7) é um host L1 ou L2 com `columns=false`, `labels=false`, etc.

## §0.6 Mapa dos documentos

| Cap. | Arquivo | Conteúdo |
|---|---|---|
| 0 | `00-visao-geral.md` | Este documento |
| 1 | `01-convencoes.md` | RFC 2119, termos, SemVer, formatos |
| 2 | `02-modelo.md` | Recursos, campos, invariantes |
| 3 | `03-identidade-e-external-refs.md` | Ids, `external_refs` |
| 4 | `04-ordenacao-rank.md` | Fractional index |
| 5 | `05-rest.md` | Convenções HTTP e endpoints |
| 6 | `06-eventos-e-webhooks.md` | CloudEvents, assinatura, entrega |
| 7 | `07-sync.md` | Sincronização bidirecional |
| 8 | `08-capacidades.md` | Discovery e degradação |
| 9 | `09-autenticacao-autorizacao.md` | OAuth 2.1, JWT, escopos |
| 10 | `10-multitenancy.md` | Isolamento |
| 11 | `11-limites-e-rate-limit.md` | Limites |
| 12 | `12-privacidade-lgpd.md` | Privacidade |
| 13 | `13-seguranca.md` | Considerações de segurança |
| 14 | `14-conformidade.md` | Suíte e níveis |
| 15 | `15-mapeamento-generico.md` | Apêndice informativo (ferramenta de tarefas típica→akanban) |
| 16 | `16-exemplo-crm-ordem-densa.md` | Apêndice informativo (exemplo: CRM com ordem densa→akanban) |
| 99 | `99-changelog.md` | Histórico |

Referências cruzadas usam o símbolo `§` seguido de capítulo.seção (por exemplo, §5.3.2). Os ids de checks da suíte citam essas seções.

## §0.7 Modelo mental

```mermaid
flowchart LR
  subgraph Host A
    WA[Workspace] --> BA[Board] --> CA[Column] --> KA[Card]
  end
  subgraph Host B
    WB[Workspace] --> BB[Board] --> CB[Column] --> KB[Card]
  end
  SYNC[Sincronizador L3] -- REST + changes --> WA
  SYNC -- REST + changes --> WB
  WA -- webhook CloudEvents --> SYNC
  WB -- webhook CloudEvents --> SYNC
  KA -. external_refs .- KB
```

## §0.8 Status da versão 0.1.0

- §0.8.1 A série `0.x` é **instável**: mudanças incompatíveis MAY ocorrer em *minor* (`0.1` → `0.2`), sempre com aviso no changelog (capítulo 99) e janela de depreciação quando viável (§1.6).
- §0.8.2 Itens marcados **[PROVISÓRIO]** podem mudar sem a janela normal. Atualmente: o namespace de `type` de CloudEvents (`akanban.v1.*`), pendente de decisão do mantenedor do protocolo (§6.2.1).
- §0.8.3 O prefixo de caminho `/akanban/v1` identifica a **versão major da API** (`v1`) e é independente da versão SemVer do protocolo (`0.1.0`). Enquanto o protocolo estiver em `0.x`, o prefixo permanece `/akanban/v1`.
- §0.8.4 A primeira implementação de referência (`reference/server`) e a suíte (`conformance/`) acompanham esta versão. O servidor de referência MUST passar 100% da suíte L3.
