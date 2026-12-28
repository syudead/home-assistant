#!/usr/bin/env bash
# e2e.sh が仮想マシンの中で動かす。仮想の reSpeaker を作り、端末を入れた OS の中身をその音声機器で動かす。
# 使い方: vm.sh <作業フォルダ> <このフォルダ> <SDK の linux/tests>
set -euo pipefail
cd "$1"
modprobe snd-aloop id=Array pcm_substreams=1
root=$PWD/root
mkdir -p "$root"/{out,fake,sdk-tests,var/lib/musegadget}
mount --bind /dev "$root/dev"; mount --bind /proc "$root/proc"
mount --bind out "$root/out"; mount --bind "$2" "$root/fake"; mount --bind "$3" "$root/sdk-tests"
mount -t tmpfs none "$root/tmp"; mount -t tmpfs none "$root/var/lib/musegadget"
cp -a state/. "$root/var/lib/musegadget/"
count() { grep -c "$1" log || true; }
until_() { for _ in $(seq "$3"); do [ "$(count "$1")" -lt "$2" ] || return 0; sleep 1; done; cat log; echo "来ない: $1"; exit 1; }

# 本物は 16 kHz ステレオしか受け付けない。仮想の機器は先に開いた側の形式に固定されるので、端末より先に開いておく
feed() {
    while [ ! -e speak ]; do head -c 6400 /dev/zero; done
    tail -c +45 mic.wav
    while :; do head -c 6400 /dev/zero; done
}
feed | aplay -q -D hw:Array,1 -t raw -f S16_LE -r 16000 -c 2 & microphone=$!
arecord -q -D hw:Array,1 -f S16_LE -r 16000 -c 2 -d 60 reply.wav & recorder=$!
env -i PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin PYTHONUNBUFFERED=1 FAKE_MUSE_DIR=/out \
    PYTHONPATH=/fake:/sdk-tests chroot "$root" /opt/voice-terminal/bin/python /opt/voice-terminal/terminal.py run > log 2>&1 & terminal=$!
until_ 'Listening locally' 1 40
sleep 1
touch speak
until_ 'Voice call ended' 1 30
until_ 'Listening locally' 2 10      # 通話のあと待ち受けに戻る
kill -INT $recorder; wait $recorder || true
kill $terminal; wait $terminal
kill $microphone
cat log out/muse.log
grep -q '^end-call' out/muse.log
sync
echo VM_OK
