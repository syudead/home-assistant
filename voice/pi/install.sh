#!/usr/bin/env bash
# Raspberry Pi OS(Lite、64ビット、Trixie)に音声端末を入れ、Muse アプリに登録して、待ち受けを始める。
# setup.ps1 が送ってきたフォルダの中で、root で動かす。何度動かしてもよく、登録が済んでいれば更新だけをする。
#   install.sh [--files-only]   --files-only は、登録も起動もしない(テスト用)
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
sdk=1c26f96031f60c2d2b5919a69bdad00d8e83db5c
sdk_sha256=58f0dcfa7be9d213af2b583887746f9e913f1bd2f7e22f59335491508b6cbb34
app=/opt/voice-terminal
state=/var/lib/musegadget
say() { printf '\n== %s\n' "$*"; }

[ "$(id -u)" = 0 ] || { echo 'root で動かしてください(sudo)' >&2; exit 1; }
if [ "$(dpkg --print-architecture)" = armhf ]; then echo '64ビットの Raspberry Pi OS が要ります' >&2; exit 1; fi

say '必要なものを入れています'
export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get install -yq --no-install-recommends alsa-utils bluez build-essential ca-certificates curl libasound2-plugins \
    libportaudio2 python3 python3-cryptography python3-dbus python3-gi python3-venv rfkill unzip

if [ "$(cat "$app/sdk" 2>/dev/null)" != "$sdk" ]; then
    say 'Muse Gadget SDK と「Hey Muse」の検出器を組み立てています(数分かかります)'
    work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
    curl -fsSL -o "$work/sdk.zip" "https://github.com/facebookincubator/muse-gadget-sdk/archive/$sdk.zip"
    echo "$sdk_sha256  $work/sdk.zip" | sha256sum -c --quiet
    unzip -q "$work/sdk.zip" -d "$work"
    src=$work/muse-gadget-sdk-$sdk
    bash "$src/linux/wakeword/build.sh" --out "$work/wake"
    rm -rf "$app"
    # Bluetooth の部品は、OS のものを使う
    python3 -m venv --system-site-packages "$app"
    "$app/bin/pip" install -q --no-cache-dir --disable-pip-version-check sounddevice==0.5.6 websockets==17.4 "$src/linux"
    install -D -m 0755 "$work/wake/ww-run" "$app/bin/ww-run"
    install -D -m 0644 "$work/wake/libmuse_wakeword.so" "$app/lib/musegadget/libmuse_wakeword.so"
    "$app/bin/python" -m musegadget.wakeword_check --check-audio
    echo "$sdk" > "$app/sdk"
fi
install -m 0644 "$here/terminal.py" "$app/terminal.py"
install -m 0644 "$here/asound.conf" /etc/asound.conf
install -D -m 0644 "$here/voice-terminal.service" /etc/systemd/system/voice-terminal.service
install -D -m 0644 "$here/respeaker.rules" /etc/udev/rules.d/70-respeaker.rules

id voice-terminal >/dev/null 2>&1 || useradd --system --no-create-home --home-dir "$state" --groups audio voice-terminal
install -d -m 0700 -o voice-terminal -g voice-terminal "$state"
if [ -s "$here/token" ]; then
    install -m 0600 -o voice-terminal -g voice-terminal "$here/token" "$state/sdk_token"
    rm -f "$here/token"
fi

# SDK の install.sh と同じ Bluetooth の設定。ないと、iPhone との登録が途中で切れることがある
if ! grep -qx 'ExchangeMTU = 256' /etc/bluetooth/main.conf; then
    sed -i 's/^#\? *ExchangeMTU *=.*/ExchangeMTU = 256/' /etc/bluetooth/main.conf
    grep -qx 'ExchangeMTU = 256' /etc/bluetooth/main.conf || printf '\n[GATT]\nExchangeMTU = 256\n' >> /etc/bluetooth/main.conf
fi
bluetoothd=$(sed -n 's/^ExecStart=//p' /usr/lib/systemd/system/bluetooth.service | tail -1)
[ -n "$bluetoothd" ]
install -d /etc/systemd/system/bluetooth.service.d
printf '[Service]\nExecStart=\nExecStart=%s --noplugin=battery\n' "$bluetoothd" \
    > /etc/systemd/system/bluetooth.service.d/voice-terminal.conf

[ "${1:-}" != --files-only ] || exit 0

systemctl daemon-reload
udevadm control --reload
udevadm trigger --subsystem-match=usb
systemctl stop voice-terminal 2>/dev/null || true

export MUSEGADGET_STATE_DIR=$state
if [ ! -s "$state/pairing.json" ]; then
    say 'スマートフォンの Muse アプリで、設定 > デバイス から端末を追加してください(10分以内)'
    rfkill unblock bluetooth
    systemctl restart bluetooth
    "$app/bin/musegadget" pair || true
    # 登録は root で行うので、待ち受けをする利用者に渡す
    chown -R voice-terminal:voice-terminal "$state"
    [ -s "$state/pairing.json" ] || { echo '登録できませんでした。もう一度実行してください' >&2; exit 1; }
fi
systemctl enable -q voice-terminal
systemctl restart voice-terminal

say '起動を確かめています'
for _ in $(seq 60); do
    if journalctl -u voice-terminal --since -2min -o cat | grep -q '^.*Listening locally'; then
        echo '「Hey Muse」と呼びかけてください'
        exit 0
    fi
    sleep 1
done
journalctl -u voice-terminal --since -2min -o cat | tail -n 15
echo 'まだ待ち受けが始まっていません。上の記録を確かめてください' >&2
exit 1
