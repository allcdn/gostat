FROM golang:1.24 AS build
WORKDIR /src
ARG GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}
COPY . .
RUN --mount=type=cache,target=/root/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/gostat ./cmd/gostat && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/gostat-demo ./cmd/gostat-demo

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata wget
WORKDIR /app
COPY --from=build /out/gostat /app/gostat
COPY --from=build /out/gostat-demo /app/gostat-demo
EXPOSE 8080
ENTRYPOINT ["/app/gostat"]

