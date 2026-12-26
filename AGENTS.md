<!-- BEGIN gerado -->
# AGENTS.md — akanban

Protocolo aberto (REST/OpenAPI e eventos) para kanban e checklists, com conformidade e servidor de referência.
Stack: Go (`go.mod`). Repositório público.

## Comandos (a partir da raiz deste repo)
- Gate local: `bash tools/ci.sh` (o servidor de referência exige `AKANBAN_TEST_DATABASE_URL`)
- Só o módulo raiz: `go vet ./... && go test ./...`

## Regras que mais quebram
- Git: `git add <paths que você escreveu>`. Vetado `-A`, `.`, `-u`, `--no-verify`.
- O que já aparecia em `git status` antes de você é trabalho alheio: não edite nem stageie.
- Repositório público: nenhum segredo, host, credencial ou detalhe de infraestrutura privada.
- Nunca publique release, tag ou deploy sem pedido explícito do dono.
- Mudança em `spec/` acompanha `reference/`, `conformance/` e os exemplos.
- Toda função com doc-comment. Nada de `.skip` para passar o gate.

## Leia antes
`README.md`.
<!-- END gerado -->
