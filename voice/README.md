# 音声端末

「Hey Muse」と呼ぶと Muse との通話が始まり、声で返事する端末です。家電は、Muse が[この家の MCP サーバー](../README.md#muse-から操作する)を呼んで動かします。

機器は、一体型の SenseCAP Watcher を使います。[Raspberry Pi と reSpeaker](#raspberry-pi-と-respeaker-で動かす)、[Windows の PC](#windows-の-pc-で動かす) でも動きます。iPad の画面で話す場合は、[iPad の声の中継](relay/README.md)を見てください。どれも [Muse Gadget SDK](https://github.com/facebookincubator/muse-gadget-sdk) から作り、呼びかけの検出は端末の中だけで行うので、検出するまで音声は外に送りません。

どれも模擬の機器でだけ試していて、実機ではまだ確かめていません。

## SenseCAP Watcher で動かす

[SenseCAP Watcher](https://wiki.seeedstudio.com/watcher/) に、専用のファームウェアを書き込みます。マイク、スピーカー、画面が付いているので、ほかに要るのは 5V・1A 以上の USB 充電器だけです。Wi-Fi は 2.4 GHz を使います。

1. [SDK トークン](https://gadgets.muse.ai/settings/sdk-tokens)を、PC のユーザー環境変数 `MUSE_SDK_TOKEN` に保存する
2. 付属のケーブルで、Watcher の底面の USB 端子と PC をつなぎ、右上のホイールを3秒ほど押して電源を入れる
3. 次を実行する。途中でケーブルを抜かない

   ```powershell
   .\voice\watcher\flash.ps1
   ```

4. Muse アプリの設定 > デバイス > 開発者モードで「Allow community devices」をオンにし、「+」から `MuseGadget-…` を追加する。登録が済むと、スクリプトが待ち受けをオンにして終わる
5. 充電器につなぎ替えて置く

スクリプトは、先に端末ごとの工場出荷時のデータを `%LOCALAPPDATA%\HomeAssistantVoice\backup` に退避し、退避できなければ書き込みません。元のファームウェアでは、このデータがないと SenseCraft につながらないので、消さないでください。元に戻すときは、[Seeed のファームウェア](https://github.com/Seeed-Studio/SenseCAP-Watcher-Firmware)を書き込んでから、`flash.ps1 -Restore` で退避したデータを書き戻します。

### 更新

USB でつなぐのは最初だけです。その後は、端末が Wi-Fi で自分で更新します。起動してつながったあとと、毎日の午前4時ごろに、main の [release.txt](watcher/release.txt) を1回読み、新しい版があれば再起動して入れます。通話中は始めません。Muse への登録と設定は残ります。

署名かハッシュが合わなければ入れず、入れた版が Muse につながらなければ元の版に戻ります。同じ版は3回までしか試しません。

「Hey Muse」1回で、1つの用件に答えます。話し終わると端末がマイクを閉じ、返事か操作が終わると通話を切って、「Hey Muse」を待つ状態に戻ります。Muse が聞き返したときだけ、もう一度聞きます。顔の周りの緑の輪は、マイクが開いている印です。通話中にホイールを押すと、すぐに切れます。

呼んだ声より 10dB 以上小さい音は、話し声と数えません。テレビが同じくらい大きいと聞き分けられないので、マイクは話し始めから最長10秒で閉じます。時間と大きさは [one_turn.h](watcher/one_turn.h) で変えられます。

Watcher のマイクは1つで、テレビの声を消す処理は入れていません。英語の合成音声4種類と、その高さを変えた声の「Hey Muse」に朗読を混ぜて比べると、雑音抑制(RNNoise、WebRTC)を足しても、気づく割合はほとんど変わりませんでした(声がテレビより 6 dB 大きいとき、なし 65%、RNNoise 56%、WebRTC 68%)。扇風機のような一定の雑音には効きます。

通話ごとの長さ、音が途切れた回数、ルーターとインターネットまでの ping は、直近の8回分を端末に残します。Muse に「Watcher の device.health の voice_calls を見せて」と頼むと読めます。話した内容は残しません。

新しい版を出すには、[voice-watcher.yml](../.github/workflows/voice-watcher.yml) の番号を上げて Release を作り、`release.txt` を新しい番号と `watcher.zip` のハッシュに書き換えて main に入れます。

- 呼んだあと、待たずに続けて用件を話せます。通話がつながるまでの約2秒の声は、ためてから送ります。
- Muse が話している間はマイクが閉じるので、割り込んで話せません。
- 静かな状態が45秒続くか、ホイールを押すと、通話が終わります。
- 待ち受けは、端末の Settings > Sound > Wake word で切り替えられます。Muse に登録し直すとオフに戻るので、オンにし直してください。
- ホイールを長く押している間に話すと、文字で返事をします。

ファームウェアは、GitHub Actions([voice-watcher.yml](../.github/workflows/voice-watcher.yml))が作って Release に置きます。画面の顔は [face.c](watcher/face.c) です。SDK の標準のキャラクターは自由に配れないので、差し替えています。

## Raspberry Pi と reSpeaker で動かす

USB の [reSpeaker XVF3800](https://wiki.seeedstudio.com/respeaker_xvf3800_introduction/) を Raspberry Pi につなぎ、[Muse Gadget SDK](https://github.com/facebookincubator/muse-gadget-sdk) の Linux 版を動かします。

### 用意するもの

- Raspberry Pi 5(1GB で足りる)と、27W の電源、microSD カード。Pi 4 でも動く見込み
- reSpeaker XVF3800 と、データ通信ができる USB-C ケーブル
- スピーカー。reSpeaker には付いていないので、本体の 3.5 mm 端子か JST 端子につなぐ。別の機器から音を出すと、エコーを消せない
- Muse アプリと、[SDK トークン](https://gadgets.muse.ai/settings/sdk-tokens)

### 入れ方

1. [Raspberry Pi Imager](https://www.raspberrypi.com/software/) で、microSD に Raspberry Pi OS Lite(64-bit)を書き込む。設定で、ホスト名を `voice` にし、ユーザー名とパスワード、Wi-Fi、SSH を設定する
2. microSD を入れ、reSpeaker を USB につないで、電源を入れる
3. SDK トークンを、PC のユーザー環境変数 `MUSE_SDK_TOKEN` に保存する
4. Muse アプリの設定 > デバイス > 開発者モードで、「Allow community devices」をオンにする
5. PC で次を実行し、案内が出たら Muse アプリで端末を追加する

```powershell
.\voice\pi\setup.ps1 -Pi <ユーザー名>@voice.local
```

登録には、Raspberry Pi の Bluetooth を使います。新しい版にするときも、同じものを実行します。自動では更新しません。

### 使い方

- 「Hey Muse」は日本語の発音でもよい。[反応を試すページ](#端末がなくても反応を試す)で実際の声を試したところ、11回中10回反応した。合成音声のカタカナ読みには反応しないことがあるので、反応しにくければ英語に近い発音で呼ぶ
- 「Hey Muse」のあと、続けて用件を話す。接続中に話した分も Muse に届く
- 話しかけずに5秒たつか、会話が45秒途切れると通話が終わり、待ち受けに戻る
- 低い音が2つ鳴ったら、Muse につながらなかったので、呼び直す
- 本体のミュートボタンを押すと、マイクの音が送られなくなる

Raspberry Pi の `/etc/default/voice-terminal` に `VOICE_ARGS=--full-duplex` のように書くと、待ち受けの引数を足せます。書いたら `sudo systemctl restart voice-terminal` を実行します。

| 引数 | 効果 |
|---|---|
| `--full-duplex` | 返事の途中でも話しかけられる。スピーカーを reSpeaker につないだときだけ使う |
| `--wake-sensitivity high` | 呼びかけに気づきやすくなるが、誤検出も増える(`low` は逆) |

SDK を標準の設定で動かすと、Muse がその機械でコマンドを実行できます。この端末ではそれを外してあり、Muse が Raspberry Pi を操作することはできません。

うまく動かないときは、Raspberry Pi で `journalctl -u voice-terminal` を見ます。Pi を再起動すると reSpeaker が音を取れなくなる[不具合の報告](https://forum.seeedstudio.com/t/respeaker-xvf3800-hangs-after-computer-reboot/294782)があるので、起動のたびに reSpeaker も再起動しています。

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

GitHub Actions([voice.yml](../.github/workflows/voice.yml)、[voice-windows.yml](../.github/workflows/voice-windows.yml)、[voice-watcher.yml](../.github/workflows/voice-watcher.yml))が、`voice/` を変えるたびに次を確かめます。

- arm64 の Debian に入れて、サービスとして動く
- 合成音声の「Hey Muse」に反応し、日本語の普段の会話には反応しない
- 呼びかけから、用件が Muse に届き、返事がスピーカーに出て、待ち受けに戻る(仮想の音声機器を使うので x86 で行う)
- 期限の近いトークンの更新
- Windows の PC での登録の中継と、呼びかけから返事まで
- Watcher の工場出荷時のデータの退避、書き込み、書き戻し(ESP32-S3 の模擬の機器で行う)

Bluetooth での登録、reSpeaker の再起動、実際のマイクとスピーカーは、実機でしか確かめられません。
