# iPad の声の中継に要る部品だけを入れた土台。ghcr.io/syudead/home-assistant:voice-base に公開し、リポジトリの Dockerfile が
# その上に home-assistant と relay.py を載せる。めったに変わらない部品を分けて、更新のたびに NAS が落とし直さずに済むようにする。
FROM python:3.13-slim
ADD --checksum=sha256:58f0dcfa7be9d213af2b583887746f9e913f1bd2f7e22f59335491508b6cbb34 \
    https://github.com/facebookincubator/muse-gadget-sdk/archive/1c26f96031f60c2d2b5919a69bdad00d8e83db5c.zip /tmp/sdk.zip
RUN pip install -q --no-cache-dir --only-binary :all: --root-user-action ignore \
        certifi==2026.11.20 cryptography==51.0.1 numpy==2.6.0 sherpa-onnx==2.0.4 websockets==17.4 \
    && python -c "import zipfile; zipfile.ZipFile('/tmp/sdk.zip').extractall('/tmp/sdk')" \
    && mv /tmp/sdk/*/linux/src/musegadget "$(python -c 'import site; print(site.getsitepackages()[0])')/" \
    && python -m compileall -q "$(python -c 'import site; print(site.getsitepackages()[0])')" \
    && rm -rf /tmp/sdk /tmp/sdk.zip
WORKDIR /app/relay
# 声の特徴を求めるモデル。3D-Speaker の CAM++(Apache License 2.0)
ADD --checksum=sha256:53cab20ba8f2eb2f6e2d89ecc18e88ef3222169b61b4419cbc13666744a4574b --chmod=644 \
    https://github.com/k2-fsa/sherpa-onnx/releases/download/speaker-recongition-models/3dspeaker_speech_campplus_sv_zh_en_16k-common_advanced.onnx \
    speaker.onnx
