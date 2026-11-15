# Servidor de referência do akanban v0.1.0.
# Contexto de build = RAIZ do repositório (o módulo usa `replace ... => ../..`):
#   docker build -f reference/server/Dockerfile -t akanban-reference-server .
# Bases pinadas por DIGEST (§37): para atualizar, resolva a tag de novo e troque o sha256 aqui:
#   docker buildx imagetools inspect golang:1.24-alpine
#   docker buildx imagetools inspect gcr.io/distroless/static-debian12:nonroot
# Runtime endurecido (orquestrador, não o Dockerfile): o rootfs não recebe escrita; o que precisar
# escrever (ex.: AKANBAN_SEED_CONFIG_OUT) vai num tmpfs.
#   docker run --read-only --tmpfs /tmp --cap-drop=ALL --security-opt no-new-privileges ...
FROM golang:1.24-alpine@sha256:8bee1901f1e530bfb4a7850aa7a479d17ae3a18beb6e09064ed54cfd245b7191 AS build
WORKDIR /src
COPY go.mod ./
COPY spec ./spec
COPY reference/server ./reference/server
WORKDIR /src/reference/server
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
RUN go build -ldflags="-s -w" -o /out/akserver ./cmd/akserver \
 && go build -ldflags="-s -w" -o /out/healthcheck ./cmd/healthcheck

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
LABEL org.opencontainers.image.title="akanban-reference-server" \
      org.opencontainers.image.description="Servidor de referencia do akanban" \
      security.read-only="true" \
      security.cap-drop="ALL" \
      security.no-new-privileges="true"
COPY --from=build --chown=65532:65532 /out/akserver /akserver
COPY --from=build --chown=65532:65532 /out/healthcheck /healthcheck
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD ["/healthcheck"]
ENTRYPOINT ["/akserver"]
