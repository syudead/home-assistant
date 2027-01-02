#!/usr/bin/env bash
# Muse Gadget SDK から、「Hey Muse」で起動して声で返事する SenseCAP Watcher のファームウェアを作る。
#   build.sh <SDK のフォルダ> <出力する zip> <番号>
# 番号は Release の watcher-<番号> と同じ。端末は、これより大きい番号が公開されたら自分で更新する。
# ESP-IDF v6.0.3 の環境で実行する。SDK トークンは入れない(書き込むときに端末へ送る)。
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
sdk=$(cd "$1" && pwd)
zip=$(realpath -m "$2")
number=$3
cd "$sdk/esp32"
mkdir -p components/muse/avatar
cp "$here/face.c" components/muse/avatar/muse_pixel.c
# one_turn.h: 1回呼んだら1つの用件で通話を終える。テレビの音が続いていても終わる
# quiet_wake.h: 「Hey Muse」が部屋の音よりどれだけ大きく届いたかを測る
cp "$here/one_turn.h" "$here/quiet_wake.h" components/muse/
# own-wake.patch: 自前で学習した検出器(voice/wakeword)を、SDK の検出器と合わせて使う
ww=components/muse_wakeword
cp "$here/own_wake.h" "$here/own_wake.S.in" "$here/../wakeword/detector.h" $ww/
cp "$here/../wakeword/models/own_wake.bin" $ww/models/
# call.patch: 呼んでから通話がつながるまでの約2秒の声をためて送る。返事の音は0.2秒ためてから鳴らす
# board.patch: SDK は通信の窓を16KBに限っている。Watcher でも64KBを使えるようにする。登録済みなら BLE を動かさない(約40KBと電波を使う)。
#   マイクが開いている印の輪は、エラーに見える赤から緑にする。
#   スピーカーへ送る待ち行列を深くし、返事の声を割れない範囲で大きくする。「>log」で起動後の記録を読める
# bench.patch: 声を出さずに USB から通話を試す(録音をマイクの代わりに流し、返事の音を取り出す)。検出器に届くマイクの音も50秒録れる(bench.rec)
# Wi-Fi での更新: SDK の仕組みを、端末が自分で始める
# link_record.c: 通話ごとの途切れと電波の具合を端末に残し、Muse の device.health から読めるようにする
cp "$here/self_update.c" "$here/update_plan.h" "$here/link_record.c" main/
git -C "$sdk" apply "$here/call.patch" "$here/board.patch" "$here/bench.patch" "$here/self-update.patch" "$here/own-wake.patch"

# ウェイクワード、声での返事、日本語の字幕(Noto は中国語用で、「気」「電」「動」など常用の漢字の多くが無い)
defaults="sdkconfig.defaults;devices/sdkconfig.muse;devices/sdkconfig.muse-sensecap-watcher"
defaults+=";devices/sdkconfig.muse-wakeword;devices/sdkconfig.muse-sensecap-watcher-wakeword"
defaults+=";devices/sdkconfig.muse-realtime-voice;devices/sdkconfig.muse-cjk;$here/sdkconfig"
b=build-voice
idf.py -B $b -DPROJECT_VER="$number.0.0" -DIDF_TARGET=esp32s3 -DSDKCONFIG=$b/sdkconfig -DSDKCONFIG_DEFAULTS="$defaults" build

# 依存関係で設定が黙って外れても、ビルドは通ってしまう
for c in MUSE_WAKEWORD_ENABLE MUSE_WAKEWORD_STARTS_CALL MUSE_REALTIME_VOICE MUSE_CJK_FONT \
    HOMEHUB_OTA_ENABLED HOMEHUB_OTA_BOOT BOOTLOADER_APP_ROLLBACK_ENABLE SECURE_SIGNED_ON_UPDATE_NO_SECURE_BOOT; do
    grep -qx "CONFIG_$c=y" $b/sdkconfig || { echo "CONFIG_$c が有効になっていません" >&2; exit 1; }
done
for c in HOMEHUB_TUNNEL PM_POWER_DOWN_CPU_IN_LIGHT_SLEEP; do
    ! grep -qx "CONFIG_$c=y" $b/sdkconfig || { echo "CONFIG_$c が有効です" >&2; exit 1; }
done
for c in LWIP_TCP_WND_DEFAULT=65535 LWIP_TCP_SND_BUF_DEFAULT=65535 LWIP_TCP_RECVMBOX_SIZE=64 \
    LWIP_TCP_OOSEQ_MAX_PBUFS=12 LWIP_TCP_SACK_OUT=y LWIP_TCP_TMR_INTERVAL=100 ESP_PHY_MAX_WIFI_TX_POWER=15 ESP_WIFI_DYNAMIC_RX_BUFFER_NUM=64 SPIRAM_TRY_ALLOCATE_WIFI_LWIP=y; do
    grep -qx "CONFIG_$c" $b/sdkconfig || { echo "CONFIG_$c になっていません" >&2; exit 1; }
done
grep -qx 'CONFIG_GADGET_SDK_TOKEN=""' $b/sdkconfig
# 標準のキャラクターが入っていないこと
! grep -q 'happy_anim\.c' $b/*.map || { echo '配れない絵が入っています' >&2; exit 1; }

mkdir -p "$(dirname "$zip")"
cp $b/muse-gadget.bin "$(dirname "$zip")/watcher.bin"     # Wi-Fi での更新用
python3 - "$b" "$zip" "$sdk" <<'P'
import json, sys, zipfile
from pathlib import Path
build, out, sdk = Path(sys.argv[1]), sys.argv[2], Path(sys.argv[3])
files = json.loads((build / "flasher_args.json").read_text())["flash_files"]
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    parts = []
    for offset, name in sorted(files.items(), key=lambda f: int(f[0], 16)):
        parts.append([offset, Path(name).name])
        z.write(build / name, Path(name).name)
    z.writestr("parts.json", json.dumps(parts))
    # SDK と、取り込んでいる部品と、依存しているコンポーネントのライセンス
    texts = {sdk / "LICENSE", sdk / "esp32/components/muse_wakeword/models/ATTRIBUTION.md"}
    for top in ("esp32", "xplat"):
        for p in (sdk / top).rglob("*"):
            kind = p.name.upper().startswith(("LICENSE", "LICENCE", "NOTICE", "COPYING")) or p.parent.name == "licenses"
            if kind and p.is_file() and p.suffix.lower() in ("", ".txt", ".md") and "build-voice" not in p.parts:
                texts.add(p)
    for p in sorted(texts):
        z.write(p, Path("licenses") / p.relative_to(sdk))
print(parts, len(texts), "licenses")
P
