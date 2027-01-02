"""「Hey Muse」に、テレビの声、音楽、雑音、部屋の響きを重ね、端末の検出器と同じ特徴(40本、10ミリ秒ごと)にする。

  python make_data.py 声のフォルダ 出力のフォルダ --speech フォルダ ... --music フォルダ ... --noise フォルダ ... [--rooms フォルダ ...] --wake 300000 --other 600000

声のフォルダに wake-ja と near-ja(日本語の合成音声)があれば、半分はそこから選ぶ。
1つ4秒。特徴は 0〜26 を 0〜255 にした uint8。wake-*.npz の end は、言い終わった時刻(10ミリ秒単位)。
--hard model.pt を付けると、その検出器がまちがえかけた「関係ない音」だけを残す(hard-*.npz、hardnear-*.npz)。学習し直すときに使う。
名前に「確認」用の印(--hold で指定した割合)がついた背景は、学習に使わず held.json に残す。
"""
import argparse
import hashlib
import json
import random
from concurrent.futures import ProcessPoolExecutor
from pathlib import Path

import numpy as np
import soundfile as sf

RATE, LONG, FRAMES = 16000, 4 * 16000, 398
SETS = {}


def load(path, want=None):
    """16kHz のモノラル。want 個だけ、でたらめな所から読む"""
    info = sf.info(path)
    assert info.samplerate == RATE, path
    if want and info.frames > want:
        x, _ = sf.read(path, start=random.randrange(info.frames - want), frames=want, dtype="float32", always_2d=True)
    else:
        x, _ = sf.read(path, dtype="float32", always_2d=True)
    return x[:, 0]


def loudest(x):
    """いちばん大きい 0.1 秒の大きさ"""
    if len(x) < 1600:
        return float(np.sqrt((x ** 2).mean()) + 1e-9)
    c = np.cumsum(np.concatenate([[0], x.astype(np.float64) ** 2]))
    return float(np.sqrt((c[1600::400] - c[:-1600:400]).max() / 1600) + 1e-9)


def room(x):
    """部屋の響き。直接の音に、だんだん小さくなる雑音状の響きを足す"""
    if random.random() < .15:
        return x
    if SETS.get("rooms") and random.random() < .7:      # 本物の部屋で測った響き
        tail = load(random.choice(random.choice(SETS["rooms"])))      # 途中から読むと、直接の音が抜ける
        first = int(np.abs(tail).argmax())
        tail = tail[first:first + RATE] / np.abs(tail).max()
        if random.random() < .4:                        # もっと離れた所: 直接の音だけを小さくする
            tail = tail.copy()
            tail[:80] *= random.uniform(.2, 1)
        size = 1 << int(np.ceil(np.log2(len(x) + len(tail))))
        return np.fft.irfft(np.fft.rfft(x, size) * np.fft.rfft(tail, size), size)[:len(x) + 1600].astype(np.float32)
    rt, n = random.uniform(.12, .7), int(RATE * .5)
    tail = np.random.randn(n) * 10 ** (-3 * np.arange(n) / RATE / rt)
    gap = random.randrange(16, 160)
    tail[:gap] = 0
    tail *= 10 ** (-random.uniform(-3, 15) / 20) / (np.sqrt((tail ** 2).sum()) + 1e-9)
    tail[0] = 1
    size = 1 << int(np.ceil(np.log2(len(x) + n)))
    return np.fft.irfft(np.fft.rfft(x, size) * np.fft.rfft(tail, size), size)[:len(x) + 1600].astype(np.float32)


def tint(x):
    """マイクやスピーカーの癖。なだらかに高い音や低い音を強める"""
    f = np.fft.rfftfreq(len(x), 1 / RATE)
    at = np.log2(np.maximum(f, 60) / 60)
    points = np.cumsum(np.random.randn(9) * 2.5)
    db = np.interp(at, np.arange(9), points - points.mean())
    if random.random() < .5:
        db = db - 24 * np.maximum(0, np.log2(random.uniform(80, 250) / np.maximum(f, 20)))
    return np.fft.irfft(np.fft.rfft(x) * 10 ** (np.clip(db, -30, 15) / 20), len(x)).astype(np.float32)


def squeeze(x, r):
    return np.interp(np.arange(0, len(x) - 1, r), np.arange(len(x)), x).astype(np.float32)


def background(n):
    """テレビの声、音楽、その両方、雑音。大きさは、いちばん大きい 0.1 秒が 1"""
    def fill(kind):
        out, k = np.zeros(n, np.float32), 0
        while k < n:
            x = load(random.choice(SETS[kind]), n)
            x = x / loudest(x)
            m = min(n - k, len(x))
            out[k:k + m] = x[:m]
            k += m + (random.randrange(1600, 12000) if kind == "speech" else 0)
        return out
    t = random.random()
    if t < .5:
        x = fill("speech")
    elif t < .65:
        x = fill("speech") + fill("speech") * random.uniform(.3, 1)
    elif t < .8:
        x = fill("speech") + fill("music") * random.uniform(.1, 1)
    elif t < .9:
        x = fill("music")
    else:
        x = fill("noise")
    x = room(x)[:n]
    return x / loudest(x)


def features(x):
    from pymicro_features import MicroFrontend
    f, raw, at, out = MicroFrontend(), np.clip(x * 32767, -32768, 32767).astype("<i2").tobytes(), 0, []
    while at + 320 <= len(raw):
        got = f.process_samples(raw[at:at + 320])
        at += got.samples_read * 2
        if got.features:
            out.append(got.features)
    return np.clip(np.rint(np.asarray(out, np.float32) * (255 / 26)), 0, 255).astype(np.uint8)


def steady(n):
    """換気扇やパソコンのファン、マイクそのもののような、続いている雑音。いちばん大きい 0.1 秒が 1"""
    f = np.fft.rfftfreq(n, 1 / RATE)
    points = np.cumsum(np.random.randn(10) * 3)
    shape = -random.uniform(0, 9) * np.log2(np.maximum(f, 60) / 60) + np.interp(np.log2(np.maximum(f, 20) / 20), np.arange(10), points)
    s = np.fft.rfft(np.random.randn(n)) * 10 ** (shape / 20)
    if random.random() < .3:                                # うなり
        base = random.uniform(45, 400)
        for k in range(1, random.randrange(2, 8)):
            i = int(round(base * k * n / RATE))
            if i < len(s):
                s[i] += np.abs(s).max() * random.uniform(.5, 6)
    x = np.fft.irfft(s, n).astype(np.float32)
    return x / loudest(x)


def clip(kind):
    """1つ作る。kind: wake / near / other"""
    x, end = np.zeros(LONG, np.float32), -1
    floor = 10 ** (random.uniform(-75, -48) / 20)
    hum = np.cumsum(np.random.randn(LONG)) if random.random() < .3 else None
    x += np.random.randn(LONG).astype(np.float32)
    if hum is not None:
        hum = hum - np.convolve(hum, np.ones(400) / 400, "same")
        x += (hum / (hum.std() + 1e-9)).astype(np.float32) * 2
    x *= floor / loudest(x)
    level = 10 ** (random.uniform(-58, -14) / 20)
    if kind != "other":
        v = load(random.choice(SETS[kind + "-ja"] if SETS.get(kind + "-ja") and random.random() < .5 else SETS[kind]))
        v = squeeze(v, 2 ** random.uniform(-.35, .5))       # 大人の低い声から、子どもに近い高い声まで
        tail = len(v)
        v = room(v)
        v = v / loudest(v) * level
        end = random.randrange(int(2.0 * RATE), int(3.45 * RATE))
        start = max(0, end - tail)
        m = min(len(v), LONG - start)
        x[start:start + m] += v[:m]
        end = start + tail
    if random.random() < (.8 if kind != "other" else .97):
        snr = random.choice([random.uniform(-3, 8), random.uniform(3, 20)]) if kind != "other" else 0
        b = background(LONG) * level * 10 ** (-snr / 20)
        if kind != "other" and random.random() < .15:       # 途中から鳴り出す、途中で止む
            cut = random.randrange(LONG)
            b[:cut] *= 0 if random.random() < .5 else 1
        x += b
    x = tint(x)
    if random.random() < .6:                                # 声の大きさとの差が 0〜22 dB
        x += steady(LONG) * level * 10 ** (-random.uniform(0, 22) / 20)
    return features(x)[:FRAMES], end // 160


def tempting(model, fs, cut=.15):
    """検出器の値(3つの平均)が cut を超えるものだけを残す"""
    import torch
    from train import Detector
    torch.set_num_threads(1)
    if "detector" not in SETS:
        saved = torch.load(model, map_location="cpu")
        SETS["detector"] = Detector(saved["width"])
        SETS["detector"].load_state_dict(saved["state"])
        SETS["detector"].eval()
    with torch.no_grad():
        x = torch.from_numpy(np.stack(fs)).float().transpose(1, 2)
        y = torch.cat([torch.sigmoid(SETS["detector"](c)) for c in x.split(100)])
        top = torch.nn.functional.avg_pool1d(y[:, None], 3, 1)[:, 0].max(1).values.numpy()
    return [f for f, t in zip(fs, top) if t > cut]


def work(job):
    kind, out, number, count, sets, seed, hard = job
    SETS.update(sets)
    random.seed(seed)
    np.random.seed(seed % 2 ** 32)
    fs, ends = [], []
    while len(fs) < count:
        f, end = clip(kind)
        if len(f) == FRAMES:
            fs.append(f)
            ends.append(end)
    if hard:
        fs = tempting(hard, fs)
        if fs:
            np.savez(out / f"{'hard' if kind == 'other' else 'hardnear'}-{number:04d}.npz", x=np.stack(fs), end=np.full(len(fs), -1, np.int16))
        return len(fs)
    np.savez(out / f"{kind}-{number:04d}.npz", x=np.stack(fs), end=np.array(ends, np.int16))
    return count


def main():
    p = argparse.ArgumentParser()
    p.add_argument("voices", type=Path)
    p.add_argument("out", type=Path)
    for k in ("speech", "music", "noise"):
        p.add_argument(f"--{k}", type=Path, nargs="+", required=True)
    p.add_argument("--rooms", type=Path, nargs="*", default=[], help="部屋の響きの wav(OpenSLR 28 の real_rirs と simulated_rirs)")
    p.add_argument("--wake", type=int, default=300000)
    p.add_argument("--near", type=int, default=150000)
    p.add_argument("--other", type=int, default=600000)
    p.add_argument("--hold", type=float, default=.1)
    p.add_argument("--workers", type=int, default=28)
    p.add_argument("--hard", help="まちがえかけた音だけを残すときの model.pt")
    p.add_argument("--seed", default="")
    a = p.parse_args()
    a.out.mkdir(parents=True, exist_ok=True)
    held, sets = {}, {k: [str(f) for f in sorted((a.voices / k).glob("*.wav"))] for k in ("wake", "near", "wake-ja", "near-ja")}
    for k in ("speech", "music", "noise"):
        found = [str(f) for d in getattr(a, k) for e in ("wav", "flac") for f in sorted(d.rglob(f"*.{e}"))]
        keep = [f for f in found if int(hashlib.md5(Path(f).name.encode()).hexdigest(), 16) % 1000 < a.hold * 1000]
        held[k], sets[k] = keep, sorted(set(found) - set(keep))
    # フォルダごとに同じ割合で選ぶ。本物の響きは、計算で作ったものよりずっと少ない
    sets["rooms"] = [r for d in a.rooms if (r := [str(f) for f in sorted(d.rglob("*.wav")) if "noise" not in f.name])]
    (a.out / "held.json").write_text(json.dumps(held))
    print({k: len(v) for k, v in sets.items()}, "確認用", {k: len(v) for k, v in held.items()}, flush=True)
    jobs = [(k, a.out, i, 2000, sets, int(hashlib.md5(f"{a.seed}{k}{i}".encode()).hexdigest()[:8], 16), a.hard) for k in ("wake", "near", "other") for i in range(-(-getattr(a, k) // 2000))]
    with ProcessPoolExecutor(a.workers) as pool:
        total = 0
        for n, got in enumerate(pool.map(work, jobs)):
            total += got
            if n % 20 == 0:
                print(n, "/", len(jobs), "残した数", total, flush=True)


if __name__ == "__main__":
    main()
