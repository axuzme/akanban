#!/usr/bin/env bash
# tools/ci.sh — gate LOCAL por commit. O quê: vet+test do módulo raiz (conformance) e do
# servidor de referência (exige AKANBAN_TEST_DATABASE_URL de um Postgres descartável). Onde: dev.
set -euo pipefail
cd "$(dirname "$0")/.."
go vet ./... && go test ./...
if [ -n "${AKANBAN_TEST_DATABASE_URL:-}" ]; then
  (cd reference/server && go vet ./... && go test -race -count=1 ./...)
else
  echo "[ci] AKANBAN_TEST_DATABASE_URL ausente: testes do servidor de referência PULADOS (não é verde)" >&2; exit 3
fi
