# remo-poc

Nature Remo を [Cloud API](https://developer.nature.global/) 経由で操作する Go 製 CLI の POC です。標準ライブラリだけで動きます。

## 準備

1. Go 1.23 以上を用意する
2. <https://home.nature.global/> でアクセストークンを発行する
3. 環境変数に設定する(トークンがあれば家電を操作できるので、コミットや共有はしないこと)

```powershell
# PowerShell
$env:NATURE_REMO_TOKEN = "発行したトークン"
go build
.\remo-poc appliances
```

```sh
# macOS / Linux
export NATURE_REMO_TOKEN="発行したトークン"
go build
./remo-poc appliances
```

## 使い方

```
remo-poc devices                           本体とセンサー値
remo-poc appliances                        家電と、使えるボタン・信号の一覧
remo-poc aircon エアコン -mode warm -temp 22
remo-poc aircon エアコン -off
remo-poc light 照明 on
remo-poc tv テレビ power
remo-poc signal 扇風機 電源
```

家電の名前は Nature Remo アプリで付けた名前です。ボタン名は機種ごとに違うので `appliances` で確認してください。

## 注意

- `aircon` は `-off` を付けない限り、停止中のエアコンの電源を入れます。
- API の上限は5分間に30リクエストです。操作コマンドは一覧取得と送信で2リクエスト使います。
- 赤外線は一方通行なので、「送信しました」は家電が実際に動いたことを保証しません。
- 失敗しても自動で再送しません(トグル式ボタンの二重押しを防ぐため)。

## 構成

- `remo/` API クライアント。他のプログラムからも使える
- `main.go` CLI
- `main_test.go` モックサーバーを使ったテスト(`go test ./...`)
