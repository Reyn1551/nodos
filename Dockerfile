FROM node:26-alpine AS web-builder
WORKDIR /app/web
COPY web/package.json web/package-lock.json ./
# No package in the lock file needs its install script, and that is where npm malware usually runs.
RUN npm ci --ignore-scripts
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS go-builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY agent/ ./agent/
COPY sdk/ ./sdk/
COPY web/embed.go ./web/embed.go
COPY --from=web-builder /app/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/nodos-server ./cmd/nodos-server \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/nodos-agent ./cmd/nodos-agent \
    && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/nodos-agent-linux-amd64 ./cmd/nodos-agent \
    && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o /out/nodos-agent-linux-arm64 ./cmd/nodos-agent

FROM alpine:3.25 AS agent
RUN apk add --no-cache ca-certificates tzdata docker-cli docker-cli-compose git \
    && mkdir -p /var/lib/nodos /var/backups/nodos \
    && chmod 0750 /var/lib/nodos /var/backups/nodos
COPY --from=go-builder /out/nodos-agent /usr/local/bin/nodos-agent
ENV GOMEMLIMIT=12MiB GOGC=50
VOLUME ["/var/lib/nodos", "/var/backups/nodos"]
ENTRYPOINT ["/usr/local/bin/nodos-agent"]

FROM alpine:3.25 AS server
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -g 10001 -S nodos \
    && adduser -u 10001 -S -G nodos -H -D nodos \
    && mkdir -p /data /opt/nodos-downloads \
    && chown 10001:10001 /data \
    && chmod 0700 /data \
    && chmod 0755 /opt/nodos-downloads
COPY --from=go-builder /out/nodos-server /usr/local/bin/nodos-server
COPY --from=go-builder /out/nodos-agent-linux-amd64 /opt/nodos-downloads/nodos-agent-linux-amd64
COPY --from=go-builder /out/nodos-agent-linux-arm64 /opt/nodos-downloads/nodos-agent-linux-arm64
RUN chmod 0755 /opt/nodos-downloads/nodos-agent-linux-*
ENV NODOS_AGENT_BIN_DIR=/opt/nodos-downloads GOMEMLIMIT=24MiB GOGC=50
USER nodos
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null 2>&1 || exit 1
ENTRYPOINT ["/usr/local/bin/nodos-server"]
CMD ["--addr", ":8080", "--data-dir", "/data"]
