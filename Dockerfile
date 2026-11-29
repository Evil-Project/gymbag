# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal

ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=0.2.0
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags="-s -w -X gymbag/internal/cli.Version=${VERSION}" \
    -o /out/gymbag ./cmd/gymbag

FROM alpine:3.21

ARG VERSION=0.2.0
LABEL org.opencontainers.image.title="Gymbag" \
      org.opencontainers.image.description="Single-binary HTTP/HTTPS, SSH & Minecraft Proof-of-Work Gateway in pure Go" \
      org.opencontainers.image.source="https://github.com/Evil-Project/gymbag" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}"

RUN apk add --no-cache ca-certificates libcap \
    && adduser -D -u 10001 -h /app gymbag \
    && mkdir -p /app/certs \
    && chown -R gymbag:gymbag /app

COPY --from=builder /out/gymbag /usr/local/bin/gymbag
RUN setcap 'cap_net_bind_service=+ep' /usr/local/bin/gymbag

WORKDIR /app
COPY --chown=10001:10001 Gymbagfile /app/Gymbagfile

ENV GYMBAG_BIND=0.0.0.0 \
    GYMBAG_CONFIG=/app/Gymbagfile \
    GYMBAG_CERT_DIR=/app/certs \
    GYMBAG_AUTO_HOSTS=off

USER 10001:10001
EXPOSE 80 443 8443
VOLUME ["/app/certs"]

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD ["sh", "-c", "nc -z 127.0.0.1 \"${GYMBAG_HTTP_PORT:-80}\""]

ENTRYPOINT ["gymbag"]
CMD ["run", "--config", "/app/Gymbagfile"]
