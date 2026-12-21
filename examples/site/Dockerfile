# The site's image: a Go build only. The admin comes built into the openholm.com/core module, so no Node is needed.
FROM golang:1.26.11-alpine3.23 AS build
ENV CGO_ENABLED=0 GOFLAGS=-tags=nodynamic
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -o /out/openholm ./cmd/server

FROM alpine:3.23
RUN adduser -D -u 10001 openholm \
 && mkdir -p /data \
 && chown openholm:openholm /data
COPY --from=build /out/openholm /app/openholm
ENV OPENHOLM_ADDR=:8080 OPENHOLM_DATA_DIR=/data
USER openholm
HEALTHCHECK --interval=5s --timeout=3s --start-period=120s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/_health || exit 1
ENTRYPOINT ["/app/openholm"]
CMD ["serve"]
