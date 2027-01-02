/*
 * 「Hey Muse」が、部屋の音よりどれだけ大きく届いたかを測る。反応するかは検出器(own_wake.h)が決める。
 * 部屋の音の大きさは、そのあとの声がいつ始まったか(one_turn.h)を見るのに使う。
 */
#pragma once

#include <math.h>
#include <stdbool.h>
#include <stdlib.h>
#include <string.h>

#define QUIET_WAKE_CHUNKS 200           /* 20 ms ずつ、4秒: 直前の3秒と、呼びかけの1秒 */
#define QUIET_WAKE_CALL 50
#define QUIET_WAKE_PAUSE 100            /* 一度気づいたら2秒は待つ */

typedef struct {
    float score[5];
    float level[QUIET_WAKE_CHUNKS];     /* dBFS */
    unsigned scores, levels, pause;
    float top, rise, room;              /* 反応したときの値。top は直近のいちばん大きいスコア、room は呼びかけの前の部屋の音(dBFS) */
} quiet_wake_t;

static inline void quiet_wake_reset(quiet_wake_t *q)
{
    memset(q, 0, sizeof(*q));
}

static inline void quiet_wake_score(quiet_wake_t *q, float score)
{
    q->score[q->scores++ % 5] = score;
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

/* 20 ms の音ごとに、検出器に渡したあとで呼ぶ。heard は検出器が反応したか。反応するなら true */
static inline bool quiet_wake_step(quiet_wake_t *q, float level_db, bool heard)
{
    q->level[q->levels++ % QUIET_WAKE_CHUNKS] = level_db;
    if (q->pause) {
        q->pause--;
        return false;
    }
    if (!heard) return false;
    bool full = q->levels >= QUIET_WAKE_CHUNKS;     /* 比べる音が4秒分ある */
    q->top = 0;
    for (int i = 0; i < 5; i++) if (q->score[i] > q->top) q->top = q->score[i];
    q->room = -100.0f;
    q->rise = full ? quiet_wake_rise(q) : 0.0f;
    q->pause = QUIET_WAKE_PAUSE;
    return true;
}
