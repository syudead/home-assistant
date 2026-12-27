# 音声端末

「Hey Muse」と呼ぶと Muse との通話が始まり、声で返事する端末です。家電は、Muse が[この家の MCP サーバー](../README.md#muse-から操作する)を呼んで動かします。

USB の [reSpeaker XVF3800](https://wiki.seeedstudio.com/respeaker_xvf3800_introduction/) を QNAP につなぎ、[Muse Gadget SDK](https://github.com/facebookincubator/muse-gadget-sdk) の Linux 版をコンテナで動かします。呼びかけの検出はコンテナの中だけで行い、検出するまで音声は外に送りません。

仮想の音声機器と模擬の Muse で試しています。実機ではまだ確かめていません。

## 用意するもの

- QNAP(x86-64)と reSpeaker XVF3800
- スピーカー。reSpeaker には付いていないので、本体の 3.5 mm 端子か JST 端子につなぐ。別の機器から音を出すと、エコーを消せない
- Bluetooth のある Windows PC。登録のときに1回だけ使う
- Muse アプリと、[SDK トークン](https://gadgets.muse.ai/settings/sdk-tokens)

## 入れ方

1. reSpeaker を QNAP の USB につなぐ
2. SDK トークンを、PC のユーザー環境変数 `MUSE_SDK_TOKEN` に保存する
3. PC で次を実行し、案内が出たらスマートフォンの Muse アプリで端末を追加する

```powershell
.\voice\setup.ps1 -Nas <NASのIPアドレス>
```

スクリプトは NAS の `/share/Container/home-assistant-voice` に設定を置き、登録し、待ち受けを始めます。`home-assistant` と同じく、NAS が1時間に1回だけ新しい版を確かめて入れ替えます。

NAS に Bluetooth は要りません。PC は暗号化されたやり取りを中継するだけで、登録の情報は NAS にだけ残ります。

## 使い方

- 「Hey Muse」は日本語の発音でもよい。[反応を試すページ](#端末がなくても反応を試す)で実際の声を試したところ、11回中10回反応した。合成音声のカタカナ読みには反応しないことがあるので、反応しにくければ英語に近い発音で呼ぶ
- 「Hey Muse」のあと、続けて用件を話す。接続中に話した分も Muse に届く
- 話しかけずに5秒たつか、会話が45秒途切れると通話が終わり、待ち受けに戻る
- 低い音が2つ鳴ったら、Muse につながらなかったので、呼び直す
- 本体のミュートボタンを押すと、マイクの音が送られなくなる

`/share/Container/home-assistant-voice/.env` の `VOICE_ARGS` で、待ち受けの引数を足せます。

| 引数 | 効果 |
|---|---|
| `--full-duplex` | 返事の途中でも話しかけられる。スピーカーを reSpeaker につないだときだけ使う |
| `--wake-sensitivity high` | 呼びかけに気づきやすくなるが、誤検出も増える(`low` は逆) |

SDK を標準の設定で動かすと、Muse がその機械でコマンドを実行できます。この端末ではそれを外してあり、Muse が NAS を操作することはできません。

## Windows の PC で動かす

reSpeaker がなくても、PC のマイクとスピーカーで同じ端末を動かせます。WSL も Docker も要りません。

1. SDK トークンを、ユーザー環境変数 `MUSE_SDK_TOKEN` に保存する
2. `.\voice\pc.ps1` を実行し、案内が出たらスマートフォンの Muse アプリで端末を追加する(初回だけ)
3. 「Hey Muse」と呼び、続けて用件を話す。止めるには Ctrl+C を押す

使うものは `%LOCALAPPDATA%\HomeAssistantVoice` にだけ置き、Windows の設定は変えません。やめるときは、Muse アプリで端末を削除し、このフォルダを消します。`state` フォルダには Muse への登録が入っているので、よそへ写さないでください。

返事の途中で話しかけられるようにするには、ヘッドホンを使い、`$env:VOICE_ARGS = '--full-duplex'` を設定してから実行します。

## 端末がなくても反応を試す

[try/](try/) は、同じ検出器をブラウザで動かし、PC やスマートフォンのマイクか録音したファイルで「Hey Muse」への反応を確かめるページです。`try/build.sh` で検出器 `wake.js` を作り、`index.html`、`detect.js` と同じ場所に置いて開きます。

## テスト

GitHub Actions([voice.yml](../.github/workflows/voice.yml))が、`voice/` を変えるたびに次を確かめ、main では `ghcr.io/syudead/home-assistant:voice` に公開します。

- 合成音声の「Hey Muse」に反応し、日本語の普段の会話には反応しない
- 呼びかけから、用件が Muse に届き、返事がスピーカーに出て、待ち受けに戻る
- PC の Bluetooth を中継した登録と、期限の近いトークンの更新
- 登録用の部品が Windows で組み立てられる
