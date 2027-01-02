"""「Hey Muse」の検出器を学習し、端末で動かす重みを書き出す。

  python train.py 出力のフォルダ データのフォルダ ... [--width 80] [--steps 40000]

入力は 10ミリ秒ごとの40本の特徴、出力は 30ミリ秒ごとの1つの値。未来の音は使わないので、そのまま順に流して使える。
"""
import argparse
import json
import time
from pathlib import Path

import numpy as np
import torch
import torch.nn.functional as F
from torch import nn

KERNELS, STRIDE = (5, 9, 9, 13, 13, 17), 3


class Causal(nn.Conv1d):
    def forward(self, x):
        return super().forward(F.pad(x, (self.kernel_size[0] - self.stride[0], 0)))


class Detector(nn.Module):
    def __init__(self, width=80):
        super().__init__()
        self.first = Causal(40, width, 5, stride=STRIDE, bias=False)
        self.first_norm = nn.BatchNorm1d(width)
        self.deep = nn.ModuleList(Causal(width, width, k, groups=width, bias=False) for k in KERNELS)
        self.wide = nn.ModuleList(nn.Conv1d(width, width, 1, bias=False) for _ in KERNELS)
        self.norm = nn.ModuleList(nn.BatchNorm1d(width) for _ in KERNELS)
        self.last = nn.Conv1d(width, 1, 1)

    def forward(self, x):                   # x: (個数, 40, 時間)、0〜255
        x = F.relu(self.first_norm(self.first(x / 128 - 1)))
        for deep, wide, norm in zip(self.deep, self.wide, self.norm):
            x = x + F.relu(norm(wide(deep(x))))
        return self.last(x)[:, 0]


def target_loss(y, end):
    """言い終わりの前後 0.35 秒のどこかで反応すればよい。その前と、ずっと後では反応しない"""
    t = torch.arange(y.shape[1], device=y.device)[None] * STRIDE + STRIDE - 1
    end = end[:, None]
    good = (t >= end - 6) & (t <= end + 30)
    bad = (t < end - 25) | (t > end + 90)
    top = (y.masked_fill(~good, -1e4)).topk(3, 1).values.mean(1)
    wrong = (F.softplus(y) * bad).topk(6, 1).values.mean(1)
    return F.softplus(-top), wrong


def export(model, path):
    """BatchNorm を畳み込みに含めて、float32 を並べる。順番は detector.h と同じ"""
    m, out = model.eval(), []

    def put(t):
        out.append(t.detach().float().cpu().numpy().ravel())

    def fold(w, norm):
        g = norm.weight / (norm.running_var + norm.eps).sqrt()
        return w * g[:, None, None], norm.bias - norm.running_mean * g
    w, b = fold(m.first.weight, m.first_norm)
    put(w)                                  # [出力][入力40][時間5]
    put(b)
    for deep, wide, norm in zip(m.deep, m.wide, m.norm):
        put(deep.weight)                    # [幅][1][時間]
        w, b = fold(wide.weight, norm)
        put(w)                              # [出力][入力][1]
        put(b)
    put(m.last.weight)
    put(m.last.bias)
    np.concatenate(out).astype("<f4").tofile(path)


def main():
    p = argparse.ArgumentParser()
    p.add_argument("out", type=Path)
    p.add_argument("data", type=Path, nargs="+", help="make_data.py の出力。いくつでも")
    p.add_argument("--width", type=int, default=80)
    p.add_argument("--steps", type=int, default=40000)
    p.add_argument("--batch", type=int, default=2048)
    p.add_argument("--lr", type=float, default=3e-3)
    p.add_argument("--wrong", type=float, default=2.0, help="反応してはいけない所の重み")
    p.add_argument("--small", action="store_true", help="データを GPU に置かない。ほかのことに GPU を使っているとき")
    p.add_argument("--wake-from", type=Path, nargs="*", help="「Hey Muse」は、このフォルダのものだけを使う")
    a = p.parse_args()
    a.out.mkdir(parents=True, exist_ok=True)
    dev = "cuda" if torch.cuda.is_available() else "cpu"
    sets = {}
    for kind in ("wake", "near", "other", "hard", "hardnear"):
        files = sorted(f for d in (a.wake_from if kind == "wake" and a.wake_from else a.data) for f in d.glob(f"{kind}-*.npz"))
        if not files:
            continue
        ends = [np.load(f)["end"] for f in files]      # 1つずつ読む。まとめて読むと、メモリが2倍いる
        shape = (sum(map(len, ends)), *np.load(files[0])["x"].shape[1:])
        # --small なら、メモリの代わりにファイルに置く(学習が終わったら消してよい)
        x = np.memmap(a.out / f"{kind}.tmp", np.uint8, "w+", shape=shape) if a.small else np.empty(shape, np.uint8)
        at = 0
        for f, e in zip(files, ends):
            x[at:at + len(e)] = np.load(f)["x"]
            at += len(e)
        sets[kind] = (torch.from_numpy(x), torch.from_numpy(np.concatenate(ends).astype(np.int64)))
        if dev == "cuda" and not a.small and sets[kind][0].numel() < 11e9:
            sets[kind] = tuple(t.to(dev) for t in sets[kind])
        print(kind, tuple(sets[kind][0].shape), sets[kind][0].device, flush=True)
    share = {"wake": a.batch * 3 // 8, "near": a.batch // 8, "other": a.batch // 2}
    if "hard" in sets:          # 前の検出器がまちがえかけた音を、半分混ぜる
        share |= {"other": a.batch // 4, "hard": a.batch // 4}
    if "hardnear" in sets:
        share |= {"near": a.batch // 16, "hardnear": a.batch // 16}
    test = {k: 2000 if len(v[0]) > 20000 else len(v[0]) // 10 for k, v in sets.items()}       # 終わりのほうは、学習に使わない
    model = Detector(a.width).to(dev)
    print("重みの数", sum(q.numel() for q in model.parameters()), flush=True)
    opt = torch.optim.AdamW(model.parameters(), a.lr, weight_decay=1e-2)
    plan = torch.optim.lr_scheduler.OneCycleLR(opt, a.lr, total_steps=a.steps, pct_start=.1)
    began = time.time()
    for step in range(1, a.steps + 1):
        xs, ends = [], []
        for kind, n in share.items():
            x, e = sets[kind]
            i = torch.randint(len(x) - test[kind], (n,), device=x.device)
            xs.append(x[i].to(dev, non_blocking=True))
            ends.append(e[i].to(dev))
        x = torch.cat(xs).float().transpose(1, 2)
        # 一部の帯と時間を隠す
        for axis, most in ((1, 8), (2, 25)):
            n = x.shape[axis]
            size, at = torch.randint(0, most, (len(x), 1), device=dev), torch.randint(0, n, (len(x), 1), device=dev)
            hide = (torch.arange(n, device=dev)[None] >= at) & (torch.arange(n, device=dev)[None] < at + size)
            x = x.masked_fill(hide[:, :, None] if axis == 1 else hide[:, None], 0)
        with torch.autocast(dev, torch.bfloat16, enabled=dev == "cuda"):
            y = model(x)
        y = y.float()
        n = share["wake"]
        hit, early = target_loss(y[:n], ends[0])
        loud = F.softplus(y[n:]).topk(6, 1).values.mean(1)
        loss = hit.mean() + a.wrong * (.3 * early.mean() + loud.mean())
        opt.zero_grad(set_to_none=True)
        loss.backward()
        torch.nn.utils.clip_grad_norm_(model.parameters(), 1)
        opt.step()
        plan.step()
        if step % 1000 == 0 or step == a.steps:
            model.eval()
            with torch.no_grad():
                best = {}
                for kind, (x, e) in sets.items():
                    y = torch.cat([model(c.to(dev).float().transpose(1, 2)) for c in x[len(x) - test[kind]:].split(500)])
                    if kind == "wake":
                        t = torch.arange(y.shape[1], device=dev)[None] * STRIDE + 2
                        e = e[len(e) - test[kind]:].to(dev)[:, None]
                        y = y.masked_fill((t < e - 25) | (t > e + 60), -1e4)
                    best[kind] = y.max(1).values
            model.train()
            cut = best["other"].sort().values[int(len(best["other"]) * .999) - 1]
            print(f"{step} 損失 {loss.item():.4f}  関係ない音の99.9%を落とすとき: 気づく {(best['wake'] > cut).float().mean():.3f}、似た言葉に反応 {(best['near'] > cut).float().mean():.3f}"
                  f"  {time.time() - began:.0f}秒", flush=True)
            torch.save({"width": a.width, "state": model.state_dict()}, a.out / "model.pt")
    export(model, a.out / "model.f32")
    (a.out / "model.json").write_text(json.dumps({"width": a.width, "kernels": KERNELS, "stride": STRIDE, "first": 5}))


if __name__ == "__main__":
    main()
