# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/bakguard ./cmd/bakguard

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -g 1000 -S bakguard \
    && adduser -u 1000 -S -G bakguard -H -D bakguard \
    && mkdir -p /data /etc/bakguard \
    && chown -R 1000:1000 /data

COPY --from=builder /out/bakguard /usr/local/bin/bakguard

USER bakguard
EXPOSE 8787
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8787/api/v1/health >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/usr/local/bin/bakguard"]
CMD ["server", "start", "--config", "/etc/bakguard/server.yaml"]
