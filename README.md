# home-assistant

家電を操作するソフトウェアです。Go で書いています。

今あるのは、[Nature Remo](https://developer.nature.global/) を Cloud API 経由で操作する部分です。標準ライブラリだけで動きます。

## 準備

1. Go 1.23 以上を用意する
2. <https://home.nature.global/> でアクセストークンを発行する
3. 環境変数に設定する(トークンがあれば家電を操作できるので、コミットや共有はしないこと)

```powershell
# PowerShell
$env:NATURE_REMO_TOKEN = "発行したトークン"
go build -o bin/ ./cmd/remo
.\bin\remo appliances
```

```sh
# macOS / Linux
export NATURE_REMO_TOKEN="発行したトークン"
go build -o bin/ ./cmd/remo
./bin/remo appliances
```

## 使い方

```
remo devices                           本体とセンサー値
remo appliances                        家電と、使えるボタン・信号の一覧
remo aircon エアコン -mode warm -temp 22
remo aircon エアコン -off
remo light 照明 on
remo tv テレビ power
remo signal 扇風機 電源
```

家電の名前は Nature Remo アプリで付けた名前です。ボタン名は機種ごとに違うので `appliances` で確認してください。

## 注意

- `aircon` は `-off` を付けない限り、停止中のエアコンの電源を入れます。
- API の上限は5分間に30リクエストです。操作コマンドは一覧取得と送信で2リクエスト使います。
- 赤外線は一方通行なので、「送信しました」は家電が実際に動いたことを保証しません。
- 失敗しても自動で再送しません(トグル式ボタンの二重押しを防ぐため)。

## 構成

- `remo/` Nature Remo の API クライアント。他のプログラムからも使える
- `cmd/remo/` 上のクライアントを使う CLI と、モックサーバーを使ったテスト(`go test ./...`)
