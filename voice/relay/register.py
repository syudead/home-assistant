"""この PC で済ませた Muse への登録を、home-assistant の声の中継に移す。register.ps1 が使う。

使い方: register.py <登録のフォルダ> <home-assistant のアドレス>。登録を渡し、Muse につながるまで待つ。
"""
import asyncio
import json
import sys
from pathlib import Path
from urllib.parse import urlsplit

from websockets.asyncio.client import connect
from websockets.exceptions import WebSocketException


async def main(folder, site):
    to = urlsplit(site)
    address = f"{'wss' if to.scheme == 'https' else 'ws'}://{to.netloc}/api/voice"

    async def ask(message=None, until="state"):
        async with connect(address, origin=f"{to.scheme}://{to.netloc}", proxy=None, open_timeout=10) as ws:
            if message:
                await ws.send(json.dumps(message))
            async with asyncio.timeout(20):
                while (got := json.loads(await ws.recv()))["t"] != until:
                    pass
            return got

    if folder:
        if (await ask())["muse"] != "unpaired":
            return "もう Muse に登録しています。やり直すには、先に Muse アプリで端末を消してください"
        folder = Path(folder)
        problem = (await ask({
            "t": "pair", "identity": json.loads((folder / "identity.json").read_text("utf-8")),
            "pairing": json.loads((folder / "pairing.json").read_text("utf-8")),
            "sdk_token": (folder / "sdk_token").read_text("utf-8").strip()}, "paired"))["problem"]
        if problem:
            return problem
        print("MOVED", flush=True)
    for _ in range(40):
        await asyncio.sleep(3)
        try:
            if (await ask())["muse"] == "ready":
                print("READY")
                return None
        except (OSError, WebSocketException, TimeoutError):
            pass                # 中継が動き直している
    return "登録は渡しましたが、Muse につながったことを確かめられません"


if __name__ == "__main__":
    sys.exit(asyncio.run(main(*sys.argv[1:])))
