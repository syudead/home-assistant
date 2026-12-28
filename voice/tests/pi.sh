#!/usr/bin/env bash
# Raspberry Pi と同じ arm64 の Debian で、入れ方、サービスの制限、模擬の Muse との通話を試す。GitHub Actions で動かす。
# 使い方: pi.sh <イメージ> <SDK の linux/tests>
set -Eeuo pipefail
trap 'echo "::error title=pi::$LINENO 行目で失敗: $BASH_COMMAND"' ERR
image=$1 sdk_tests=$(realpath "$2") here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d) && cd "$work"
say() { echo "::notice title=pi::$*"; }
show() { echo "::error title=pi::$(tail -n 40 "$1" | sed ':a;N;$!ba;s/\n/%0A/g')"; exit 1; }

# --- サービスとして動かす。登録済みとして install.sh をもう1度動かすと、設定と起動だけをする ---
mkdir out && chmod 777 out
docker run -d --name pi --privileged --cgroupns=private --tmpfs /run --tmpfs /tmp -v "$here:/fake:ro" -v "$sdk_tests:/sdk-tests:ro" \
    -v "$work/out:/out" "$image" /sbin/init >/dev/null
sleep 5
docker exec pi bash -c '
    printf "FAKE_MUSE_DIR=/out\nPYTHONPATH=/fake:/sdk-tests\n" > /etc/default/voice-terminal
    mkdir /etc/systemd/system/voice-terminal.service.d
    printf "[Service]\nReadWritePaths=/out\n" > /etc/systemd/system/voice-terminal.service.d/test.conf   # 模擬の Muse の記録用
    printf "{\"access_token\":\"a\",\"refresh_token\":\"r\",\"token_type\":\"device\",\"node_id\":\"gadget-abcdef\",\"access_token_saved_at\":%s}" $(date +%s) \
        > /var/lib/musegadget/pairing.json
    printf "mgst_%043d" 0 > /setup/token
    chown -R voice-terminal:voice-terminal /var/lib/musegadget && chmod 600 /var/lib/musegadget/pairing.json'
docker exec pi sed -i 's/^for _ in \$(seq 60)/for _ in $(seq 15)/' /setup/install.sh
docker exec pi bash /setup/install.sh > install.log 2>&1 && exit 1   # 音声機器がないので、待ち受けは始まらない
grep -q 'Array が見つかりません' install.log || show install.log
grep -q '^register' out/muse.log || show install.log
docker exec pi bash -c '[ ! -e /setup/token ] && [ "$(stat -c "%U %a" /var/lib/musegadget/sdk_token)" = "voice-terminal 600" ]'
docker exec pi systemctl is-active -q voice-terminal
docker exec pi systemctl is-enabled -q voice-terminal
memory=$(docker exec pi systemctl show -p MemoryCurrent --value voice-terminal)
say "$(uname -m): サービスとして Muse に登録し、音声機器を待つ。メモリ $((memory / 1048576)) MB"
docker rm -f pi >/dev/null

# --- 呼びかけ、通話、返事(音声ファイルで)---
python3 -m venv piper && piper/bin/pip -q install piper-tts==1.3.0
piper/bin/python -m piper.download_voices en_US-amy-medium >/dev/null
piper/bin/python -m piper -m en_US-amy-medium -f raw.wav -- "Hey Muse. What time is it now?"
sox raw.wav -r 24000 -c 1 -b 16 wake.wav pad 1.5 3
docker run --rm -v "$work:/w" -v "$here/..:/voice:ro" -v "$sdk_tests/../..:/sdk:ro" -w /tmp -e PYTHONDONTWRITEBYTECODE=1 \
    -e WAKE_WAV=/w/wake.wav -e SDK_TESTS=/sdk/linux/tests "$image" bash -c '
    /opt/voice-terminal/bin/pip install -q pytest && /opt/voice-terminal/bin/python -m pytest -q -rs -p no:cacheprovider /voice/tests/test_terminal.py' \
    > pytest.log 2>&1 || show pytest.log
say "$(uname -m): $(tail -n 1 pytest.log)"
