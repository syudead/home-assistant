#!/usr/bin/env bash
# 仮想の音声機器と模擬の Muse を使い、呼びかけから返事までをコンテナで通す。GitHub Actions で動かす。
# 使い方: e2e.sh <イメージ> <SDK の linux/tests>
set -Eeuo pipefail
trap 'echo "::error title=e2e::$LINENO 行目で失敗: $BASH_COMMAND"' ERR
image=$1 sdk_tests=$(realpath "$2") here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d) && cd "$work"
say() { echo "::notice title=voice::$*"; }

# --- 声を作る ---
voices="en_US-lessac-medium en_US-ryan-medium en_US-amy-medium en_GB-alan-medium en_US-hfc_female-medium"
python3 -m venv piper && piper/bin/pip -q install piper-tts==1.3.0
piper/bin/python -m piper.download_voices $voices >/dev/null
en() { piper/bin/python -m piper -m "$1" -f "$3" -- "$2" 2>/dev/null; }
jtalk=$(find /usr/share/hts-voice -name '*.htsvoice' | head -1)
ja() { echo "$1" | open_jtalk -x /var/lib/mecab/dic/open-jtalk/naist-jdic -m "$jtalk" -r "${3:-1.0}" -ow "$2"; }
# 前後に無音を付けた 16 kHz モノラルにする
norm() { sox "$1" -r 16000 -c 1 -b 16 "$2" gain -n -6 pad 1.5 1.5; }
wakes() {   # <音声> [感度]
    docker run --rm -v "$work:/w:ro" -e LD_LIBRARY_PATH=/opt/muse/lib/musegadget --entrypoint ww-run "$image" --sensitivity "${2:-default}" "/w/$1" > ww.log 2>&1 || { sed 's/^/::error title=ww-run::/' ww.log >&2; echo -1; return; }
    grep -c '^wake' ww.log || true
}

wake=
hits=0
for v in $voices; do
    en "$v" "Hey Muse." raw.wav && norm raw.wav "wake-$v.wav"
    echo "$v $(soxi -D "wake-$v.wav") 秒"
    if [ "$(wakes "wake-$v.wav")" -gt 0 ]; then hits=$((hits + 1)); wake=${wake:-wake-$v.wav}; fi
done
say "英語の合成音声の Hey Muse: 5 人中 $hits 人を検出"
[ "$hits" -ge 3 ]

n=0 hits=0 high=0
count_ja() {
    norm raw.wav ja.wav
    n=$((n + 1))
    [ "$(wakes ja.wav)" -le 0 ] || hits=$((hits + 1))
    [ "$(wakes ja.wav high)" -le 0 ] || high=$((high + 1))
}
for text in ヘイミューズ ヘーイミューズ; do for rate in 0.8 1.0 1.2; do
    ja "$text" raw.wav $rate && count_ja
done; done
say "カタカナ読みの合成音声(日本語): $n 回中 $hits 回を検出、感度 high では $high 回(参考値)"
n=0 hits=0 high=0
for v in $voices; do
    en "$v" "[[heː mjɯːzɯ]]" raw.wav && count_ja
done
say "カタカナ読みの合成音声(英語の声): $n 回中 $hits 回を検出、感度 high では $high 回(参考値)"

n=0 false=0
while read -r text; do
    ja "$text" raw.wav && norm raw.wav ja.wav
    n=$((n + 1)); [ "$(wakes ja.wav)" -eq 0 ] || { false=$((false + 1)); echo "誤検出: $text"; }
done <<'T'
平気、もう済んだ
ミュージックをかけて
へえ、美術館に行くの
今日のニュースを見せて
エアコンの温度を下げて
ヘイ、タクシー
部屋の電気を消してください
明日の天気はどうですか
ミーティングは三時からです
塀に水がかかっている
T
say "日本語の普段の会話: $n 文中 $false 文で誤検出"
[ "$false" -eq 0 ]

# --- マイクに入れる音(16 kHz ステレオ)---
ja "リビングのエアコンをつけて" raw.wav && norm raw.wav question.wav
# 呼びかけから約1秒で用件を話す
sox question.wav tight.wav trim 1
sox "$wake" wake-tight.wav trim 0 -1
sox wake-tight.wav tight.wav said.wav pad 0 3
# 左だけが会話用の音。右には、選び間違いが分かるように、声にほとんど含まれない 5000 Hz を入れる
sox -n -r 16000 -b 16 right.wav synth "$(soxi -D said.wav)" sine 5000 gain -6
sox -M said.wav right.wav mic.wav

mkdir state out && chmod 777 out
echo "{\"access_token\":\"a\",\"refresh_token\":\"r\",\"token_type\":\"device\",\"node_id\":\"gadget-abcdef\",\"access_token_saved_at\":$(date +%s)}" > state/pairing.json
chmod 600 state/pairing.json && sudo chown -R 0:0 state

# --- compose.yaml の制限のもとで動き、音声機器がなければ待つ ---
sudo mkdir -p /dev/snd
cat > override.yaml <<Y
services:
  voice:
    image: $image
    pull_policy: never
    environment: {FAKE_MUSE_DIR: /out, PYTHONPATH: "/fake:/sdk-tests"}
    volumes: ["$work/state:/var/lib/musegadget", "$work/out:/out", "$here:/fake:ro", "$sdk_tests:/sdk-tests:ro"]
Y
compose() { docker compose -f "$here/../compose.yaml" -f "$work/override.yaml" "$@"; }
compose up -d
for _ in $(seq 30); do compose logs | grep -q 'Array が見つかりません' && break; sleep 1; done
compose logs --no-log-prefix | tee compose.log
compose down -v
grep -q 'Array が見つかりません' compose.log
grep -q '^register' out/muse.log
say "compose.yaml の制限のもとで Muse に登録し、音声機器を待つ"
sudo rm -f out/muse.log

# --- 呼びかけから返事まで。GitHub のカーネルには音声機能がないので、汎用カーネルの仮想マシンで動かす ---
mkdir root && docker export "$(docker create "$image")" | sudo tar -x -C root
kernel=$(ls /boot/vmlinuz-*-generic | tail -1)
sudo chmod 666 /dev/kvm
# vng は端末がないと動かないので script で用意する
script -qec "timeout 180 sudo vng --verbose --run $kernel --cpus 2 --memory 2G --rwdir $work --user root -- \
    bash $here/vm.sh $work $here $sdk_tests" vm.log < /dev/null || true
sudo chown -R "$(id -u)" out reply.wav 2>/dev/null || true
if ! grep -q VM_OK vm.log; then
    echo "::error title=vm::$(tr -d '\r' < vm.log | grep -v '^\[ ' | tail -n 60 | sed ':a;N;$!ba;s/\n/%0A/g')"
    exit 1
fi

# --- 届いた声と、スピーカーに出た音 ---
piper/bin/python - "$work" <<'P'
import sys, wave
import numpy as np
work = sys.argv[1]
def share(x, rate, hz):
    """hz の前後 15 Hz が、音全体に占める割合"""
    p = np.abs(np.fft.rfft(x)) ** 2
    f = np.fft.rfftfreq(len(x), 1 / rate)
    return p[abs(f - hz) < 15].sum() / p.sum()
q = np.fromfile(work + "/out/question.raw", "<i2").astype(float)
w = wave.open(work + "/reply.wav")
r = np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).astype(float)
loud = [np.sqrt((c[:len(c) // 160 * 160].reshape(-1, 160) ** 2).mean(1)) > 500 for c in r.T]
seconds = [l.sum() / 100 for l in loud]
spoken = (np.sqrt((q[:len(q) // 240 * 240].reshape(-1, 240) ** 2).mean(1)) > 500).sum() / 100
print(f"::notice title=voice::Muse に届いた声 {spoken:.1f} 秒(右チャンネルの混入 {share(q, 24000, 5000):.1%})、"
      f"スピーカーに出た返事 左右 {seconds[0]:.2f}/{seconds[1]:.2f} 秒(うち 700 Hz {share(r[:, 0], 16000, 700):.0%})")
assert spoken > 1.2    # 呼びかけだけなら 0.6 秒ほど。用件まで届いている
assert share(q, 24000, 5000) < 0.05
assert all(1.8 < s < 2.3 for s in seconds) and share(r[:, 0], 16000, 700) > 0.9
P

say "呼びかけ、通話、返事、待ち受けへの復帰まで成功"
