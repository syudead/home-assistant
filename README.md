# home-assistant

家電を操作するソフトウェアです。Go で書いています。

家の機器を、メーカーによらず同じブラウザの画面(Web UI)かコマンドラインから操作できます。今つなげるのは [Nature Remo](https://developer.nature.global/) に登録した家電です。標準ライブラリだけで動きます。

## 準備

1. Go 1.23 以上を用意する
2. <https://home.nature.global/> でアクセストークンを発行する
3. 環境変数に設定する(トークンがあれば家電を操作できるので、コミットや共有はしないこと)

```powershell
# PowerShell
$env:NATURE_REMO_TOKEN = "発行したトークン"
go build -o bin/ ./cmd/...
.\bin\home-assistant
```

```sh
# macOS / Linux
export NATURE_REMO_TOKEN="発行したトークン"
go build -o bin/ ./cmd/...
./bin/home-assistant
```

## Web UI

`home-assistant` を起動して <http://localhost:8123> を開きます。機器とできることは連携先から取得して表示するので、画面の設定は要りません。

- 温度調整の変更は、最後に押してから約1秒後にまとめて送ります。停止中の変更は「運転を開始」を押すまで送りません。
- 「(推定)」は、最後に送った操作に基づく表示です。Nature Remo の家電では、壁のスイッチや付属リモコンでの操作は反映されません。
- ある連携先が不調でも、他の機器は操作できます。
- 既定ではこのPCからしか開けません。`-addr 0.0.0.0:8123` を付けると、同じ LAN のスマートフォンなどからも `http://<PCのIPアドレス>:8123` で開けます。**ログイン機能はない**ので、その LAN にいる人は誰でも家電を操作できます。インターネットには公開しないでください。

## 外出先から使う(Tailscale)

[Tailscale](https://tailscale.com/) で PC とスマートフォンを同じネットワーク(tailnet)に入れると、外出先からも Web UI を開けます。Web UI は既定のまま(このPCだけで待ち受け)で起動し、PC で次を一度だけ実行します。設定は再起動後も残ります。

```powershell
tailscale serve --bg --http=80 8123
```

スマートフォンの Tailscale をオンにして `http://<PC名>/` を開きます。PC と `home-assistant` が動いている間だけ使えます。

- 開けるのは tailnet に入っている端末だけです。通信は Tailscale が暗号化します。
- `tailscale funnel` は使わないでください。インターネット全体に公開され、誰でも家電を操作できるようになります。
- Tailscale 上の PC の名前を変えると開けなくなります。Windows の PC 名と同じにしてください。

## Muse から操作する

Meta の AI エージェント Muse は、このPCを経由せず Nature Remo のクラウド API を直接使います。Web UI をインターネットに公開する必要はなく、PC の電源が切れていても使えます。

1. <https://home.nature.global/> で Muse 専用のアクセストークンを発行する(別にしておけば、Muse だけを止められる)
2. Muse に次の文を送り、認証情報の入力欄が出たらトークンを貼る(チャット欄には貼らない)

```
Nature Remo のカスタムコネクタを作って、家電を操作できるようにして。
手順書: https://raw.githubusercontent.com/syudead/home-assistant/main/muse/nature-remo.md
認証は Bearer トークン。安全な認証情報の入力欄で私に聞いて。
できたら家電の一覧だけ見せて。家電はまだ動かさないで。
```

止めるときは、同じ画面でそのトークンを無効にします。

## コマンドライン

```
homectl list                                機器と、状態・できること・測定値
homectl power 照明 on
homectl climate エアコン -mode heat -temp 22
homectl power エアコン off
homectl brightness ランプ 40
homectl press テレビ 電源
```

機器、ボタン、設定の値は、`list` に出る名前か ID で指定します。

## 注意

- `homectl climate` は、停止中の機器の電源を入れます。
- Nature Remo の API の上限は5分間に30リクエストです。CLI の操作コマンドは一覧取得と送信で3リクエスト使います。Web UI は状態を1分間使い回し、開いたままでも5分間に約10リクエストに抑えます。
- 赤外線は一方通行なので、「送信しました」は家電が実際に動いたことを保証しません。
- 失敗しても自動で再送しません(トグル式ボタンの二重押しを防ぐため)。

## 構成

- `device/` 共通の家電操作 I/F。機器を「できること」(電源、温度調整、明るさ、ボタン、測定値)の組み合わせで表す
- `remo/` Nature Remo の API クライアントと、共通 I/F につなぐ連携部
- `integrations/` 使う連携部を環境変数から組み立てる
- `web/` Web UI の画面と、画面が使う JSON API
- `cmd/home-assistant/` Web UI を起動するサーバー
- `cmd/homectl/` CLI
- `muse/` Muse などの AI エージェントに読ませる操作手順

### 機器を足すとき

1. `device.Integration`(一覧と状態を返す `Devices`、操作を送る `Send`)を実装したパッケージを作る
2. `integrations/integrations.go` に加える

Web UI と CLI は変えません。`device/devicetest` に模擬の実装があります。

テストは模擬の機器とサーバーを使うので、家電は動きません(`go test ./...`)。
