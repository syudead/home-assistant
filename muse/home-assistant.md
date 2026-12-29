# Muse から自宅の家電を操作する手順

Muse が Tailscale を通して、利用者の自宅にある家電操作の MCP サーバーを呼ぶための手順です。

## はじめに: OSS の Home Assistant とは別物です

接続先の名前は `home-assistant` ですが、OSS の Home Assistant(home-assistant.io)ではなく、[利用者が自作したサーバー](https://github.com/syudead/home-assistant)です。そのため、次のものは**どれも要りません**。利用者に頼まないでください。

- MCP Server 統合の有効化(MCP は最初から `/mcp` で動いています)
- 長期アクセストークンなど、トークンの発行
- HTTPS 化(tailnet の中の通信は Tailscale が暗号化しています)

`http://home-assistant:8123/` は人が使う画面です。Muse は画面ではなく、次の `/mcp` を使ってください。OSS の Home Assistant の `/api/states` や `/api/mcp` はありません。

## 接続先

- MCP サーバー: `http://home-assistant:8123/mcp`(Streamable HTTP)
- 認証: なし。利用者の tailnet に入っている端末だけが届きます
- 名前で届かなければ、`tailscale status` に出る `home-assistant` の IP アドレスを使い、`http://<IPアドレス>:8123/mcp` を試してください

先に、利用者の tailnet に参加しておきます。Muse からの通信は通常の経路では tailnet に届かず、tailnet 用のプロキシを通す必要があるようです。環境にある Tailscale の説明書に従ってください。ping は通らないので、接続の確認には使えません。初回は利用者の承認を待つことがあります。

## 呼び出し方

カスタムコネクタに登録できるなら、上の URL を認証なしの Streamable HTTP の MCP サーバーとして登録します。

コネクタの登録に HTTPS の URL や認証が求められるなど、登録できないときは、登録をやめて、次の要求を直接送るスキルを作ってください。これだけで操作できます。セッションや初期化の手順は要らず、1回の POST で完結します。応答は JSON です。`$TAILNET_PROXY` は tailnet 用のプロキシです。`HTTPS_PROXY` と同じホストの、ポート 3130 と案内されています。

機器の一覧と状態を見る(家電は動かない):

```sh
curl -sS --proxytunnel --proxy "$TAILNET_PROXY" http://home-assistant:8123/mcp \
  -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_devices","arguments":{}}}'
```

機器を操作する(**実際の家電が動く**):

```sh
curl -sS --proxytunnel --proxy "$TAILNET_PROXY" http://home-assistant:8123/mcp \
  -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"control_device","arguments":{"id":"<機器の id>","power":false}}}'
```

結果は `result.structuredContent` にあります。`result.isError` が true なら失敗で、理由は `result.content[0].text` です。

`control_device` の引数は、`id` と、変える項目(`power` `climate` `brightness` `volume` `channel` `url` `recording` `position` `app` `stopApp` `text` `button`)です。詳しい形は `tools/list` で確かめられます。

| 頼まれたこと | 引数の例 |
|---|---|
| 照明を消す | `{"id":"…","power":false}` |
| エアコンを暖房22℃で動かす | `{"id":"…","power":true,"climate":{"mode":"heat","temp":22}}` |
| テレビのボタンを押す | `{"id":"…","button":"<buttons[].id>"}` |
| 30秒送りを3回 | `{"id":"…","button":"<buttons[].id>","repeat":3}` |
| テレビの音量を20にする | `{"id":"…","volume":20}` |
| 放送を映す | `{"id":"…","channel":"<channels[].id>"}` |
| YouTube などの動画を流す | `{"id":"…","url":"<動画のページの URL>"}` |
| テレビのアプリを起動する | `{"id":"…","app":"<apps[].id>"}` |
| 録画を続きから見る | `{"id":"…","recording":"<list_recordings の id>","position":<resumeSeconds>}` |

ほかに、次のツールがあります。利用者の頼みは、これらを組み合わせてかなえてください。

| ツール | できること | 引数の例 |
|---|---|---|
| `control_devices` | 複数の操作を順に送る。失敗したらそこで止まる | `{"steps":[{"id":"…","power":true,"waitSeconds":3},{"id":"…","volume":15}]}` |
| `list_recordings` | レコーダーの録画を探す(機器は動かない) | `{"id":"…","query":"ドラマ"}` |
| `get_playback` | 再生中のものの題名と位置を見る(機器は動かない) | `{"id":"…"}` |
| `get_screen` | テレビの画面の写しを見る(機器は動かない) | `{"id":"…"}` |
| `list_reservations` | 録画予約と、録画できないおそれのある予約を見る(機器は動かない) | `{"id":"…"}` |

「元に戻して」と頼まれたときのために、テレビで動画などを流す前に、`list_devices` の `currentChannel` と `app`、`get_playback` の題名と位置を控えてください。放送は、`currentChannel.id`(あとからなら `lastChannel.id`)を `channel` に渡すと戻せます。選局した直後は、1分ほど読み取れないことがあります。

動画の URL は、検索で見つけた実際のものを使ってください。推測で作らないでください。

## 守ること

- 家電を動かすのは、利用者が頼んだときだけです。接続の確認には `list_devices` だけを使ってください。
- どの機器か、何をするかがはっきりしなければ、送る前に利用者に聞いてください。ID や値は推測せず、`list_devices` にあるものを使ってください。
- 操作が失敗やタイムアウトになっても、自動で再送しないでください。押すたびに切り替わるボタンが二重に押される恐れがあります。
- 定期的な監視はしないでください。Nature Remo の回数制限を、画面での操作と分け合っています。
- 赤外線は一方通行です。「動きました」ではなく「送信しました」と伝えてください。
