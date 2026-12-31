"""USB につないだ Watcher で、呼びかけの検出器に届いている音を調べる。

  python watcher_mic.py COM3 noise 結果のフォルダ    静かなまま、マイクの感度を変えて雑音の大きさを比べる
  python watcher_mic.py COM3 arm   結果のフォルダ    次の「Hey Muse」から50秒録るようにして、待たずに終わる
  python watcher_mic.py COM3 fetch 結果のフォルダ    録り終わるのを待ち、mic.wav と scores.json に取り出す
"""
import argparse
import base64
import json
import struct
import sys
import time
import wave
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
from watcher_call import RATE, Watcher, from_ulaw, slow_down  # noqa: E402


def fetch(d, out, name):
    while (m := d.ask("bench.rec?", r"@bench rec (\w+) (\d+) of (\d+)"))[1] != "off":
        time.sleep(3)
    total, at, data = int(m[2]), 0, b""
    while at < total:
        m = d.ask(f"bench.raw={at}", rf"@bench get {at} (\d+) (\S+)$")
        piece = base64.b64decode(m[2] + "=" * (-len(m[2]) % 4))[:int(m[1])]
        if len(piece) == int(m[1]) == min(2100, total - at):      # 違えば、記録の行と混ざっている
            data, at = data + piece, at + len(piece)
    scores, n = [], total // 480
    while len(scores) < n:
        m = d.ask(f"bench.scores={len(scores)}", rf"@bench scores {len(scores)} ([0-9a-f]+)\.$")
        scores += [int(m[1][i:i + 2], 16) / 255 for i in range(0, len(m[1]), 2)]
    with wave.open(str(out / f"{name}.wav"), "wb") as w:
        w.setparams((1, 2, RATE, 0, "NONE", ""))
        w.writeframes(struct.pack(f"<{total}h", *map(from_ulaw, data)))
    (out / f"{name}.json").write_text(json.dumps(scores[:n]))
    print(name, total / RATE, "秒 最高のスコア", max(scores or [0]))


def main():
    p = argparse.ArgumentParser()
    p.add_argument("port")
    p.add_argument("do", choices=["noise", "arm", "fetch"])
    p.add_argument("out", type=Path)
    a = p.parse_args()
    slow_down()
    a.out.mkdir(parents=True, exist_ok=True)
    d = Watcher(a.port)
    try:
        print(d.ask("version", r"@version (\S+)")[0])
        if a.do == "noise":
            before = int(d.ask("bench.mic", r"@bench mic .* gain (\d+)")[1])
            try:
                for gain in (0, 12, 24, 27, 30, 33, 36):
                    d.ask(f"mic.gain={gain}", r"set: ")
                    time.sleep(1)
                    d.ask("bench.mic", r"@bench mic .*")
                    time.sleep(4)
                    print(d.ask("bench.mic", r"@bench mic .*")[0], "|", d.ask("bench.regs", r"@bench regs .*")[0])
            finally:
                d.ask(f"mic.gain={before}", r"set: ")
            d.ask("bench.rec.now", r"@bench rec on")
            time.sleep(50)
            fetch(d, a.out, "noise")
            d.ask("bench.end", r"@bench end")
        elif a.do == "arm":
            print(d.ask("bench.rec", r"@bench rec armed")[0])
        else:
            fetch(d, a.out, "mic")
            d.ask("bench.end", r"@bench end")
    finally:
        time.sleep(.3)
        d.lines()
        with (a.out / "log.txt").open("a", encoding="utf-8") as f:
            f.write("\n".join(l for l in d.log if "@bench raw" not in l and "@bench get" not in l) + "\n")


if __name__ == "__main__":
    main()
