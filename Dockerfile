# 実行ファイルは cgo を使わない静的バイナリなので、CPU ごとの違いは Go のクロスコンパイルで済む。
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY . .
ARG TARGETOS TARGETARCH TARGETVARIANT
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM scratch
# Nature Remo の API に HTTPS でつなぐためのルート証明書
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/ /usr/local/bin/
USER 65532:65532
EXPOSE 8123
ENTRYPOINT ["/usr/local/bin/home-assistant"]
CMD ["-addr", ":8123"]
