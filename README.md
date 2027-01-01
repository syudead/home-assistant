# home-assistant

家電を操作するソフトウェアです。Go で書いています。

家の機器を、メーカーによらず同じブラウザの画面(Web UI)かコマンドラインから操作できます。[Muse](#muse-から操作する) などの AI エージェントからも、MCP で操作できます。今つなげるのは、[Nature Remo](https://developer.nature.global/) に登録した家電、LAN の [Android TV と DIGA](#android-tv-と-diga-をつなぐ) です。

## 準備

1. Go 1.25 以上を用意する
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

## Docker で動かす(QNAP の Container Station)

PC の代わりに、常に動いている NAS などで Web UI を動かせます。イメージは main を更新するたびに `ghcr.io/syudead/home-assistant:latest` に公開されます(x86-64、ARM64、ARMv7)。

1. Container Station 3 の「アプリケーション」→「作成」に [compose.yaml](compose.yaml) の内容を貼る
2. `${NATURE_REMO_TOKEN:?…}` をトークンに置き換えて作成する
3. `http://<NASのIPアドレス>:8123` を開く

Windows からは、上の手順の代わりに次のスクリプトでも入れられます。NAS の SSH を有効にし、PC のユーザー環境変数 `NATURE_REMO_TOKEN` にトークンを保存しておきます。

```powershell
.\scripts\deploy-qnap.ps1 -Nas <NASのIPアドレス>
```

設定とトークンは NAS の `/share/Container/home-assistant` に置かれます。

このスクリプトは自動更新も登録します。NAS が1時間に1回、新しいイメージの有無を確かめ、変わったときだけダウンロードして入れ替えます。失敗しても次の回まで再試行しません。main に入った変更は、確認なしで NAS に反映されます。スクリプトをもう一度実行するのは、`compose.yaml` かトークンを変えたときだけです。自動更新を止めるには、NAS の `/etc/config/crontab` から `home-assistant/update.sh` の行を消し、`crontab /etc/config/crontab && /etc/init.d/crond.sh restart` を実行します。

コマンドで動かすなら、`compose.yaml` と同じフォルダの `.env` に `NATURE_REMO_TOKEN=…` を書いて `docker compose up -d` を実行します。新しい版にするには `docker compose pull && docker compose up -d` です。

**ログイン機能はない**ので、同じ LAN にいる人は誰でも家電を操作できます。ルーターのポート開放や myQNAPcloud でインターネットに公開しないでください。

## LAN の外から使う(Tailscale)

`compose.yaml` には [Tailscale](https://tailscale.com/) も入っています。スマートフォンを同じネットワーク(tailnet)に入れると、外出先からも Web UI を開けます。Muse を tailnet に入れて、Web UI の API から家電を呼ぶための土台でもあります。

1. `tailscale` コンテナのログに出る URL を開き、スマートフォンと同じアカウントでログインする(時間切れになると、コンテナが再起動して新しい URL が出る)
2. [Tailscale の管理画面](https://login.tailscale.com/admin/machines)で、`home-assistant` の「Disable key expiry」を選ぶ(選ばないと既定では180日で切れる)
3. スマートフォンの Tailscale をオンにして `http://home-assistant:8123/` を開く

- 外出先から開けるのは tailnet に入っている端末だけです。通信は Tailscale が暗号化します。
- `tailscale funnel` は使わないでください。インターネット全体に公開され、誰でも家電を操作できるようになります。
- Tailscale 上の名前 `home-assistant` を変えると開けなくなります。

## iPad で使う

`http://<NASのIPアドレス>:8123/panel/` は、iPad を部屋に置いて使うための画面です。エアコン、照明、テレビを1画面で操作でき、3分触らないと暗い時計になります。iPadOS 18.4 以降で使えます。

「Hey Muse」と呼んで、[Muse と声で話す](voice/relay/README.md)こともできます。だれの声でも使えます。登録した人の声にだけ反応させることもできます。声が使えないときも、家電の操作はそのまま使えます。

声を使うには、次の準備をします。NAS へのログインは要りません。

1. ブラウザは HTTPS の画面でしかマイクを使えないので、LAN の HTTPS のリバースプロキシから、NAS の 8123 番ポートに中継する。Caddy なら次のとおり。`Host` を書き換えないと、知らない名前として断る

   ```
   assistant.example.com {
       reverse_proxy <NASのIPアドレス>:8123 {
           header_up Host {upstream_hostport}
       }
   }
   ```

2. Windows の PC のユーザー環境変数 `MUSE_SDK_TOKEN` に [SDK トークン](https://gadgets.muse.ai/settings/sdk-tokens)を保存し、Muse アプリの設定 > デバイス > 開発者モードで「Allow community devices」をオンにする
3. Bluetooth のあるその PC で `.\voice\relay\register.ps1 -Site https://assistant.example.com` を実行し、案内が出たら Muse アプリの「+」から `MuseGadget-…` を追加する
4. iPad の Safari で `https://assistant.example.com/panel/` を開き、共有ボタンから「ホーム画面に追加」を選ぶ
5. 追加したアイコンから開き、右上のマイクを押して許可する。だれの声でも使える。特定の人の声にだけ反応させたいときは、設定の「登録を始める」で声を登録し、「登録した声だけに反応」をオンにする

- 声を使えるのは、画面を開いている間だけです。画面は自動では消えません。
- 登録は PC から `/data` に移し、PC には残しません。受け取るのは、まだ登録がないときだけです。やり直すときは、先に Muse アプリで端末を消します。
- 声は、x86-64 と ARM64 の NAS で使えます。

## Muse から操作する

Meta の AI エージェント Muse を Tailscale に参加させ、Web UI と同じサーバーの MCP `http://home-assistant:8123/mcp` を呼ばせます。インターネットに公開する必要はありません。

1. 上の「外出先から使う」の手順で、NAS を Tailscale に入れる
2. Muse を Tailscale に参加させる。初期設定では Muse が tailnet のほかの端末にも届くので、先にアクセス規則で行き先を NAS の 8123 番ポートだけに絞る
3. Muse に次の文を送る

```
Tailscale 経由で、自宅の家電を操作できるようにして。
手順書: https://raw.githubusercontent.com/syudead/home-assistant/main/muse/home-assistant.md
できたら機器の一覧だけ見せて。家電はまだ動かさないで。
```

MCP のツールは次のとおりです。

- `list_devices` 機器と、今の状態、できること
- `control_device` 操作を1つ送る。電源、温度調整、明るさ、音量の値、チャンネル、動画の URL、録画の再生と位置、アプリの起動と終了、文字の入力、ボタン(回数も指定できる)
- `control_devices` 複数の操作を順に送る。失敗したらそこで止まる
- `list_recordings` レコーダーの録画の一覧と検索
- `get_playback` 再生中の題名と位置
- `get_screen` テレビの画面の写し
- `list_reservations` レコーダーの録画予約の一覧。録画できないおそれのある予約も分かる

Streamable HTTP に対応した他の MCP クライアントからも使えます。**認証はない**ので、このポートに届く人は誰でも操作できます。

## Android TV と DIGA をつなぐ

LAN につながったテレビとレコーダーを、赤外線を使わずに操作します。

1. 機器の電源を入れ、IP アドレスを調べる。変わるとつながらなくなるので、ルーターの設定で固定しておく
2. Web UI のいちばん下の「LAN の機器の登録」で、種類、名前、IP アドレスを入力する
3. テレビなら、画面に出る6桁のコードを入力する

登録すると、再起動しなくても一覧に出ます。登録はサーバーの中に保存し、更新しても残ります(コンテナを削除すると消えます)。設定ファイルや NAS を触る必要はありません。テレビを操作するための鍵は、画面にも API にも出しません。

- **Android TV、Google TV**(AQUOS など): スマートフォンのリモコンアプリと同じ通信を使います。電源の状態と音量も分かります。状態が出ないときは、テレビが LAN から切れています。電源を切ると通信も止まる場合は、テレビの「クイック起動」を「入」にしてください。チャンネルや入力切換のボタンは、テレビによっては反応しません。
  - **ADB をつなぐ**と、画面の写し、再生中の内容、アプリの一覧と起動と終了、文字の入力も使えます。AQUOS(4T-C48CQ1)では、今映している放送の局名と番組名も分かり、動画を見たあとに元のチャンネルへ戻せます。テレビの設定で「ビルド」を7回押して開発者向けオプションを出し、「USB デバッグ」をオンにします。Web UI の登録の一覧で「ADB をつなぐ」を押し、テレビの画面に出る表示で常に許可を選びます。ADB はテレビのほとんどを操作できる仕組みですが、このサーバーは上の機能だけを使い、任意のコマンドは受け付けません。
- **DIGA**: Panasonic のレコーダーの LAN のリモコン機能を使います。仕様は公開されていないので、機種によって反応しないボタンがあります。電源が入っているかは分かりません。

保存先は環境変数 `HOME_ASSISTANT_DATA` のフォルダです。Docker では `/data`、省略すると利用者の設定フォルダになります。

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
- `androidtv/` Android TV とのペアリングと、共通 I/F につなぐ連携部
- `diga/` DIGA を共通 I/F につなぐ連携部
- `integrations/` 使う連携部を環境変数と、画面から登録した機器から組み立てる
- `web/` Web UI の画面と、画面が使う JSON API
- `mcpserver/` AI エージェントが使う MCP サーバー。`web/` が `/mcp` で公開する
- `cmd/home-assistant/` Web UI を起動するサーバー
- `cmd/homectl/` CLI
- `web/static/panel/` iPad 用の画面。`web/paneltest/` は、模擬の家電で画面を試すためのプログラム
- `scripts/` QNAP へ入れるスクリプト
- `voice/` 「Hey Muse」で話せる音声端末([手順](voice/README.md))と、iPad の声の中継([説明](voice/relay/README.md))
- `muse/` Muse などの AI エージェントに読ませる操作手順

### 機器を足すとき

1. `device.Integration`(一覧と状態を返す `Devices`、操作を送る `Send`)を実装したパッケージを作る
2. `integrations/integrations.go` に加える

Web UI、CLI、MCP は変えません。`device/devicetest` に模擬の実装があります。

テストは模擬の機器とサーバーを使うので、家電は動きません(`go test ./...`)。
