"""学習に使う日本語の「ヘイ、ミューズ」と、それに似た言葉の合成音声を作る。

  python make_irodori.py 出力のフォルダ --code Irodori-TTSのフォルダ --count 15000 [--start 0] [--kinds wake near]

Irodori-TTS(MIT)を使い、出力のフォルダの wake-ja と near-ja に置く。声の見本(参照音声)は使わない。
半分は声を決めずに作り(毎回違う声になる)、半分は年齢や性別を言葉で頼んで作る。実在の人の声はまねない。
"""
import argparse
import random
import subprocess
import sys
import time
from pathlib import Path

from make_voices import save

WAKE = ["ヘイ、ミューズ"] * 4 + ["ヘイミューズ"] * 4 + ["ヘイ、ミューズ!"] * 2 + ["ヘイミューズ!", "ヘーイ、ミューズ", "ヘイ ミューズ?", "ヘイ、ミューズ?", "ヘイ……ミューズ", "ヘイ……ミューズ", "ヘイ[brief pause]ミューズ",
        "ヘイ、ミューズ。", "ヘイ。ミューズ。", "ヘイ、ミューズー", "ヘーミューズ", "へい、みゅーず", "ねえ、ヘイ、ミューズ", "あ、ヘイ、ミューズ", "Hey Muse", "Hey, Muse!"]
# 似ているが、反応してはいけない言葉
NEAR = ["ヘイ", "ヘイ!", "ミューズ", "ミューズ!", "ミューズって", "ミューズの", "へえ、そうなんだ", "へえ、ミュージカル", "ヘイ、みんな", "ヘイ、シリ", "ヘイ、タクシー", "ヘイ、お待ち", "ヘイ、ユー",
        "ミュージック", "ヘイ、ミュージック", "ミュージカル", "映画ミュージカル", "ミュージアム", "ミュージシャン", "ニュース", "ねえ、ニュース見た?", "テレビのニュースです", "10時のニュース",
        "へえ、ニュース?", "ヘイ、ニュース", "平民", "平面図", "平均", "平和", "平日", "名字", "美術館", "休みます", "見ます", "水", "ねえ、水", "はい、水", "はい、見ます", "ええ、見ず知らずの",
        "エイミー", "エイミーです", "有名", "有名です", "ええ、無事です", "冷房", "迷惑", "メイク", "ねえ、見つけた", "ねえ、みんな", "ねえ、ママ", "ねえ、見て", "へえ、見せて", "テイク", "ケーキ", "平凡",
        "兵隊", "塀の上", "返事", "部屋、見ます", "ゲーム", "ゲームする", "命中", "名水", "ミルク", "ミュート", "ヘイ、ミュート", "ヒューズ", "ヘイ、ヒューズ", "ブルース", "ジュース", "ヘイ、ジュース", "シューズ",
        "レビューする", "デビューする", "メニューです", "OK、グーグル", "アレクサ"]
HOW = ["", "", "", "[calm]", "[cheerful]", "[casual]", "[serious]", "[sleepy]", "[bored]", "[gentle]", "[loud, calling out]", "[tired]", "[playful]", "[matter-of-fact]", "[irritated]", "[hushed]"]
WHO = ["成人男性", "中年の男性", "若い男性", "年配の男性", "おじいさん", "成人女性", "中年の女性", "若い女性", "年配の女性", "おばあさん", "小さな男の子", "小さな女の子", "小学生の男の子", "小学生の女の子", "10代の少年", "10代の少女"]
PITCH = {"男性": ["低めの", "とても低い", "中くらいの高さの", "やや高めの"], "おじいさん": ["低めの", "中くらいの高さの"], "": ["高めの", "とても高い", "中くらいの高さの", "やや低めの"]}
TOUCH = ["澄んだ", "温かみのある", "かすれた", "少し鼻にかかった", "やわらかい", "はっきりした", "こもった", "落ち着いた", "息の混じった"]


def who(rng):
    w = rng.choice(WHO)
    return f"{rng.choice(next(v for k, v in PITCH.items() if k in w))}{w}の声。{rng.choice(TOUCH)}響き。"


def main():
    p = argparse.ArgumentParser()
    p.add_argument("out", type=Path)
    p.add_argument("--code", required=True, help="Irodori-TTS を取ってきたフォルダ")
    p.add_argument("--free", default="Aratako/Irodori-TTS-v5-Small-MF", help="声を決めずに作るモデル。取ってきたフォルダでもよい")
    p.add_argument("--asked", default="Aratako/Irodori-TTS-v5-Small", help="声を言葉で頼むモデル")
    p.add_argument("--count", type=int, default=15000)
    p.add_argument("--start", type=int, default=0)
    p.add_argument("--kinds", nargs="*", default=["wake", "near"])
    p.add_argument("--batch", type=int, default=64)
    p.add_argument("--room", type=float, default=0, help="GPU の空きがこれ(GB)より少ない間は、GPU を明け渡して待つ")
    p.add_argument("--steps", type=int, default=24, help="声を言葉で頼むときの計算の回数")
    a = p.parse_args()
    sys.path.insert(0, a.code)
    import torch
    from irodori_tts.inference_runtime import InferenceRuntime, RuntimeKey, SamplingRequest, download_hf_checkpoint
    for kind in a.kinds:
        (a.out / f"{kind}-ja").mkdir(parents=True, exist_ok=True)
    half = a.count // 2

    def crowded(own=0):
        if not a.room:
            return False
        free = subprocess.run(["nvidia-smi", "-i", "0", "--query-gpu=memory.free", "--format=csv,noheader,nounits"], capture_output=True, text=True, check=True).stdout
        return (int(free) + own / 2 ** 20) / 1024 < a.room      # torch の mem_get_info は、Windows では本当の空きを返さない

    def load(name):
        """ほかのプログラムがGPUを使っていたら、空きが10分続くまで待ってから、モデルを読み込む"""
        quiet = time.time() - 600 if not crowded() else None
        if quiet is None:
            print("GPU の空きを待っています", time.strftime("%H:%M:%S"), flush=True)
        while quiet is None or time.time() - quiet < 600:
            time.sleep(15)
            quiet = None if crowded() else quiet or time.time()
        path = str(Path(name) / "model.safetensors") if Path(name).is_dir() else download_hf_checkpoint(name)
        return InferenceRuntime.from_key(RuntimeKey(checkpoint=path, model_device="cuda", codec_device="cuda", model_precision="bf16"))

    for asked, first, last in ((False, a.start, a.start + half), (True, a.start + half, a.start + a.count)):
        runtime, spent, made = None, 0, 0
        for kind in a.kinds:
            for at in range(first, last, a.batch):
                if runtime and crowded(torch.cuda.memory_reserved()):
                    runtime.unload()
                    runtime = None
                    torch.cuda.empty_cache()
                runtime = runtime or load(a.asked if asked else a.free)
                began, rng, ids = time.time(), random.Random(f"ja{kind}{at}"), range(at, min(at + a.batch, last))
                wanted = [SamplingRequest(text=rng.choice(HOW) + rng.choice(WAKE if kind == "wake" else NEAR), voice_caption=who(rng) if asked else None, seed=rng.randrange(1 << 31),
                                          duration_scale=rng.uniform(.7, 1.4), num_steps=a.steps if asked else None) for _ in ids]
                for i, r in zip(ids, runtime.synthesize_batch(wanted)):
                    save(a.out / f"{kind}-ja" / f"i-{i}.wav", r.audio.detach().float().cpu().reshape(-1).numpy(), r.sample_rate)
                made, spent = made + len(ids), spent + time.time() - began
                if (at - first) // a.batch % 20 == 19:
                    print("頼んだ声" if asked else "決めない声", kind, at, f"1つ {spent / made * 1000:.0f} ミリ秒", flush=True)
        if runtime:
            runtime.unload()
        torch.cuda.empty_cache()


if __name__ == "__main__":
    main()
