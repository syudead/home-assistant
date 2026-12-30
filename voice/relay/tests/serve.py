"""模擬の Muse につないだ中継を動かす。画面の通しの試験(panel.cjs)が使う。

使い方: serve.py <状態を置くフォルダ> [声のモデル]。通話ごとの記録を、フォルダの calls.json に書く。
"""
import asyncio
import json
import logging
import os
import sys
import time

import muse                             # 中継を読み込めるようにする
from musegadget import config

logging.basicConfig(level=logging.INFO, format="%(message)s", stream=sys.stderr)
folder, model = sys.argv[1], (sys.argv[2:] or [""])[0]
os.environ.update({config.STATE_DIR_ENV: folder, "VOICE_MODEL": model, "VOICE_HOST": "127.0.0.1"})
sys.path.insert(0, os.environ["SDK_TESTS"])
import relay  # noqa: E402

config.save_pairing({"access_token": "a", "refresh_token": "r", "token_type": "device",
                     "node_id": "gadget-abcdef", "access_token_saved_at": int(time.time())})


async def main():
    fake = muse.Muse(delay=0.8)
    fake.install()

    async def report():
        while True:
            await asyncio.sleep(0.2)
            with open(os.path.join(folder, "calls.json"), "w") as f:
                json.dump([{**c, "heard": len(c["heard"]) / 48000} for c in fake.calls], f)
            if fake.calls:
                with open(os.path.join(folder, "heard.raw"), "wb") as f:
                    f.write(fake.calls[-1]["heard"])
    reporting = asyncio.create_task(report())
    try:
        await relay.run()
    finally:
        reporting.cancel()

asyncio.run(main())
