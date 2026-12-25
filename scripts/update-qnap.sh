#!/bin/sh
# 新しいイメージが公開されていれば、コンテナを入れ替える。deploy-qnap.sh が QNAP に置き、cron が1時間に1回呼ぶ。
# 確認では版だけを問い合わせ、変わっていなければダウンロードも再起動もしない。
# 失敗したら再試行せずに終わり、次の回に任せる。
set -eu
export PATH="${PATH:-/usr/bin:/bin}:/usr/bin:/bin:/usr/sbin:/sbin" HOME="${HOME:-/root}"
cd "$(dirname "$0")"

# 前の回が終わっていなければ何もしない。/tmp は再起動で消えるので、ロックが残り続けることはない。
lock=/tmp/home-assistant-update.lock
mkdir "$lock" 2>/dev/null || exit 0
trap 'rmdir "$lock"' EXIT

docker=${DOCKER:-$(getcfg container-station Install_Path -f /etc/config/qpkg.conf)/bin/docker}

"$docker" compose pull -q
running=$("$docker" compose ps -aq | xargs "$docker" inspect -f '{{.Image}}' | sort -u)
latest=$("$docker" compose config --images | xargs "$docker" image inspect -f '{{.Id}}' | sort -u)
if [ "$running" = "$latest" ]; then
    echo "$(date '+%F %T') 変更なし"
    exit 0
fi

# tailscale は home-assistant のネットワークに同居しているので、片方だけの更新でも両方を作り直す
"$docker" compose up -d --force-recreate
# 使わなくなった版を消す。ほかで使用中のイメージは docker が消さない。
for id in $running; do
    case $latest in *"$id"*) ;; *) "$docker" image rm "$id" >/dev/null 2>&1 || true ;; esac
done
echo "$(date '+%F %T') 更新しました"
