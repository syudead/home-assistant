# 実行ファイルは cgo を使わない静的バイナリなので、CPU ごとの違いは Go のクロスコンパイルで済む。
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY . .
ARG TARGETOS TARGETARCH TARGETVARIANT
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...
# 登録した機器の保存先。scratch ではフォルダも所有者も作れないので、ここで用意する
RUN mkdir /data

FROM scratch
# Nature Remo の API に HTTPS でつなぐためのルート証明書
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/ /usr/local/bin/
COPY --from=build --chown=65532:65532 /data /data
# compose は、VOLUME の中身をコンテナの作り直しのときに引き継ぐ。NAS の compose.yaml を変えずに済むよう、
# そちらには書かない(名前付きのボリュームに変えると、それまでの登録が消える)
VOLUME /data
ENV HOME_ASSISTANT_DATA=/data
USER 65532:65532
EXPOSE 8123
ENTRYPOINT ["/usr/local/bin/home-assistant"]
CMD ["-addr", ":8123"]
