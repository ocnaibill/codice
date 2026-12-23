# Códice API. Two static binaries: the server and the local recovery command.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# CODICE_VERSION: the number of the version, or the commit this image is built from, shown on the "Sobre" screen.
ARG CODICE_VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/ocnaibill/codice/backend/internal/version.Version=${CODICE_VERSION}" -o /out/codice-api ./cmd/api \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/codice-admin ./cmd/codice-admin \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /updater/codice-updater ./cmd/codice-updater

# The updater (DEC-204): the command line of Docker and Compose, and the program that uses it. Off unless the owner turns it on.
FROM docker:29-cli AS updater
COPY --from=build /updater/codice-updater /usr/local/bin/
# /updates is shared with the API, which runs as uid 10001 and leaves its request there; /state is the updater's alone.
RUN mkdir -p /updates /state && chown 10001:10001 /updates && chmod 700 /state
ENV CODICE_UPDATES_DIR=/updates CODICE_UPDATER_STATE=/state
ENTRYPOINT []
CMD ["codice-updater", "serve"]

# The API stays the last stage: it is what a build without a target makes.
FROM alpine:3.21
# ca-certificates: to reach metadata providers over HTTPS. tzdata: readable timestamps.
# postgresql15-client: pg_dump and pg_restore for `codice-admin backup` and `restore`. Its major
# version must match the database server's (docker-compose.full.yml runs PostgreSQL 15).
# libarchive-tools: bsdtar, which opens the CBR (RAR) archives of comics; free, and what the worker uses too.
RUN apk add --no-cache ca-certificates tzdata postgresql15-client libarchive-tools \
 && addgroup -S -g 10001 codice && adduser -S -u 10001 -G codice codice \
 && mkdir -p /app/storage /backups /updates && chown codice:codice /app/storage /backups /updates
COPY --from=build /out/ /usr/local/bin/
USER codice
WORKDIR /app
ENV PORT=8080 CODICE_STORAGE_PATH=/app/storage
EXPOSE 8080
# Owner recovery and backups run inside this image: docker compose exec backend codice-admin help
HEALTHCHECK --interval=15s --timeout=4s --start-period=20s --retries=5 \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
CMD ["codice-api"]
