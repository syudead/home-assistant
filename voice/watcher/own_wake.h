// 自前で学習した「Hey Muse」の検出器(voice/wakeword)を、SDK の検出器と合わせて使う。
// まちがえる音が互いに違うので、合わせると、誤反応の回数を変えずに気づく割合が上がる。
//   own = 自前の値の直近3つの平均、sdk = SDK の値の直近5つの平均。それぞれ直近5つの中でいちばん大きいものを使い、
//   ロジットの平均が OWN_WAKE_CUT を超えたら反応する。
// 値は、学習に使っていない話し声14時間での誤反応を、前の条件と同じ12回にそろえて決めた(models/D)。
// 12 dB 小さくした本人の声に気づく割合: SDK だけ 48% → 92%
#pragma once
#include <math.h>
#include <stdbool.h>
#include <string.h>

#include "detector.h"

#ifndef OWN_WAKE_CUT
#define OWN_WAKE_CUT -1.555f
#endif
#define OWN_WAKE_PAUSE 67       // 30ミリ秒ずつ。一度気づいたら2秒は待つ
#define OWN_WAKE_WARMUP 20      // 聞き始めの0.6秒は、雑音の見積もりが落ち着かない

typedef struct {
    detector_t detector;
    float own[3], sdk[5];           // 出てきた値
    float own_mean[5], sdk_mean[5]; // 平均したもの
    unsigned steps, pause;
} own_wake_t;

static inline void own_wake_reset(own_wake_t *o)
{
    detector_reset(&o->detector);
    memset(o->own, 0, sizeof o->own);
    memset(o->sdk, 0, sizeof o->sdk);
    memset(o->own_mean, 0, sizeof o->own_mean);
    memset(o->sdk_mean, 0, sizeof o->sdk_mean);
    o->steps = o->pause = 0;
}

static inline float own_wake_keep(float *values, unsigned n, float *means, unsigned step, float value)
{
    float sum = 0, top = 0;
    values[step % n] = value;
    for (unsigned i = 0; i < n; i++) sum += values[i];
    means[step % 5] = sum / (float)n;
    for (unsigned i = 0; i < 5; i++) if (means[i] > top) top = means[i];
    top = top < 1e-3f ? 1e-3f : top > 1 - 1e-4f ? 1 - 1e-4f : top;
    return logf(top / (1 - top));
}

// SDK の検出器が値 sdk を出したら、同じ30ミリ秒の特徴(古い順に3つ)と一緒に渡す。反応するなら true。score は合わせた値(0〜1)
static inline bool own_wake_step(own_wake_t *o, const int8_t frames[DETECTOR_STRIDE][DETECTOR_IN], float sdk, float *score)
{
    const float mix = (own_wake_keep(o->own, 3, o->own_mean, o->steps, detector_step(&o->detector, frames)) +
                       own_wake_keep(o->sdk, 5, o->sdk_mean, o->steps, sdk)) / 2;
    o->steps++;
    *score = 1 / (1 + expf(-mix));
    if (o->pause) {
        o->pause--;
        return false;
    }
    if (o->steps < OWN_WAKE_WARMUP || mix <= OWN_WAKE_CUT) return false;
    o->pause = OWN_WAKE_PAUSE;
    return true;
}
