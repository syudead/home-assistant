# Muse Gadget SDK(Linux 版)と「Hey Muse」の検出器を、決まった版のソースから作る。
FROM python:3.13-slim-trixie AS build
RUN apt-get update && apt-get install -y --no-install-recommends build-essential ca-certificates curl git unzip
ARG SDK=1c26f96031f60c2d2b5919a69bdad00d8e83db5c
RUN git init -q /sdk && cd /sdk \
    && git fetch -q --depth 1 https://github.com/facebookincubator/muse-gadget-sdk $SDK && git checkout -q FETCH_HEAD
RUN python -m venv /opt/muse \
    && /opt/muse/bin/pip install --no-cache-dir "/sdk/linux[voice]" \
    && bash /sdk/linux/wakeword/build.sh --out /tmp/wake \
    && install -D -m 0755 /tmp/wake/ww-run /opt/muse/bin/ww-run \
    && install -D -m 0644 /tmp/wake/libmuse_wakeword.so /opt/muse/lib/musegadget/libmuse_wakeword.so \
    && install -D -m 0644 -t /opt/muse/share/licenses/muse-gadget-sdk \
        /sdk/LICENSE /sdk/esp32/components/muse_wakeword/models/ATTRIBUTION.md

FROM python:3.13-slim-trixie
RUN apt-get update \
    && apt-get install -y --no-install-recommends alsa-utils ca-certificates libasound2-plugins libportaudio2 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /opt/muse /opt/muse
COPY asound.conf /etc/asound.conf
COPY terminal.py /opt/terminal.py
ENV PATH=/opt/muse/bin:$PATH PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1
RUN python -m musegadget.wakeword_check --check-audio
VOLUME /var/lib/musegadget
ENTRYPOINT ["python", "/opt/terminal.py"]
CMD ["run"]
