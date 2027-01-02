"""学習に使う「Hey Muse」と、それに似た言葉の合成音声を作る。

  python make_voices.py 出力のフォルダ --piper en_US-libritts_r-medium.onnx --kokoro kokoro-v1.0.onnx voices-v1.0.bin --count 40000

Piper の LibriTTS-R(904人、CC BY 4.0)と Kokoro(Apache-2.0)を使う。日本語読みは発音記号で渡す。
Windows の声と、Syu さんの録音、web の hey-muse.wav は確認用なので、ここでは使わない。
"""
import argparse
import random
import wave
from concurrent.futures import ProcessPoolExecutor
from pathlib import Path

import numpy as np

RATE = 16000
# 英語の読みと、日本語の読み(ヘイミューズ、ヘイ、ミューズ、ヘーミューズ)
WAKE = ["heɪ mjˈuːz", "hˈeɪ mjˈuːz", "hˈeɪ, mjˈuːz", "hˈeɪ mjˈuːz!", "hˈeɪ mjˈuːs", "hˈɛɪ mjˈuːz",
        "heː mjˈɯːzɯ", "hˈeː mjɯːzɯ", "heɪ mjˈɯːzɯ", "hˈeɪ, mjˈɯːzɯ", "hˈeː, mjˈɯːzɯ", "heː mjˈɯːz", "heː mjˈuːzu", "hˈeː mjˈɯːdzɯ"]
GAP = .7        # 「ヘイ」と「ミューズ」の間をあける割合
# 似ているが、反応してはいけない言葉
NEAR = ["heɪ mjˈuːzɪk", "hˈeɪ njˈuːz", "hˈeɪ mjˈuːt", "hˈeɪ mˈuːs", "hˈeɪ mjˈuːl", "hˈeɪ mˈɛɹi", "hˈeɪ sˈɪɹi", "hˈeɪ ɡˈuːɡəl", "əmjˈuːz", "əmjˈuːzd",
        "mjˈuːz", "mjuːzˈiəm", "mjˈuːzɪk", "hˈeɪ", "hˈeɪ jˈuː", "hˈeɪ mˈɑːm", "hˈeɪ mˈæn", "ɛkskjˈuːz mˌiː", "mˈeɪ jˈuːz", "ðeɪ jˈuːz", "weɪ jˈuːz",
        "hˈeɪ hjˈuːz", "heɪ lˈuːz", "pleɪ mjˈuːzɪk", "seɪ mjˈuː", "deɪ njˈuːz", "ɡɹeɪ mˈuːs", "hˈeɪ mˈiːt", "heː mˈinna", "heː", "heː sˈoː nanda", "mjˈɯːʑikkɯ",
        "heː mjˈɯːʑikkɯ", "mjˈɯːzɯ", "heː mˈizɯ", "hˈeː mˈoːsɯ", "heiɡˈeɴ", "heimˈeɴ", "eːɡo mjˈɯːʑikarɯ", "njˈɯːsɯ", "eː njˈɯːsɯ", "heː njˈɯːsɯ",
        "kˈeː jɯː", "sˈeːjɯː", "meːjˈɯː", "teː mjˈoː", "heː mˈitsɯ", "heisˈei", "mjˈɯːtsɯː", "heː mjˈoːʑi"]


def edge(x):
    """前後の無音を切る"""
    loud = np.flatnonzero(np.abs(x) > np.abs(x).max() * .03)
    return x[loud[0]:loud[-1] + 1]


def save(path, x, rate):
    x = np.asarray(x, dtype=np.float64)
    if rate != RATE:
        from math import gcd

        from scipy.signal import resample_poly
        g = gcd(RATE, rate)
        x = resample_poly(x, RATE // g, rate // g)
    e = np.convolve(x ** 2, np.ones(160) / 160, "same")
    loud = np.flatnonzero(e > e.max() * 10 ** -3.5)      # 前後の無音を切る
    if len(loud) < RATE // 20:
        return
    x = x[max(0, loud[0] - 160):loud[-1] + 320]
    if len(x) > 2.2 * RATE:
        return
    x = (x / np.abs(x).max() * 20000).astype("<i2")
    with wave.open(str(path), "wb") as w:
        w.setparams((1, 2, RATE, 0, "NONE", ""))
        w.writeframes(x.tobytes())


def one_thread():
    """onnxruntime は1プロセスで全部のコアを使おうとするので、1本に抑える"""
    import onnxruntime as ort
    if getattr(ort, "calm", False):
        return
    real, ort.calm = ort.InferenceSession, True

    def start(path, sess_options=None, **k):
        o = sess_options or ort.SessionOptions()
        o.intra_op_num_threads = o.inter_op_num_threads = 1
        return real(path, sess_options=o, **k)
    ort.InferenceSession = start


def piper(job):
    model, out, kind, start, count = job
    one_thread()
    from piper import PiperVoice, SynthesisConfig
    voice, rng = PiperVoice.load(model), random.Random(f"{kind}{start}")
    people = voice.config.num_speakers
    for i in range(start, start + count):
        say = rng.choice(WAKE if kind == "wake" else NEAR)
        how = SynthesisConfig(speaker_id=i % people, length_scale=rng.uniform(.7, 1.6), noise_scale=rng.uniform(.3, .9), noise_w_scale=rng.uniform(.3, 1.1))
        def speak(text):
            return np.concatenate([c.audio_float_array for c in voice.synthesize(f"[[{text}]]", how)])
        if kind == "wake" and rng.random() < GAP:       # 「ヘイ」と「ミューズ」の間をあける言い方
            first, last = (edge(speak(t)) for t in (rng.choice(["hˈeɪ", "hˈeː", "heɪ"]), rng.choice(["mjˈuːz", "mjˈɯːzɯ", "mjˈuːzu"])))
            x = np.concatenate([first, np.zeros(int(rng.uniform(.03, .6) * voice.config.sample_rate), np.float32), last])
        else:
            x = speak(say)
        save(out / kind / f"p{i % people:03d}-{i}.wav", x, voice.config.sample_rate)
    return count


def kokoro(job):
    model, voices, out, kind, start, count = job
    one_thread()
    from kokoro_onnx import Kokoro
    k, rng = Kokoro(model, voices), random.Random(f"k{kind}{start}")
    names = sorted(k.get_voices())
    for i in range(start, start + count):
        # 2人の声を混ぜて、声の種類を増やす
        a, b, t = rng.choice(names), rng.choice(names), rng.choice([0, 0, .3, .5])
        style = k.get_voice_style(a) * (1 - t) + k.get_voice_style(b) * t
        x, rate = k.create(rng.choice(WAKE if kind == "wake" else NEAR).replace("ʑ", "ʥ"), voice=style, speed=rng.uniform(.65, 1.4), is_phonemes=True)
        save(out / kind / f"k-{i}.wav", x, rate)
    return count


def main():
    p = argparse.ArgumentParser()
    p.add_argument("out", type=Path)
    p.add_argument("--piper")
    p.add_argument("--kokoro", nargs=2)
    p.add_argument("--count", type=int, default=40000)
    p.add_argument("--start", type=int, default=0, help="この番号から。前に作ったものに足すとき")
    p.add_argument("--kinds", nargs="*", default=["wake", "near"])
    p.add_argument("--workers", type=int, default=12)
    a = p.parse_args()
    for kind in ("wake", "near"):
        (a.out / kind).mkdir(parents=True, exist_ok=True)
    step, jobs = 250, []
    for kind in a.kinds:
        if a.piper:
            jobs += [(piper, (a.piper, a.out, kind, i, step)) for i in range(a.start, a.start + a.count, step)]
        if a.kokoro:
            jobs += [(kokoro, (*a.kokoro, a.out, kind, i, step)) for i in range(a.start, a.start + a.count // 3, step)]
    with ProcessPoolExecutor(a.workers) as pool:
        left = [pool.submit(f, job) for f, job in jobs]
        for n, one in enumerate(left):
            one.result()
            if n % 20 == 0:
                print(n, "/", len(left), flush=True)


if __name__ == "__main__":
    main()
