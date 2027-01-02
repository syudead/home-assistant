// 自前で学習した「Hey Muse」の検出器。10ミリ秒ごとの特徴40本(-128〜127)を3つずつ受け取り、
// 30ミリ秒ごとに 0〜1 の値を返す。重みは pack.py が train.py の model.f32 から作る。
// 重みは int8(出力ごとの倍率つき)、途中の値は int16 にして掛け、層の間だけ float で持つ。
#pragma once
#include <math.h>
#include <stdbool.h>
#include <stdint.h>
#include <string.h>

#define DETECTOR_LAYERS 6
#define DETECTOR_WIDTH_MAX 128
#define DETECTOR_IN 40
#define DETECTOR_FIRST 5
#define DETECTOR_STRIDE 3
static const uint8_t detector_kernels[DETECTOR_LAYERS] = {5, 9, 9, 13, 13, 17};
#define DETECTOR_LONGEST 17

typedef struct {
    const uint8_t *weights;
    int width;
    int8_t input[DETECTOR_FIRST][DETECTOR_IN];                                  // 新しい順ではなく、古い順
    float past[DETECTOR_LAYERS][DETECTOR_LONGEST][DETECTOR_WIDTH_MAX];          // 輪にして使う
    uint32_t steps;
} detector_t;

// 形: "HMD1"、幅(uint32)、あとは層ごとに 倍率(float×出力)、足す値(float×出力)、重み(int8)。4バイトにそろえる
static inline bool detector_init(detector_t *d, const void *weights, size_t bytes)
{
    uint32_t width;
    if (bytes < 8 || memcmp(weights, "HMD1", 4) != 0) return false;
    memcpy(&width, (const uint8_t *)weights + 4, 4);
    if (width == 0 || width > DETECTOR_WIDTH_MAX || width % 4) return false;
    size_t need = 8 + width * (8 + DETECTOR_IN * DETECTOR_FIRST) + 8 + width;
    for (int i = 0; i < DETECTOR_LAYERS; i++) need += width * (4 + 8 + width) + ((width * detector_kernels[i] + 3) & ~3u);
    if (bytes != need) return false;
    memset(d, 0, sizeof *d);
    d->weights = (const uint8_t *)weights;
    d->width = (int)width;
    memset(d->input, -128, sizeof d->input);
    return true;
}

static inline void detector_reset(detector_t *d)
{
    memset(d->past, 0, sizeof d->past);
    memset(d->input, -128, sizeof d->input);
    d->steps = 0;
}

// x をいちばん大きい値に合わせて int16 にし、倍率を返す
static inline float detector_to16(const float *x, int16_t *q, int n)
{
    float top = 1e-6f;
    for (int i = 0; i < n; i++) { float a = fabsf(x[i]); if (a > top) top = a; }
    const float s = 32000.0f / top;
    for (int i = 0; i < n; i++) q[i] = (int16_t)(x[i] * s);
    return top / 32000.0f;
}

static inline int32_t detector_dot(const int8_t *w, const int16_t *x, int n)
{
    int32_t s = 0;
    for (int i = 0; i < n; i += 4) s += w[i] * x[i] + w[i + 1] * x[i + 1] + w[i + 2] * x[i + 2] + w[i + 3] * x[i + 3];
    return s;
}

// frames: 3つ×40本
static inline float detector_step(detector_t *d, const int8_t frames[DETECTOR_STRIDE][DETECTOR_IN])
{
    const int width = d->width;
    const uint8_t *p = d->weights + 8;
    float x[DETECTOR_WIDTH_MAX], y[DETECTOR_WIDTH_MAX];
    int16_t q[DETECTOR_IN * DETECTOR_FIRST > DETECTOR_WIDTH_MAX ? DETECTOR_IN * DETECTOR_FIRST : DETECTOR_WIDTH_MAX];

    memmove(d->input[0], d->input[DETECTOR_STRIDE], (DETECTOR_FIRST - DETECTOR_STRIDE) * DETECTOR_IN);
    memcpy(d->input[DETECTOR_FIRST - DETECTOR_STRIDE], frames, DETECTOR_STRIDE * DETECTOR_IN);
    for (int t = 0; t < DETECTOR_FIRST; t++)
        for (int i = 0; i < DETECTOR_IN; i++) q[t * DETECTOR_IN + i] = d->input[t][i];
    const float *scale = (const float *)p, *bias = scale + width;
    const int8_t *w = (const int8_t *)(bias + width);
    for (int o = 0; o < width; o++, w += DETECTOR_IN * DETECTOR_FIRST) {
        const float v = (float)detector_dot(w, q, DETECTOR_IN * DETECTOR_FIRST) * scale[o] + bias[o];
        x[o] = v > 0 ? v : 0;
    }
    p = (const uint8_t *)w;
    for (int l = 0; l < DETECTOR_LAYERS; l++) {
        const int k = detector_kernels[l], now = (int)(d->steps % (uint32_t)k);
        memcpy(d->past[l][now], x, (size_t)width * sizeof(float));
        scale = (const float *)p;
        w = (const int8_t *)(scale + width);                                    // [時間][幅]、古い順
        memset(y, 0, sizeof y);
        for (int t = 0; t < k; t++, w += width) {
            const float *h = d->past[l][(now + 1 + t) % k];
            for (int o = 0; o < width; o++) y[o] += (float)w[o] * h[o];
        }
        for (int o = 0; o < width; o++) y[o] *= scale[o];
        p += (size_t)width * 4 + (((size_t)width * (size_t)k + 3) & ~(size_t)3);
        const float step = detector_to16(y, q, width);
        scale = (const float *)p;
        bias = scale + width;
        w = (const int8_t *)(bias + width);
        for (int o = 0; o < width; o++, w += width) {
            const float v = (float)detector_dot(w, q, width) * step * scale[o] + bias[o];
            if (v > 0) x[o] += v;
        }
        p = (const uint8_t *)w;
    }
    d->steps++;
    const float step = detector_to16(x, q, width);
    scale = (const float *)p;
    const float v = (float)detector_dot((const int8_t *)(scale + 2), q, width) * step * scale[0] + scale[1];
    return 1.0f / (1.0f + expf(-v));
}
