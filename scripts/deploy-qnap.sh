#!/bin/sh
# QNAP で home-assistant を入れるか、新しい版に更新する。deploy-qnap.ps1 が NAS に送り、管理者権限で実行する。
# 使い方: sh deploy-qnap.sh <compose.yaml> <トークンのファイル>
set -eu
PATH=$PATH:/sbin:/usr/sbin
compose=$1
token=$2

cs=$(getcfg container-station Install_Path -f /etc/config/qpkg.conf || true)
docker=$cs/bin/docker
if [ -z "$cs" ] || [ ! -x "$docker" ]; then
    echo "ERROR: Container Station が入っていないか、docker が見つかりません" >&2
    exit 1
fi
if [ ! -d /share/Container ]; then
    echo "ERROR: 共有フォルダ /share/Container が見つかりません" >&2
    exit 1
fi
echo "CPU: $(uname -m)"

dir=/share/Container/home-assistant
mkdir -p "$dir"
cp "$compose" "$dir/compose.yaml"
(umask 077 && printf 'NATURE_REMO_TOKEN=%s\n' "$(cat "$token")" > "$dir/.env")
chmod 600 "$dir/.env"

cd "$dir"
"$docker" compose pull
"$docker" compose up -d
"$docker" compose ps

# Tailscale がログイン済みかを調べ、まだならログイン用 URL を出す。
# 前の URL の期限切れなどで URL がなければ、tailscale だけを1回再起動して取り直す。
ts_field() {
    printf '%s\n' "$status" | sed -n "s/^  \"$1\": \"\(.*\)\",*\$/\1/p"
}
i=0
state=
while :; do
    status=$("$docker" compose exec -T tailscale tailscale --socket=/tmp/tailscaled.sock status --json 2>/dev/null || true)
    state=$(ts_field BackendState)
    url=$(ts_field AuthURL)
    if [ "$state" = Running ]; then
        echo "TAILSCALE_OK: ログイン済み"
        break
    elif [ -n "$url" ]; then
        echo "TAILSCALE_LOGIN: $url"
        break
    fi
    i=$((i + 1))
    if [ $i -eq 15 ]; then
        "$docker" compose restart tailscale
    elif [ $i -ge 45 ]; then
        echo "TAILSCALE_UNKNOWN: ログインの状態を確認できません(${state:-応答なし})"
        break
    fi
    sleep 2
done
echo "DEPLOY_OK"
