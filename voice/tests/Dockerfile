# テスト用: Raspberry Pi OS のもとになっている Debian に、install.sh で音声端末を入れたもの。voice/ を渡して作る。
FROM debian:trixie-slim
RUN apt-get update -q && apt-get install -yq --no-install-recommends dbus systemd systemd-sysv udev
COPY pi/install.sh pi/asound.conf pi/voice-terminal.service pi/respeaker.rules terminal.py /setup/
RUN bash /setup/install.sh --files-only
