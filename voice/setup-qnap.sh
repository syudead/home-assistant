#!/bin/sh
# QNAP に音声端末を入れて Muse に登録する。setup.ps1 が NAS に送り、管理者権限で実行する。
# 使い方: sh setup-qnap.sh <compose.yaml> <update-qnap.sh>
# 標準入出力は、登録のあいだ PC の Bluetooth との受け渡しに使う。ほかのコマンドには標準入力を読ませない。
set -eu
PATH=$PATH:/sbin:/usr/sbin

cs=$(getcfg container-station Install_Path -f /etc/config/qpkg.conf || true)
docker=$cs/bin/docker
if [ -z "$cs" ] || [ ! -x "$docker" ]; then
    echo "ERROR: Container Station が入っていないか、docker が見つかりません"
    exit 1
fi
if ! grep -q '\[Array ' /proc/asound/cards 2>/dev/null; then
    echo "ERROR: reSpeaker が音声機器として見つかりません。USB の接続を確かめてください"
    echo "-- 音声機器:"; cat /proc/asound/cards 2>&1 || true
    echo "-- /dev/snd:"; ls /dev/snd 2>&1 || true
    echo "-- USB (2886:001a が reSpeaker):"; lsusb </dev/null 2>&1 || true
    echo "-- USB 音声のドライバー:"; find /lib/modules -name 'snd-usb*' 2>/dev/null || true
    exit 1
fi

dir=/share/Container/home-assistant-voice
mkdir -p "$dir"
cp "$1" "$dir/compose.yaml"
# cron が管理者権限で実行するので、ほかの利用者が書き換えられないようにする
cp "$2" "$dir/update.sh"
chown 0:0 "$dir" "$dir/compose.yaml" "$dir/update.sh"
chmod 700 "$dir" "$dir/update.sh"

cd "$dir"
"$docker" compose pull -q </dev/null
echo "token?"
"$docker" compose run --rm -T voice pair
"$docker" compose up -d </dev/null

# home-assistant と同じ自動更新を、時刻をずらして登録する
crontab=/etc/config/crontab
job="37 * * * * /bin/sh $dir/update.sh > /tmp/home-assistant-voice-update.log 2>&1"
if ! grep -qxF "$job" "$crontab"; then
    cp -p "$crontab" "$crontab.home-assistant-voice.bak"
    { grep -vF "$dir/update.sh" "$crontab.home-assistant-voice.bak" || true; echo "$job"; } > "$crontab"
    crontab "$crontab"
    /etc/init.d/crond.sh restart </dev/null
fi
echo "VOICE_OK"
