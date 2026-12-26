#!/bin/bash
# Muse Gadget SDK から、「Hey Muse」で起動して声で返事する端末のファームウェアを作る。
#   voice/build.sh <SDK のフォルダ> <機種> <出力先>
# ESP-IDF v6.0.3 の環境で実行する。SDK トークンは入れない(書き込むときに端末へ送る)。
set -euo pipefail
sdk=$(cd "$1" && pwd); board=$2; mkdir -p "$3"; out=$(cd "$3" && pwd)
case $board in
    cores3)     profile=m5stack-cores3 ;;
    cores3lite) profile=m5stack-cores3lite ;;
    stackchan)  profile=m5stack-stackchan ;;
    box3)       profile=espressif-box-3 ;;
    watcher)    profile=sensecap-watcher ;;
    *) echo "対応していない機種です: $board" >&2; exit 2 ;;
esac
cd "$sdk/esp32"
defaults="sdkconfig.defaults;devices/sdkconfig.muse;devices/sdkconfig.muse-$profile"
defaults+=";devices/sdkconfig.muse-wakeword"
# 機種ごとのウェイクワード用の調整は、ある機種とない機種がある
if [ -f "devices/sdkconfig.muse-$profile-wakeword" ]; then
    defaults+=";devices/sdkconfig.muse-$profile-wakeword"
fi
# 声での返事と、日本語の字幕
defaults+=";devices/sdkconfig.muse-realtime-voice;devices/sdkconfig.muse-cjk-noto"

b=build-voice-$board
idf.py -B "$b" -DIDF_TARGET=esp32s3 -DSDKCONFIG="$b/sdkconfig" -DSDKCONFIG_DEFAULTS="$defaults" build

# 依存関係で設定が黙って外れても、ビルドは通ってしまう
for c in MUSE_WAKEWORD_ENABLE MUSE_WAKEWORD_STARTS_CALL MUSE_REALTIME_VOICE MUSE_CJK_FONT_NOTO; do
    grep -qx "CONFIG_$c=y" "$b/sdkconfig" || { echo "CONFIG_$c が有効になっていません" >&2; exit 1; }
done

cd "$b"
python3 - "$out/voice-$board.zip" <<'PY'
import json, sys, zipfile
files = json.load(open("flasher_args.json"))["flash_files"].values()
with zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED) as z:
    for f in ["flash_args", *files]:
        z.write(f)
PY
