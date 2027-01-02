"""「Hey Muse」の合成音声を PC のスピーカーから小さめに流し、reSpeaker で録る。

  python respeaker_play.py 再生デバイスの名前の一部 出力のフォルダ 声.wav ...

声は 16kHz・モノラル・16ビット。はじめの8秒は何も流さず、部屋(テレビ)の大きさを測る。次に声を1つ小さく流して、
録音の左(生のマイク)に届く大きさから音量を決め、部屋の音より 12、6、0 dB 大きい声で順に流す。部屋が静かなら 30 dB 上まで。
音量はデジタルで下げるだけで、Windows の音量は変えない。流す最大は -12 dBFS。
"""
import array
import json
import math
import sys
import threading
import time
import wave
from pathlib import Path

import sounddevice as sd

RATE, GAP, MOST = 16000, 3.4, -12.0


def loudest(x):
    """いちばん大きい 0.1 秒の大きさ(dBFS)"""
    return max((10 * math.log10(sum(v * v for v in x[i:i + 1600]) / 1600 / 32768 ** 2 + 1e-12) for i in range(0, len(x) - 1600, 800)),
               default=-120)


def usual(x):
    """大きいほうから2割の、0.1 秒の大きさ"""
    e = sorted(10 * math.log10(sum(v * v for v in x[i:i + 1600]) / 1600 / 32768 ** 2 + 1e-12) for i in range(0, len(x) - 1600, 1600))
    return e[len(e) * 8 // 10]


def wasapi(name, key):
    found = [i for i, d in enumerate(sd.query_devices()) if name.lower() in d["name"].lower() and d[key] >= 1
             and sd.query_hostapis(d["hostapi"])["name"] == "Windows WASAPI"]
    if not found:
        raise SystemExit(f"{name} が見つかりません")
    return found[0]


def main():
    speaker, out, files = wasapi(sys.argv[1], "max_output_channels"), Path(sys.argv[2]), sys.argv[3:]
    out.mkdir(parents=True, exist_ok=True)
    voices = []
    for f in files:
        with wave.open(f) as w:
            assert w.getparams()[:3] == (1, 2, RATE), f
            voices.append(array.array("h", w.readframes(w.getnframes())))
    heard, lock = array.array("h"), threading.Lock()

    def take(data, frames, when, status):
        with lock:
            heard.frombytes(bytes(data))

    def now():
        with lock:
            return len(heard) // 2

    def play(voice, db):
        """声のいちばん大きい所を db (dBFS) にして流す。録音での始まり(秒)を返す"""
        peak = max(map(abs, voice)) / 32768
        db = min(db, MOST, loudest(voice) - 20 * math.log10(peak) - 1)      # 割らない
        g = 10 ** ((db - loudest(voice)) / 20)
        at = now() / RATE
        sd.play(array.array("f", [v * g / 32768 for v in voice]), RATE, device=speaker,
                blocking=True, extra_settings=sd.WasapiSettings(auto_convert=True))
        return at, db

    with sd.RawInputStream(samplerate=RATE, device=wasapi("respeaker", "max_input_channels"), channels=2, dtype="int16",
                           callback=take, extra_settings=sd.WasapiSettings(auto_convert=True)):
        time.sleep(8)
        room = usual(heard[2 * RATE::2])
        level, got = -45.0, -120.0
        while level <= MOST:                    # 部屋の音より大きく聞こえるまで、少しずつ上げる
            at, used = play(voices[0], level)
            time.sleep(1)
            got = loudest(heard[int(at * RATE) * 2::2])
            if got > room + 8 or used < level:
                break
            level += 5
        gain = got - used                       # スピーカーから左のマイクまで
        print(f"部屋 {room:.0f} dB、{used:.0f} dB で流して {got:.0f} dB で届いた", flush=True)
        calls = []
        for over in ((12, 6, 0) if room > -50 else (30, 20, 12)):
            for f, v in zip(files, voices):
                at, used = play(v, room + over - gain)
                calls.append({"at": at, "voice": Path(f).stem, "over": over, "short": room + over - gain - used})
                time.sleep(max(0, GAP - len(v) / RATE))
    with wave.open(str(out / "rs.wav"), "wb") as w:
        w.setparams((2, 2, RATE, 0, "NONE", ""))
        w.writeframes(heard.tobytes())
    (out / "calls.json").write_text(json.dumps({"room": room, "gain": gain, "calls": calls}))
    print("呼んだ回数", len(calls), " 足りない音量の最大", round(max(c["short"] for c in calls), 1), "dB")


if __name__ == "__main__":
    main()
