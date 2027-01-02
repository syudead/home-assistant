# iPad の声の中継

iPad の画面(`/panel/`)の声を、Muse につなぐプログラムです。`home-assistant` のイメージに入っていて、`home-assistant` が動かします。入れ方と使い方は[リポジトリの README](../../README.md#ipad-で使う) にあります。

```
iPad のブラウザ ── HTTPS ── home-assistant(/api/voice)── ソケット ── 中継 ── Muse ── MCP で家電を操作
```

- 「Hey Muse」の検出は iPad の中で行う。気づくまで、音は iPad の外に出ない
- 中継は、「登録した声だけに反応」がオンなら登録した声かを確かめ、1つの用件が済んだら通話を切る。切り方は [Watcher の one_turn.h](../watcher/one_turn.h) と同じ
- 声の登録で保存するのは、声の特徴を表す数字だけ。録音は残さない
- **認証はない**ので、ポートは開かず、コンテナの中のソケットで待つ。`home-assistant` は、同じサーバーの画面から来た接続だけを通す

模擬の Muse と合成音声でだけ試していて、iPad の実機、実際の Muse、人の声ではまだ確かめていません。

## ファイル

- `relay.py` 画面と Muse の間のやり取り
- `one_turn.py` マイクを閉じるときと、通話を切るときの判断
- `voices.py` 声の登録と判定
- `register.ps1` `register.py` PC で Muse に登録し、HTTPS で中継に移す
- `Dockerfile` 部品だけを入れた土台のイメージ(`ghcr.io/syudead/home-assistant:voice-base`)
- `../../web/static/panel/` 画面。`voice.js` は DOM を使わないので、マイクと検出器を差し替えれば別のアプリでも使える

## 画面との取り決め

WebSocket 1本で、文字のメッセージは JSON、バイナリは 16ビット・24 kHz・モノラルの PCM です。

画面から送るもの:

| `t` | ほかの値 | 意味 |
|---|---|---|
| `call` | `wake` `before` `latency` `score` `rise` `room` | 通話を始める。`score` `rise` `room` は、検出器が気づいたときの数字(`missed` と同じ)。このあとに音を送る。`before` は、そのうち検出より前の音のバイト数。`wake` が偽なら、ボタンで始めたので声を判定しない |
| `missed` | `score` `rise` `room` | 「Hey Muse」に近い声があったが、反応しなかった。`score` は「Hey Muse」らしさ、`rise` は部屋の音より何 dB 大きかったか、`room` は部屋の音(dBFS) |
| `mic` | `mode` `label` `room` `loudest` `gain` `echo` `noise` `auto` `rate` | 1分ごとの、マイクの音の大きさ(dBFS)と、ブラウザの音の設定。音そのものは送らない |
| `test` `tested` | `mode`、`heard` `scores` など | 「聞こえ方を調べる」の始めと終わり。間に届いた音を `/data/voice/test-<mode>.pcm` に残し、3日で消す |
| `test-sound` | `mode` | その音を求める。`test-sound`(`bytes`)のあとに音が届く |
| `recent` | | 最近の呼びかけ、`missed`、最後の `mic` の数字を求める。`recent` で返る。声が届かない理由を調べるときに使う |
| `pause` | `minutes` | 試験で「Hey Muse」を流す間、通話を始めない。最長30分で、過ぎれば自分で戻る。0 ですぐ戻す。`paused` で返る |
| `hangup` | | 通話を切る |
| `enroll` | `index` | `index` 番目(0〜5)の声の登録を始める。このあとに音を送る |
| `enrolled` | | その音を送り終えた |
| `enroll-cancel` | | 登録をやめる |
| `enroll-save` | `name` | 6つの声を、この名前で保存する |
| `remove` | `id` | 登録した声を消す |
| `pair` | `identity` `pairing` `sdk_token` | Muse への登録を渡す。まだ登録がないときだけ受け取り、`paired` の `problem` で答える |
| `settings` | `only` `level` | 登録した声だけに反応するか、判定の厳しさ(1〜5) |

中継から届くもの:

| `t` | ほかの値 | 意味 |
|---|---|---|
| `state` | `muse` `match` `only` `level` `voices` | `muse` は `ready`、`waiting`(接続中)、`unpaired`(登録していない)。`match` は声の判定を使えるか |
| `call` | `state` | `listening`、`working`、`answering` |
| `heard` / `said` | `text` | 聞き取った文と、返事の文。返事は、それまでの全文が何度も届く |
| `flush` | | ためてある返事の音を捨てる |
| `end` | `why` `error` | 通話が終わった。`error` は、画面に出す文 |
| `enrolled` | `index` `problem` | 登録の1つを受け取った。`problem` があれば録り直す |

## 声の判定

初めは使わず、だれの声でも通します。画面の設定で「登録した声だけに反応」をオンにすると使います。

登録した6つの声どうしがどれだけ似ているかを人ごとに測り、そこから一定以上離れた声を断ります。「Hey Muse」だけではっきりしないときは、続く用件も最長2.5秒聞いて決めます。

合成音声の26人で試すと、標準の厳しさでは本人を断ることはほぼなく、別人の約5%を通しました。よく似た声は通るので、鍵の代わりにはなりません。

## 試し方

[voice-relay.yml](../../.github/workflows/voice-relay.yml) が、組み立てたコンテナの中で `tests/test_relay.py` を動かします。

画面までの通しの試験は手元で動かします。模擬の家電と Muse を使うので、家電は動かず、音も出ません。

```sh
go build -o paneltest ./web/paneltest
python voice/relay/tests/mics.py <piper の声> work
SDK_TESTS=<SDK の linux/tests> node voice/relay/tests/panel.cjs ./paneltest python <声のモデル> work
```

画面だけを見るなら `go run ./web/paneltest` を動かし、`http://localhost:8124/panel/` を開きます。

## 使っているもの

どれも Apache License 2.0 です。

- [Muse Gadget SDK](https://github.com/facebookincubator/muse-gadget-sdk) 通話と、「Hey Muse」の検出器。画面の `wake.js` は、検出器を変更せずにブラウザ用に組み立てたもので、[voice-try.yml](../../.github/workflows/voice-try.yml) が作る
- [3D-Speaker](https://github.com/modelscope/3D-Speaker) の CAM++ 声の特徴を求めるモデル
- [sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx) モデルを動かす部品

画面の `hey-muse.wav` は、検出器が動くかを画面が自分で確かめるための合成音声です。
