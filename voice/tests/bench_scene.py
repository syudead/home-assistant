"""声を出してもらわずに、呼びかけへの反応を測る。PC のスピーカーから場面を流し、Watcher と reSpeaker で同時に録る。

  python bench_scene.py make 場面のフォルダ テレビ代わりの声.wav 声.wav ...
  python bench_scene.py run  場面のフォルダ 結果のフォルダ スピーカーの名前の一部 --relay wss://.../api/voice --db -30 [--watcher COM3] [--respeaker] [--only 名前 ...]

場面は46秒ずつ。calm: 呼びかけだけ / tv12 tv6 tv0: テレビ代わりの声より 12、6、0 dB 大きい呼びかけ / tvonly: テレビ代わりの声だけ。
Watcher は録っている間と、取り出すまでの間は通話を始めない。採点は bench_score.js。録音は PC の外へ出さない。
iPad も呼びかけに反応するので、場面ごとに声の中継(relay_ws.py)を止め、止まったと確かめられなければ鳴らさない。
"""
import argparse
import array
import json
import math
import sys
import threading
import time
import wave
from pathlib import Path

RATE, LONG, FIRST, GAP = 16000, 46, 5.0, 4.0


def read(path):
    with wave.open(str(path)) as w:
        assert w.getparams()[:3] == (1, 2, RATE), path
        return array.array("h", w.readframes(w.getnframes()))


def write(path, samples, channels=1):
    with wave.open(str(path), "wb") as w:
        w.setparams((channels, 2, RATE, 0, "NONE", ""))
        w.writeframes(samples.tobytes())


def tenths(x):
    return [math.sqrt(sum(v * v for v in x[i:i + 1600]) / 1600) for i in range(0, len(x) - 1599, 1600)]


# PC の画面のスピーカー(EV3237)の音を人の声の形に寄せる補正。(Hz, dB)。
# 400 Hz より下はほとんど出ないスピーカーなので、合わせきれない
EQ = (200, 12), (320, 12), (500, 6), (800, 3), (3200, -4), (5100, -4)


def shaped(x):
    """EQ をかけ、いちばん大きい 0.1 秒の大きさと波の高さが、かける前や割れる所を超えないように下げる"""
    y = [float(v) for v in x]
    for hz, db in EQ:
        a, w = 10 ** (db / 40), 2 * math.pi * hz / RATE
        al, c = math.sin(w) / 2.8, -2 * math.cos(w)
        d = 1 + al / a
        b0, b1, b2, a2 = (1 + al * a) / d, c / d, (1 - al * a) / d, (1 - al / a) / d
        x1 = x2 = y1 = y2 = 0.0
        for i, v in enumerate(y):
            o = b0 * v + b1 * x1 + b2 * x2 - b1 * y1 - a2 * y2
            x1, x2, y1, y2 = v, x1, o, y1
            y[i] = o
    cut = min(1.0, max(tenths(x)) / max(max(tenths(y)), 1e-9), 32000 / max(max(map(abs, y)), 1e-9))
    print("補正をかけた。音量を上げないために下げた", round(20 * math.log10(cut), 1), "dB")
    return [v * cut for v in y]


def make(out, tv, voices):
    """声は、いちばん大きい 0.1 秒を -12 dBFS にそろえる。テレビ代わりの声は、大きいほうから1割の所を基準にする"""
    out.mkdir(parents=True, exist_ok=True)
    top = 32768 * 10 ** (-12 / 20)
    tv_x, calls_per, n = read(tv), int((LONG - FIRST - 3) / GAP), LONG * RATE
    level = sorted(tenths(tv_x))
    tv_gain = top / level[len(level) * 9 // 10]
    said = [(Path(f).stem, read(f)) for f in voices]
    turn = at_tv = 0
    for name, over in (("calm", None), ("tv12", 12), ("tv6", 6), ("tv0", 0), ("tvonly", None)):
        x, calls = [0.0] * n, []
        if name.startswith("tv"):
            g = tv_gain * 10 ** (-(over or 0) / 20)
            for i in range(n):
                x[i] = tv_x[(at_tv + i) % len(tv_x)] * g
            at_tv += n
        if name != "tvonly":
            for k in range(calls_per):
                who, v = said[turn % len(said)]
                turn += 1
                g, start = top / max(tenths(v)), FIRST + k * GAP
                for i, s in enumerate(v):
                    x[int(start * RATE) + i] += s * g
                calls.append({"at": start, "end": start + len(v) / RATE, "voice": who})
        worst = max(map(abs, x))
        cut = min(1.0, 32000 / worst)
        write(out / f"{name}.wav", array.array("h", (int(v * cut) for v in x)))
        (out / f"{name}.json").write_text(json.dumps({"over": over, "calls": calls, "cut_db": 20 * math.log10(cut)}))
        print(name, "呼びかけ", len(calls), "割れないように下げた", round(20 * math.log10(cut), 1), "dB")


def run(a):
    import sounddevice as sd

    sys.path.insert(0, str(Path(__file__).parent))
    from relay_ws import ask, pause

    def wasapi(name, key):
        found = [i for i, d in enumerate(sd.query_devices()) if name.lower() in d["name"].lower() and d[key] >= 1
                 and sd.query_hostapis(d["hostapi"])["name"] == "Windows WASAPI"]
        if not found:
            raise SystemExit(f"{name} が見つかりません")
        return found[0]

    a.out.mkdir(parents=True, exist_ok=True)
    speaker, auto = wasapi(a.speaker, "max_output_channels"), sd.WasapiSettings(auto_convert=True)
    watcher = None
    if a.watcher:
        from watcher_call import Watcher, slow_down
        from watcher_mic import fetch
        slow_down()
        watcher = Watcher(a.watcher)
        print("Watcher", watcher.ask("version", r"@version (\S+)")[1])
    try:
        plans = [p for p in sorted(a.scenes.glob("*.json")) if not a.only or p.stem in a.only]
        for turn, plan in ((t, p) for t in range(a.times) for p in plans):
            name = f"{plan.stem}{f'-{turn + 1}' if a.times > 1 else ''}"
            if not a.harmless:
                pause(a.relay, 10)
            g = 10 ** (min(a.db, 0) / 20)
            x = array.array("h", (int(v * g) for v in (shaped if a.eq else list)(read(plan.with_suffix(".wav")))))
            heard, lock = array.array("h"), threading.Lock()

            def take(data, frames, when, status):
                with lock:
                    heard.frombytes(bytes(data))

            mic = a.respeaker and sd.RawInputStream(samplerate=RATE, device=wasapi("respeaker", "max_input_channels"), channels=2,
                                                    dtype="int16", callback=take,
                                                    extra_settings=sd.WasapiSettings(exclusive=True))   # 共有だと、Windows の声の加工(雑音消し)が入る
            if watcher:
                watcher.ask("bench.rec.now", r"@bench rec on")
            started, offset = time.monotonic(), {}
            if mic:
                mic.start()
                while not heard:
                    time.sleep(.01)
                offset["respeaker"] = -(time.monotonic() - len(heard) / 2 / RATE)
            with sd.RawOutputStream(samplerate=RATE, device=speaker, channels=1, dtype="int16", extra_settings=auto) as sound:
                began, clock = time.monotonic(), time.time()
                offset = {k: began + v for k, v in offset.items()}
                offset["watcher"] = began - started
                sound.write(x.tobytes())
            time.sleep(.5)
            if mic:
                mic.stop()
                mic.close()
                write(a.out / f"{name}.respeaker.wav", heard, 2)
            if watcher:
                fetch(watcher, a.out, f"{name}.watcher")
                watcher.ask("bench.end", r"@bench end")
            (a.out / f"{name}.json").write_text(json.dumps(json.loads(plan.read_text()) | {"offset": offset, "db": a.db, "eq": a.eq, "played_at": clock}))
            print(name, "済み", flush=True)
        if not a.harmless:
            (a.out / "ipad.log").write_text(json.dumps(ask(a.relay, {"t": "recent"}, "recent")["recent"]), encoding="utf-8")
    finally:
        if not a.harmless:
            pause(a.relay, 0)
        if watcher:
            watcher.lines()
            (a.out / "watcher.log").write_text("\n".join(l for l in watcher.log if "wake" in l or "version" in l), encoding="utf-8")


def main():
    p = argparse.ArgumentParser()
    s = p.add_subparsers(dest="do", required=True)
    m = s.add_parser("make")
    m.add_argument("scenes", type=Path)
    m.add_argument("tv", type=Path)
    m.add_argument("voices", nargs="+")
    r = s.add_parser("run")
    r.add_argument("scenes", type=Path)
    r.add_argument("out", type=Path)
    r.add_argument("speaker")
    how = r.add_mutually_exclusive_group(required=True)
    how.add_argument("--relay")
    how.add_argument("--harmless", action="store_true", help="iPad が Muse へ送っても困らない(頼みごとの言葉がない)と確かめた場面だけ")
    r.add_argument("--db", type=float, default=-30)
    r.add_argument("--eq", action="store_true", help="鳴らす前に、人の声の形に寄せる補正をかける")
    r.add_argument("--watcher")
    r.add_argument("--respeaker", action="store_true")
    r.add_argument("--only", nargs="*")
    r.add_argument("--times", type=int, default=1, help="同じ場面を繰り返す回数")
    a = p.parse_args()
    make(a.scenes, a.tv, a.voices) if a.do == "make" else run(a)


if __name__ == "__main__":
    main()
