ARG VERSION=dev
ARG BUILD_TIME=unknown
ARG GIT_COMMIT=unknown
# 基础镜像可通过构建参数替换成镜像站地址（Docker Hub 直连不稳时用），默认官方。
ARG NODE_IMAGE=node:20-alpine
ARG GO_IMAGE=golang:1.26-alpine
ARG RUNTIME_IMAGE=alpine:3.20

FROM ${NODE_IMAGE} AS frontend-builder
WORKDIR /app/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
# 使用教程以外链原文的形式内联进前端（web/src/views/TutorialView.vue 用 ?raw 引用），
# 这里只复制 web/ 会找不到 ../../../docs/使用教程.md。
COPY docs/使用教程.md /app/docs/使用教程.md
RUN npm run build

FROM ${GO_IMAGE} AS backend-builder
ARG VERSION
ARG BUILD_TIME
ARG GIT_COMMIT
# 模块代理：国内直连 proxy.golang.org 会超时（构建机与 CI 都遇到过），
# 默认走国内镜像；需要时用 --build-arg GOPROXY=... 覆盖。
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}
WORKDIR /app/server
RUN apk add --no-cache gcc musl-dev
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=1 GOOS=linux go build \
	  -ldflags "-X smallgo/server/version.Version=${VERSION} -X smallgo/server/version.BuildTime=${BUILD_TIME} -X smallgo/server/version.GitCommit=${GIT_COMMIT} -X smallgo/server/version.AppName=提醒事项" \
	  -o /out/reminder .

FROM ${RUNTIME_IMAGE}
RUN apk add --no-cache ca-certificates tzdata
RUN adduser -D -u 1000 appuser
WORKDIR /app
COPY --from=backend-builder /out/reminder ./reminder
COPY --from=frontend-builder /app/web/dist ./static/dist
RUN mkdir -p /app/data && chown -R appuser:appuser /app
USER appuser
EXPOSE 8906
VOLUME ["/app/data"]
HEALTHCHECK --interval=30s --timeout=3s --retries=3 \
  CMD wget -qO- http://localhost:8906/api/version || exit 1
ENTRYPOINT ["./reminder"]
CMD ["-data-dir", "/app/data", "-web-dir", "./static/dist", "-device-type", "docker"]
