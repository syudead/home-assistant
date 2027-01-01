/*
 * 離れた所からの「Hey Muse」に気づき、テレビの声では起きない。
 *
 * SDK の検出器は、スコア(連続5つの平均)が 0.22 を超えたら、どんなときも反応する。ここでは、部屋の様子で基準を変える。
 *   静かな部屋: 直前の20秒のほとんどの音より 6 dB 以上大きい声なら、0.08 で反応する。離れると、声のスコアは急に下がる。
 *   テレビなどが鳴っている部屋: 声がそれより大きくなければ、0.30 を超えるまで反応しない。
 * 日本語・英語・韓国語の朗読を、音量と間を変えながら30時間続けて聞かせた誤反応 (FLEURS):
 *   版14(直前の3秒と比べて 0.08、そうでなければ 0.22) 13回 → この決まり 1回。SDK のまま(0.22) も 1回
 */
#pragma once

#include <math.h>
#include <stdbool.h>
#include <stdlib.h>
#include <string.h>

#define QUIET_WAKE_SCORE 0.08f
#define QUIET_WAKE_SURE 0.30f
#define QUIET_WAKE_RISE_DB 6.0f
#define QUIET_WAKE_CALL 50              /* 20 ms ずつ、呼びかけの1秒 */
#define QUIET_WAKE_ROOM 190             /* 0.1秒ずつ、その前の19秒 */
#define QUIET_WAKE_ROOM_LEAST 30        /* 聞き始めは、3秒分あれば比べる */
#define QUIET_WAKE_PAUSE 100            /* 一度気づいたら2秒は待つ */

typedef struct {
    float score[5];
    float level[QUIET_WAKE_CALL];       /* dBFS */
    float room_level[QUIET_WAKE_ROOM];  /* level から押し出された音を、0.1秒ごとに平均したもの */
    float sum;
    unsigned scores, levels, rooms, pause;
    bool fresh;                         /* 新しいスコアが来た */
    float mean, rise, room;             /* 最後に調べたときの値。room は呼びかけの前の部屋の音(dBFS) */
} quiet_wake_t;

/* 通話などで聞いていなかった。部屋の音は覚えておく */
static inline void quiet_wake_reset(quiet_wake_t *q)
{
    memset(q->score, 0, sizeof(q->score));
    q->scores = q->levels = q->pause = 0;
    q->sum = 0;
    q->fresh = false;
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

static inline void quiet_wake_level(quiet_wake_t *q, float db)
{
    float *at = &q->level[q->levels % QUIET_WAKE_CALL];
    if (q->levels >= QUIET_WAKE_CALL) {
        q->sum += *at;
        if (q->levels % 5 == 4) {
            q->room_level[q->rooms++ % QUIET_WAKE_ROOM] = q->sum / 5;
            q->sum = 0;
        }
    }
    *at = db;
    q->levels++;
}

/* この1秒でいちばん大きい0.1秒が、その前の部屋の音(小さいほうから95%のところ)より何 dB 大きいか */
static inline void quiet_wake_compare(quiet_wake_t *q)
{
    unsigned n = q->rooms < QUIET_WAKE_ROOM ? q->rooms : QUIET_WAKE_ROOM;
    q->room = -100.0f;
    q->rise = 0.0f;
    if (n < QUIET_WAKE_ROOM_LEAST || q->levels < QUIET_WAKE_CALL) return;
    float before[QUIET_WAKE_ROOM], loud = -200.0f;
    memcpy(before, q->room_level, n * sizeof(*before));
    qsort(before, n, sizeof(*before), quiet_wake_order);
    for (unsigned i = 0; i + 5 <= QUIET_WAKE_CALL; i++) {
        float sum = 0;
        for (unsigned k = 0; k < 5; k++) sum += q->level[(q->levels + i + k) % QUIET_WAKE_CALL];
        if (sum / 5 > loud) loud = sum / 5;
    }
    q->room = before[n * 19 / 20];
    q->rise = loud - q->room;
}

/* 20 ms の音ごとに、検出器に渡したあとで呼ぶ。反応するなら true。SDK の検出器が反応したかは見ない */
static inline bool quiet_wake_step(quiet_wake_t *q, float level_db)
{
    quiet_wake_level(q, level_db);
    bool fresh = q->fresh;
    q->fresh = false;
    if (q->pause) {
        q->pause--;
        return false;
    }
    if (!fresh || q->scores < 5) return false;
    q->mean = (q->score[0] + q->score[1] + q->score[2] + q->score[3] + q->score[4]) / 5;
    if (q->mean <= QUIET_WAKE_SCORE) return false;
    quiet_wake_compare(q);
    if (q->mean <= QUIET_WAKE_SURE && q->rise < QUIET_WAKE_RISE_DB) return false;
    q->pause = QUIET_WAKE_PAUSE;
    return true;
}
