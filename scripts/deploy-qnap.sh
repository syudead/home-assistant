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

# 初回だけ Tailscale のログイン用 URL が出る
i=0
while [ $i -lt 15 ]; do
    url=$("$docker" compose logs tailscale 2>&1 | grep -o 'https://login\.tailscale\.com/a/[A-Za-z0-9]*' | tail -n 1 || true)
    if [ -n "$url" ]; then
        echo "TAILSCALE_LOGIN: $url"
        break
    fi
    i=$((i + 1))
    sleep 2
done
echo "DEPLOY_OK"
