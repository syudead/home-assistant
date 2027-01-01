/*
 * 離れた所からの「Hey Muse」に気づく。
 *
 * SDK の検出器は、スコア(連続5つの平均)が 0.22 を超えたときだけ反応する。英語の合成音声に合わせた値で、
 * 実機で録った声では、少し離れて声が 8 dB 小さくなるだけで半分を聞き逃す。
 * ここでは 0.08 を超えたら反応する。ただし、直前の3秒より 6 dB 以上大きい声に限る。
 * テレビの声は大きさが続いているので、これで誤反応を抑える。
 *   録った声: 8 dB 小さくて 52 → 82%、10 dB 小さくて 39 → 69% (voice/tests/wake_far.js)
 *   日本語・英語・韓国語の朗読を30時間続けて聞かせた誤反応: 1回 → 13回 (FLEURS)
 * 誤反応しても、そのあと誰かが話すまで音は送らない (one_turn.h)。反応を厳しくして減らすと、呼んでも気づかなくなる。
 */
#pragma once

#include <math.h>
#include <stdbool.h>
#include <stdlib.h>
#include <string.h>

#define QUIET_WAKE_SCORE 0.08f
#define QUIET_WAKE_RISE_DB 6.0f
#define QUIET_WAKE_CHUNKS 200           /* 20 ms ずつ、4秒: 直前の3秒と、呼びかけの1秒 */
#define QUIET_WAKE_CALL 50
#define QUIET_WAKE_PAUSE 100            /* 一度気づいたら2秒は待つ */

typedef struct {
    float score[5];
    float level[QUIET_WAKE_CHUNKS];     /* dBFS */
    unsigned scores, levels, pause;
    bool fresh;                         /* 新しいスコアが来た */
    float mean, rise, room;             /* 反応したときの値。room は呼びかけの前の部屋の音(dBFS) */
} quiet_wake_t;

static inline void quiet_wake_reset(quiet_wake_t *q)
{
    memset(q, 0, sizeof(*q));
}

static inline void quiet_wake_score(quiet_wake_t *q, float score)
{
    q->score[q->scores++ % 5] = score;
    q->fresh = true;
}

static inline int quiet_wake_order(const void *a, const void *b)
{
    float x = *(const float *)a, y = *(const float *)b;
    return x < y ? -1 : x > y;
}

/* いちばん大きい0.1秒が、その前の3秒(小さいほうから8割のところ)より何 dB 大きいか */
static inline float quiet_wake_rise(quiet_wake_t *q)
{
    float before[QUIET_WAKE_CHUNKS - QUIET_WAKE_CALL], loud = -200.0f;
    for (unsigned i = 0; i < QUIET_WAKE_CHUNKS - QUIET_WAKE_CALL; i++) {
        before[i] = q->level[(q->levels + i) % QUIET_WAKE_CHUNKS];
    }
    for (unsigned i = QUIET_WAKE_CHUNKS - QUIET_WAKE_CALL; i + 5 <= QUIET_WAKE_CHUNKS; i++) {
        float sum = 0;
        for (unsigned k = 0; k < 5; k++) sum += q->level[(q->levels + i + k) % QUIET_WAKE_CHUNKS];
        if (sum / 5 > loud) loud = sum / 5;
    }
    qsort(before, QUIET_WAKE_CHUNKS - QUIET_WAKE_CALL, sizeof(*before), quiet_wake_order);
    q->room = before[(QUIET_WAKE_CHUNKS - QUIET_WAKE_CALL) * 4 / 5];
    return loud - q->room;
}

/* 20 ms の音ごとに、検出器に渡したあとで呼ぶ。heard は SDK の検出器が反応したか。反応するなら true */
static inline bool quiet_wake_step(quiet_wake_t *q, float level_db, bool heard)
{
    q->level[q->levels++ % QUIET_WAKE_CHUNKS] = level_db;
    bool fresh = q->fresh;
    q->fresh = false;
    if (q->pause) {
        q->pause--;
        return false;
    }
    bool full = q->levels >= QUIET_WAKE_CHUNKS;     /* 比べる音が4秒分ある */
    if (!heard && (!fresh || q->scores < 5 || !full)) return false;
    q->mean = (q->score[0] + q->score[1] + q->score[2] + q->score[3] + q->score[4]) / 5;
    if (!heard && q->mean <= QUIET_WAKE_SCORE) return false;
    q->room = -100.0f;
    q->rise = full ? quiet_wake_rise(q) : 0.0f;
    if (!heard && q->rise < QUIET_WAKE_RISE_DB) return false;
    q->pause = QUIET_WAKE_PAUSE;
    return true;
}
