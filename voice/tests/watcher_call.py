"""USB につないだ Watcher で、声を出さずに通話を試す。

  python watcher_call.py COM3 calls/count.wav 結果のフォルダ [--hog KB] [--tx 1/4dBm]

録音をマイクの代わりに流し、スピーカーへ行くはずだった音(reply.wav)、端末の記録(log.txt)、調べた結果を残す。
録音から32秒で通話を切るので、部屋に音は出ない(版7から)。本物の Muse と話すので、録音には家電を動かす言葉を入れない。
"""
import argparse
import base64
import json
import re
import struct
import sys
import time
import wave
from pathlib import Path

import serial

sys.path.insert(0, str(Path(__file__).parent.parent / "watcher"))
from flash import slow_down  # noqa: E402

RATE = 16000


class Watcher:
    def __init__(self, port):
        self.s = serial.Serial()
        self.s.port, self.s.baudrate, self.s.timeout = port, 115200, 0.05
        self.s.dtr = self.s.rts = False      # 動かすと再起動する
        self.s.open()
        self.buf, self.log = b"", []
        self.s.write(b"\n")

    def lines(self):
        self.buf += self.s.read(65536)
        *done, self.buf = self.buf.split(b"\n")
        out = [l.decode("utf-8", "replace").strip("\r") for l in done]
        self.log += [f"{time.monotonic():.2f} {l[:400]}" for l in out if "@bench get" not in l and "@bench add" not in l]
        return out

    def ask(self, word, want, seconds=3, tries=3):
        for _ in range(tries):
            self.s.write(f">{word}\n".encode())
            end = time.monotonic() + seconds
            while time.monotonic() < end:
                for l in self.lines():
                    m = re.search(want, l)
                    if m:
                        return m
                    if "@bench error" in l:
                        raise SystemExit(f"端末が断りました: {word[:40]}")
        raise SystemExit(f"返事がありません: {word[:40]}")


def to_ulaw(v):
    sign, v, e = (0x80 if v < 0 else 0), min(abs(v), 32635) + 132, 7
    while e and not v & 0x80 << e:
        e -= 1
    return ~(sign | e << 4 | v >> e + 3 & 15) & 255


def from_ulaw(u):
    u = ~u & 255
    v = (((u & 15) << 3) + 132 << (u >> 4 & 7)) - 132
    return -v if u & 0x80 else v


def look(pcm):
    """返事の音を20ミリ秒ごとに見て、音の区切りと、途中の短い途切れを数える。"""
    db = []
    for i in range(0, len(pcm) - 320, 320):
        p = pcm[i:i + 320]
        db.append(max(abs(v) for v in p))
    loud = [i for i, v in enumerate(db) if v > 300]
    spans = []
    for i in loud:
        if spans and i - spans[-1][1] <= 40:     # 0.8秒までの間は同じ返事
            spans[-1][1] = i
        else:
            spans.append([i, i])
    zeros = 0       # 声の途中で、ほぼ0が10ミリ秒以上続いたところ
    run = 0
    for a, b in spans:
        for v in pcm[a * 320:(b + 1) * 320]:
            run = run + 1 if abs(v) < 8 else 0
            zeros += run == 160
    rms = [sum(v * v for v in pcm[a * 320:(b + 1) * 320]) / ((b + 1 - a) * 320) for a, b in spans]
    return [[round(a * .02, 2), round((b + 1) * .02, 2)] for a, b in spans], zeros, [round((r ** .5), 0) for r in rms]


def main():
    p = argparse.ArgumentParser()
    p.add_argument("port")
    p.add_argument("wav")
    p.add_argument("out", type=Path)
    p.add_argument("--hog", type=int, default=0)
    p.add_argument("--tx", type=int, default=0)
    a = p.parse_args()
    slow_down()
    a.out.mkdir(parents=True, exist_ok=True)
    with wave.open(a.wav) as w:
        assert (w.getframerate(), w.getnchannels(), w.getsampwidth()) == (RATE, 1, 2)
        n = w.getnframes()
        pcm = bytes(to_ulaw(v) for v in struct.unpack(f"<{n}h", w.readframes(n)))
    d = Watcher(a.port)
    try:
        print(d.ask("version", r"@version (\S+)")[0])
        now = d.ask("bench.stat", r"@bench \w+ in \d+ of (\d+)")
        if int(now[1]) != len(pcm):        # 前と同じ録音なら、送り直さない
            d.ask("bench.end", r"@bench end")
            at = 0
            while at < len(pcm):
                # 返事を待ってから次を送る。送り直すと二重に入るので、送り直さない
                quiet = len(pcm[at:]) - len(pcm[at:].lstrip(b"\xff"))
                if at and quiet >= 1000:
                    at += quiet
                    m = d.ask(f"bench.zero={quiet}", r"@bench add (\d+)", tries=1)
                else:
                    piece = pcm[at:at + 720]
                    at += len(piece)
                    m = d.ask("bench.add=" + base64.b64encode(piece).decode(), r"@bench add (\d+)", tries=1)
                assert int(m[1]) == at, "録音が欠けました"
        if a.hog:
            print(d.ask(f"bench.hog={a.hog}", r"@bench hog (.*)")[0])
        if a.tx:
            print(d.ask(f"bench.tx={a.tx}", r"@bench tx (.*)")[0])
        print(d.ask("bench.stat", r"@bench o.*")[0])
        t0 = time.monotonic()
        d.ask("bench.run", r"@bench run", tries=1)
        while time.monotonic() - t0 < 34:
            d.lines()
        stat = d.ask("bench.stat", r"@bench (on|off) in (\d+) of \d+ out (\d+) .*")
        kept, peaks = int(stat[3]), ""
        while len(peaks) // 2 < (kept + 1023) // 1024:
            peaks += d.ask(f"bench.peaks={len(peaks) // 2}", r"@bench peaks ([0-9a-f]+)\.$")[1]
        reply = [0] * kept
        for i in range(0, len(peaks), 2):       # 音のあるところだけ取り出す
            if peaks[i:i + 2] in ("00", "01"):
                continue
            at, end = i // 2 * 1024, min(kept, (i // 2 + 1) * 1024)
            while True:
                m = d.ask(f"bench.get={at}", rf"@bench get {at} (\d+) (\S+)$")
                piece = base64.b64decode(m[2] + "=" * (-len(m[2]) % 4))[:int(m[1])]
                if len(piece) == int(m[1]) and len(piece) >= end - at:
                    break                       # そうでなければ、記録の行と混ざっている
            reply[at:end] = [from_ulaw(u) for u in piece[:end - at]]
    finally:
        if a.hog:
            d.s.write(b">bench.hog=0\n")
        if a.tx:
            d.s.write(b">bench.tx=80\n")
        time.sleep(.3)
        d.lines()
        (a.out / "log.txt").write_text("\n".join(d.log), encoding="utf-8")
    with wave.open(str(a.out / "reply.wav"), "wb") as w:
        w.setparams((1, 2, RATE, 0, "NONE", ""))
        w.writeframes(struct.pack(f"<{len(reply)}h", *reply))
    spans, zeros, rms = look(reply)
    keep = [l for l in d.log if re.search(r"bench (heard|reply)|call|wake|Guru|abort|tunnel|session|reset", l)]
    result = {"stat": stat[0], "spans": spans, "zeros": zeros, "rms": rms}
    (a.out / "result.json").write_text(json.dumps(result, ensure_ascii=False), encoding="utf-8")
    print(json.dumps(result, ensure_ascii=False))
    print("\n".join(keep[-80:]))


if __name__ == "__main__":
    sys.exit(main())
