#!/bin/sh
# QNAP で home-assistant を入れるか、新しい版に更新する。deploy-qnap.ps1 が NAS に送り、管理者権限で実行する。
# 使い方: sh deploy-qnap.sh <compose.yaml> <update-qnap.sh> <トークンのファイル> [<identity.json> <pairing.json> <sdk_token>]
# 後ろの3つは、iPad の声の中継を Muse に登録したもの。1度渡せば NAS に残るので、次からは要らない。
set -eu
PATH=$PATH:/sbin:/usr/sbin
compose=$1
update=$2
token=$3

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

# Muse への登録。トークンは使うたびに新しくなるので、同じものを2度は入れない。
voice=$dir/voice-state
if [ -n "${5:-}" ] && [ -s "$5" ]; then
    this=$(cksum < "$5")
    if [ "$(cat "$voice/.imported" 2>/dev/null || true)" != "$this" ]; then
        (cd "$dir" && "$docker" compose stop voice >/dev/null 2>&1) || true
        # 登録した声は残す
        rm -f "$voice/identity.json" "$voice/pairing.json" "$voice/sdk_token" "$voice/rejected.json" "$voice"/.rotation.json "$voice"/.pairing.*
        (umask 077 && mkdir -p "$voice" && cp "$4" "$voice/identity.json" && cp "$5" "$voice/pairing.json" &&
            cp "$6" "$voice/sdk_token" && echo "$this" > "$voice/.imported")
        chown -R 65532:65532 "$voice"
        chmod 700 "$voice"
    fi
fi
[ -s "$voice/pairing.json" ] && with_voice=1 || with_voice=
if [ -n "$with_voice" ]; then
    case $(uname -m) in
    x86_64 | aarch64) ;;
    *) echo "VOICE_ERROR: この NAS の CPU では、声の中継は動きません"; with_voice= ;;
    esac
fi

(
    umask 077
    printf 'NATURE_REMO_TOKEN=%s\n' "$(cat "$token")"
    [ -z "$with_voice" ] || printf 'COMPOSE_PROFILES=voice\nVOICE_RELAY=http://voice:8765\n'
) > "$dir/.env.new"
chmod 600 "$dir/.env.new"
mv "$dir/.env.new" "$dir/.env"
# cron が管理者権限で実行するので、ほかの利用者が書き換えられないようにする
cp "$update" "$dir/update.sh"
chown 0:0 "$dir" "$dir/compose.yaml" "$dir/update.sh"
chmod 700 "$dir" "$dir/update.sh"

cd "$dir"
"$docker" compose pull
"$docker" compose up -d
"$docker" compose ps

# 自動更新を1時間に1回の cron に登録する。QNAP では /etc/config/crontab に書いたものだけが再起動後も残る。
# 出力は最後の1回分だけを /tmp に残す。
crontab=/etc/config/crontab
job="17 * * * * /bin/sh $dir/update.sh > /tmp/home-assistant-update.log 2>&1"
if ! grep -qxF "$job" "$crontab"; then
    cp -p "$crontab" "$crontab.home-assistant.bak"
    { grep -vF "$dir/update.sh" "$crontab.home-assistant.bak" || true; echo "$job"; } > "$crontab"
    crontab "$crontab"
    /etc/init.d/crond.sh restart
fi
# cron と同じ最小限の環境で1回動かして確かめる
if result=$(env -i PATH=/usr/bin:/bin /bin/sh "$dir/update.sh" 2>&1); then
    echo "AUTO_UPDATE_OK: $result"
else
    echo "AUTO_UPDATE_ERROR: $result"
fi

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

# iPad のブラウザは、HTTPS で開いた画面でしかマイクを使えない。Tailscale に証明書を取らせて、同じ画面を HTTPS でも出す。
# tailnet で HTTPS がまだ使えないときは、有効にするための URL が出る。そこで許可されるまで、5分まで待つ。
ts() { "$docker" compose exec -T tailscale "$@"; }
if [ -n "$with_voice" ] && [ "$state" = Running ]; then
    out=/tmp/home-assistant-serve.$$
    ts timeout 300 tailscale --socket=/tmp/tailscaled.sock serve --bg 8123 > "$out" 2>&1 < /dev/null &
    serving=$!
    shown=
    while kill -0 $serving 2>/dev/null; do
        url=$(grep -o 'https://login\.tailscale\.com/[^ ]*' "$out" | head -n 1 || true)
        if [ -n "$url" ] && [ -z "$shown" ]; then
            echo "HTTPS_ENABLE: $url"
            shown=1
        fi
        sleep 1
    done
    if wait $serving; then
        name=$(ts tailscale --socket=/tmp/tailscaled.sock status --json | sed -n 's/^ *"DNSName": "\(.*\)\.",*$/\1/p' | head -n 1)
        echo "HTTPS_OK: https://$name/panel/"
    else
        echo "HTTPS_ERROR: $(tail -n 3 "$out")"
    fi
    rm -f "$out"
fi

if [ -n "$with_voice" ]; then
    i=0
    while [ $i -lt 30 ] && [ -z "$("$docker" compose exec -T voice sh -c 'cat /proc/net/tcp | grep -i ":223D .* 0A "' 2>/dev/null)" ]; do
        i=$((i + 1))
        sleep 1
    done
    [ $i -lt 30 ] && echo "VOICE_OK" || echo "VOICE_ERROR: 声の中継が起動しません。docker compose logs voice を確かめてください"
fi
echo "DEPLOY_OK"
