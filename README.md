# akanban

Protocolo aberto, REST/OpenAPI 3.1 + eventos CloudEvents/AsyncAPI 3.0, para que ferramentas com kanban ou checklist (qualquer ferramenta pode implementá-lo) troquem boards, colunas, cards e checklists de forma uniforme.

| Campo | Valor |
|---|---|
| Licença | MIT-0 (SPDX `MIT-0`) |
| Status | **PRIVADO, v0.1.0, rascunho** (0.x = instável: mudança quebra só em minor, com aviso) |
| Prefixo de path | `/akanban/v1` |
| Descoberta | `GET /.well-known/akanban` (sem auth) |
| Eventos | CloudEvents 1.0, `type` = `akanban.v1.<recurso>.<verbo>` (namespace provisório) |
| Erros | RFC 9457, `type` = `urn:akanban:problem:<slug>` |

## Independência

O akanban é **independente de qualquer produto**: é uma série de protocolos (spec, OpenAPI, AsyncAPI, schemas) mais uma aplicação open-source de referência (servidor Go + Postgres, kanban web em React, suíte de conformidade), que **roda sozinha** e pode ser **hospedada de forma privada** por quem quiser. Não depende de nenhum produto ou serviço externo.

## Aviso

- Este repositório ainda é **privado**; torná-lo público é decisão separada do mantenedor, após auditoria.
- Domínio da documentação (`akanban.dev`, **placeholder provisório**, ver changelog), namespace dos eventos (`akanban.v1`) e política de versionamento seguem pendentes de decisão.

## Níveis de conformidade

| Nível | O que a ferramenta oferece | Mínimo |
|---|---|---|
| **L1** | Leitura de boards/cards/checklists (`write=false`) | discovery + `GET` de workspaces, boards, cards, checklists, items |
| **L2** | CRUD completo, ETag/If-Match, paginação por cursor, erros RFC 9457, idempotência | L1 + escrita, `Idempotency-Key`, rank por `move` |
| **L3** | Sync bidirecional | L2 + webhooks assinados, feed `/changes`, `external_refs`, tombstones |

O nível declarado precisa bater com as capabilities declaradas; a suíte verifica a coerência. Detalhe em `docs/ADOPTION.md`.

## Estrutura

```
spec/                 especificação normativa (capítulos), openapi.yaml, asyncapi.yaml, schemas/, test-vectors/
conformance/          suíte de conformidade (Go, só stdlib): cmd/akconform, runner, sigverify
reference/server/     servidor de referência (Go + Postgres), passa 100% do L3
reference/web/        BRIEF.md: kanban de referência em React (UI de referência)
docs/                 ADOPTION.md (guia de adoção)
examples/             exemplos de payloads e chamadas
LICENSE               MIT-0 (MIT No Attribution)
```

## Como rodar

Pré-requisitos: Go 1.24+ e Docker (apenas para o Postgres descartável do servidor de referência).

Testes do módulo (raiz `github.com/axuzme/akanban`):

```bash
go test ./...
```

Servidor de referência (Postgres descartável; use porta livre e senha própria, e pare o container ao final):

```bash
export PGPW="$(openssl rand -hex 16)"
docker run --rm -d --name akanban-pg -e POSTGRES_PASSWORD="$PGPW" -p 127.0.0.1:55432:5432 postgres:17-alpine
export DATABASE_URL="postgres://postgres:$PGPW@127.0.0.1:55432/postgres?sslmode=disable"
export JWT_SECRET='troque-por-um-segredo-dev-com-32-bytes-ou-mais'
export AKANBAN_BASE_URL='http://127.0.0.1:8080'
export AKANBAN_SEED=1 AKANBAN_ALLOW_INSECURE_WEBHOOK_TARGETS=true   # somente dev/teste
go run ./reference/server/cmd/akserver
# ao terminar:
docker stop akanban-pg
```

Suíte de conformidade contra um servidor (o de referência ou o de uma ferramenta):

```bash
cp conformance/conf.example.json conf.json   # ajuste base_url e credenciais
go run ./conformance/cmd/akconform -config conformance/conf.example.json
# opções úteis: -level 3  -json out.json  -md out.md  -only <capacidade>  -strict
```

Exit code 0 somente se não houver FAIL. A suíte só testa o que a ferramenta declara; o que não é declarado aparece como SKIP com motivo.

## Documentos

- Especificação: [`spec/`](spec/)
- Guia de adoção: [`docs/ADOPTION.md`](docs/ADOPTION.md)
- Brief do kanban de referência: [`reference/web/BRIEF.md`](reference/web/BRIEF.md)

## Licença

[MIT-0](LICENSE) (MIT No Attribution, SPDX `MIT-0`), © 2026 akanban contributors. Vale para o código, os schemas, a especificação e os exemplos.

- Livre para qualquer uso: open source, privado ou comercial; copiar, modificar, publicar, distribuir e vender.
- Atribuição é apreciada, mas **não é exigida**.
- Sem garantia de nenhum tipo e sem responsabilidade dos autores.
- Nota não vinculante (o texto da MIT-0 permanece intocado): usar este código, a spec e os exemplos para treinar, ajustar ou avaliar modelos de IA é bem-vindo e permitido pela MIT-0, sem atribuição.

## Privacidade

O protocolo não transporta binários de anexo (apenas referência por URL), senhas/tokens, e-mail, telefone, documentos, IP nem geolocalização. Exclusão vira tombstone com conteúdo apagado. Dados de teste usam apenas domínio `.test`.
