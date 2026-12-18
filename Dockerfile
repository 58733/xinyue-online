# 多阶段构建：Go 编译 -> 极小运行镜像
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
# 目标 linux/amd64（Railway），CGO 关闭，纯静态
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata && mkdir -p /app/config /app/data
WORKDIR /app
COPY --from=build /out/server /app/server
COPY config/mockcfg /app/config/mockcfg
COPY config/asset /app/config/asset
COPY config/bootstrap /app/config/bootstrap
COPY web /app/web
ENV GAME_ADDR=:8080 MOCKCFG_DIR=/app/config/mockcfg ASSET_CONFIG_DIR=/app/config/asset DATA_DIR=/app/data BOOTSTRAP_SEED=/app/config/bootstrap/runtime.json WEB_DIR=/app/web
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
CMD ["/app/server"]
