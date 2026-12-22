# Nature Remo で家電を操作する手順(AI エージェント向け)

Meta の Muse など、クラウドで動く AI エージェントが、利用者の自宅の家電を Nature Remo Cloud API で操作するための手順です。API は公開されているので、利用者の PC に接続する必要はありません。

## 接続

- ベース URL: `https://api.nature.global`
- 認証: `Authorization: Bearer <アクセストークン>`
- POST の本文: `application/x-www-form-urlencoded`(JSON ではない)
- 応答: JSON

アクセストークンは利用者が <https://home.nature.global/> で発行します。安全な認証情報の入力欄で受け取り、チャット、ログ、保存する手順には書かないでください。トークンがあれば、すべての家電を操作できます。

接続の確認には `GET /1/appliances` を使います。家電は動きません。

## 状態を見る

| 目的 | リクエスト |
|---|---|
| 家電の一覧、使えるボタン、エアコンの設定 | `GET /1/appliances` |
| 室温などのセンサー値 | `GET /1/devices` |

- 家電の名前は `nickname`、種類は `type`(`AC` `LIGHT` `TV` `IR` など)です。
- センサー値は `newest_events` にあり、`te` は温度、`hu` は湿度、`il` は照度、`mo` は人感です。機種により一部しかありません。
- エアコンは、`settings.button` が `power-off` なら停止中、空なら運転中です。
- 照明の `light.state` は最後に送った操作からの推定です。壁のスイッチなどでの操作は反映されません。

## 操作する

先に `GET /1/appliances` で家電の `id` と使える値を確かめます。推測した値は送らないでください。

### エアコン

`POST /1/appliances/{id}/aircon_settings`

| 項目 | 値 |
|---|---|
| `operation_mode` | `aircon.range.modes` のキー(`cool` `warm` `dry` など) |
| `temperature` | そのモードの `temp` にある値 |
| `temperature_unit` | `settings.temp_unit`。空なら `aircon.tempUnit` |
| `air_volume` | そのモードの `vol` にある値 |
| `air_direction` | そのモードの `dir` にある値 |
| `air_direction_h` | そのモードの `dirh` にある値 |
| `button` | 停止するときは `power-off`、運転するときは空 |

- 毎回すべての項目を送ります。変えない項目には、直前に取得した `settings` の `mode` `temp` `vol` `dir` `dirh` を入れます。その値が新しいモードの一覧になければ、空にします。
- `button` を空で送ると、**停止中のエアコンは電源が入ります**。

```sh
curl -X POST "https://api.nature.global/1/appliances/$ID/aircon_settings" \
  -H "Authorization: Bearer $NATURE_REMO_TOKEN" \
  -d operation_mode=warm -d temperature=22 -d temperature_unit=c \
  -d air_volume=auto -d air_direction=auto -d air_direction_h= -d button=
```

### 照明・テレビ・その他

| 種類 | リクエスト | 値 |
|---|---|---|
| 照明 | `POST /1/appliances/{id}/light` | `button` に `light.buttons[].name` のどれか |
| テレビ | `POST /1/appliances/{id}/tv` | `button` に `tv.buttons[].name` のどれか |
| 学習した信号 | `POST /1/signals/{signal_id}/send` | 本文なし。ID は `signals[].id` |

## 守ること

- 家電を動かすのは、利用者が頼んだときだけです。接続の確認や調査のために動かさないでください。
- どの家電か、何をするかがはっきりしなければ、送る前に利用者に聞いてください。
- POST が失敗やタイムアウトになっても、自動で再送しないでください。電源などのトグル式ボタンが二重に押される恐れがあります。
- API の上限は5分間に30リクエストで、同じ利用者の他のアプリとも分け合います。定期的な監視はせず、429 が返ったら `X-Rate-Limit-Reset`(UNIX 秒)まで待ってください。
- 赤外線は一方通行です。成功の応答は送信できたという意味なので、「動きました」ではなく「送信しました」と伝えてください。
