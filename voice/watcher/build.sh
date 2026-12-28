#!/usr/bin/env bash
# Muse Gadget SDK から、「Hey Muse」で起動して声で返事する SenseCAP Watcher のファームウェアを作る。
#   build.sh <SDK のフォルダ> <出力する zip>
# ESP-IDF v6.0.3 の環境で実行する。SDK トークンは入れない(書き込むときに端末へ送る)。
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
sdk=$(cd "$1" && pwd)
zip=$(realpath -m "$2")
cd "$sdk/esp32"
mkdir -p components/muse/avatar
cp "$here/face.c" components/muse/avatar/muse_pixel.c

# ウェイクワード、声での返事、日本語の字幕
defaults="sdkconfig.defaults;devices/sdkconfig.muse;devices/sdkconfig.muse-sensecap-watcher"
defaults+=";devices/sdkconfig.muse-wakeword;devices/sdkconfig.muse-sensecap-watcher-wakeword"
defaults+=";devices/sdkconfig.muse-realtime-voice;devices/sdkconfig.muse-cjk-noto"
b=build-voice
idf.py -B $b -DIDF_TARGET=esp32s3 -DSDKCONFIG=$b/sdkconfig -DSDKCONFIG_DEFAULTS="$defaults" build

# 依存関係で設定が黙って外れても、ビルドは通ってしまう
for c in MUSE_WAKEWORD_ENABLE MUSE_WAKEWORD_STARTS_CALL MUSE_REALTIME_VOICE MUSE_CJK_FONT_NOTO; do
    grep -qx "CONFIG_$c=y" $b/sdkconfig || { echo "CONFIG_$c が有効になっていません" >&2; exit 1; }
done
grep -qx 'CONFIG_GADGET_SDK_TOKEN=""' $b/sdkconfig
# 標準のキャラクターが入っていないこと
! grep -q 'happy_anim\.c' $b/*.map || { echo '配れない絵が入っています' >&2; exit 1; }

mkdir -p "$(dirname "$zip")"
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
    z.write(sdk / "LICENSE", "licenses/muse-gadget-sdk.txt")
    for path in ("components/muse_wakeword/models/ATTRIBUTION.md", "components/muse/fonts/LICENSE-noto-cjk.txt",
                 "licenses/montserrat-ofl.txt"):
        z.write(sdk / "esp32" / path, "licenses/" + Path(path).name)
print(parts)
P
