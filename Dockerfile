# syntax=docker/dockerfile:1
# LocalRouter (Go)：前端已 go:embed 编入二进制，单端口 12002 同时服务 API 与页面。
#
#   docker build -t localrouter-go .
#   docker run -d -p 12002:12002 -v localrouter_data:/app/data localrouter-go

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/licorxj/localrouter/internal/version.Version=${VERSION}" \
    -o /out/localrouter .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata curl \
    && adduser -D -u 1001 app
ENV TZ=Asia/Shanghai HOST=0.0.0.0 BACKEND_PORT=12002 LOCALROUTER_DATA_DIR=/app/data
WORKDIR /app
COPY --from=build /out/localrouter /usr/local/bin/localrouter
RUN mkdir -p /app/data && chown -R app:app /app
USER app
EXPOSE 12002
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -fsS http://127.0.0.1:12002/api/health || exit 1
ENTRYPOINT ["/usr/local/bin/localrouter"]
