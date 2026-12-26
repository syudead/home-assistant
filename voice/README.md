# 音声端末

[Muse Gadget SDK](https://github.com/facebookincubator/muse-gadget-sdk) で作る、声で家電を操作する端末です。「Hey Muse」と呼ぶと Muse との通話が始まり、声で返事します。家電は、Muse が[この家の MCP サーバー](../README.md#muse-から操作する)を呼んで動かします。

SDK 本体は変更せず、ウェイクワード、音声通話、日本語字幕を有効にしてビルドします。実機ではまだ確かめていません。

## 対応機種

| 機種 | 名前 |
|---|---|
| M5Stack CoreS3 | `cores3` |
| M5Stack CoreS3 Lite | `cores3lite` |
| M5Stack Stack-Chan | `stackchan` |
| Espressif ESP32-S3-BOX-3 | `box3` |
| Seeed SenseCAP Watcher | `watcher` |

Watcher は、SDK の開発元がウェイクワードからの通話を実測している唯一の機種です。ただし `flash.ps1` では書き込めません。先に出荷時データを退避する必要があるので、[SDK の手順](https://github.com/facebookincubator/muse-gadget-sdk/blob/main/esp32/devices/README.md)に従ってください。

## ファームウェアを作る

GitHub Actions の「voice」を実行すると、機種ごとの `voice-<機種>.zip` ができます(3日で消えます)。SDK トークンは入りません。手元で作るなら、ESP-IDF v6.0.3 の環境で `voice/build.sh <SDK のフォルダ> <機種> <出力先>` を実行します。

SDK を新しくするときは、`.github/workflows/voice.yml` の `SDK_COMMIT` を変えます。

## 書き込む

1. [SDK トークン](https://gadgets.muse.ai/settings/sdk-tokens)を発行し、PC に保存する(コミットや共有はしないこと)

   ```powershell
   [Environment]::SetEnvironmentVariable("MUSE_SDK_TOKEN", (Read-Host "token"), "User")
   ```

2. 端末を USB でつなぎ、書き込む

   ```powershell
   .\voice\flash.ps1 -Zip voice-cores3.zip -Port COM3
   ```

   最初の1回は、元のファームウェアを `%LOCALAPPDATA%\home-assistant\voice-backup` に退避します。更新では、ペアリングと Wi-Fi の設定は残ります。

3. Muse アプリの Settings > Devices > Developer mode で「Allow community devices」をオンにし、「+」から `MuseGadget-…` を追加する。Wi-Fi は 2.4 GHz を選ぶ

## 使うときの注意

- 起動の言葉は「Hey Muse」だけです。
- 待ち受け中の音声は端末の外に出ません。呼びかけを検出すると、通話が終わるまでマイクの音声を Muse に送ります。聞き間違いで始まることもあります。静かな状態が45秒続くか、ボタンを押すと終わります。
- Muse が話している間はマイクが閉じるので、割り込んで話せません。
- 待ち受けは、端末の Settings > Sound > Wake word で止められます。
