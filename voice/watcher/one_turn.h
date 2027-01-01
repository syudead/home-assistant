/*
 * 1回呼んだら、1つの用件で通話を終える。
 *
 * SDK の通話は、返事のあともマイクを開けたまま、45秒静かになるのを待つ。話の終わりを決めるのは Muse の側で、
 * 端末からは変えられない。そのため、テレビの音が続く部屋では、それを話しかけられたと受け取って終わらない。
 * ここでは、端末がマイクを閉じる時と、通話を切る時を決める。閉じている間は無音を送るので、Muse の側も話の終わりと分かる。
 *
 *   聞く: 何か言われるまでは、音を Muse に送らない。物音や無音だけを送ると、Muse はそれを「Help.」などと
 *         聞き取り、話しかけられたことにしてしまう。「Hey Muse」の音も送らない。
 *         呼んだ人の声くらいの音が 1.2 秒とぎれるか、10 秒たったら閉じる。何も言われなければ 6 秒で切る。
 *   待つ: 返事と、頼まれた操作が終わるまで待つ。
 *   終える: 返事が終われば切る。聞き返されたときだけ、もう一度聞く。
 *
 * 時刻はマイクロ秒。端末の外でもテストできるように、ほかのものに頼らない。
 */
#pragma once

#include <stdbool.h>
#include <stdint.h>
#include <string.h>

#define ONE_TURN_S 1000000LL
#define ONE_TURN_BELOW_DB 10.0f                 /* 呼んだ人の声より、これだけ小さい音は聞かない */
#define ONE_TURN_FLOOR_DB (-55.0f)              /* これより小さい音は、誰の声でもない */
#define ONE_TURN_ROOM_DB 5.0f                   /* 部屋の音より、これだけ大きくなければ声とみなさない */
#define ONE_TURN_TAIL_OF_WAKE (35 * ONE_TURN_S / 100)   /* 気づいたあとも「Hey Muse」の終わりが残っている */
#define ONE_TURN_SPOKE 18                       /* 20ms の音がこれだけ続けば、何か言った。物音や一言の「hey」は数えない */
#define ONE_TURN_ANSWERED_SPOKE 10              /* 聞き返しには「はい」だけでもよい */
#define ONE_TURN_BREAK (6 * ONE_TURN_S / 10)    /* これだけあいたら、別の音 */
#define ONE_TURN_PAUSE (12 * ONE_TURN_S / 10)
#define ONE_TURN_HEARD_PAUSE (3 * ONE_TURN_S / 10)   /* Muse が聞き取った文を返したあと */
#define ONE_TURN_LISTEN (10 * ONE_TURN_S)
#define ONE_TURN_NOBODY (6 * ONE_TURN_S)
#define ONE_TURN_ASKED_LISTEN (6 * ONE_TURN_S)      /* 聞き返しへの答えは短い */
#define ONE_TURN_ANSWER (12 * ONE_TURN_S)
#define ONE_TURN_WORK (60 * ONE_TURN_S)
#define ONE_TURN_AFTER (ONE_TURN_S / 2)              /* 返事のあと、続きの返事が来ないか */
#define ONE_TURN_TAIL_MS 1500       /* 返事の音のあとに、これだけ無音が届けば、残りの音はない */
#define ONE_TURN_TAIL_ASKED_MS 300  /* 聞き返されたときは、早く聞き始める */
#define ONE_TURN_STALL_MS 6000      /* 何も届かなくなったときは、これだけ待つ */
#define ONE_TURN_UNFINISHED (15 * ONE_TURN_S)   /* Muse がまだ話すつもりなら、間があいてもこれだけ待つ */
#define ONE_TURN_AFTER_PROMISE (15 * ONE_TURN_S)     /* 「確認しますね」のあと、結果が来るまで */
#define ONE_TURN_WHOLE (120 * ONE_TURN_S)

typedef enum { ONE_TURN_LISTENING, ONE_TURN_WAITING, ONE_TURN_ANSWERED } one_turn_phase_t;

typedef struct {
    one_turn_phase_t phase;
    float caller_db, level;     /* 呼んだ人の声の大きさ、いまの音の大きさ(約100msでならす) */
    float voice_db;             /* これより大きければ、呼んだ人の声 */
    int64_t woke_at;            /* 「Hey Muse」に気づいた時刻 */
    bool past_wake, mistaken;   /* 「Hey Muse」を言い終えた。Muse が、呼びかけか雑音だけを聞き取った */
    int still;
    bool known, spoke, answering, asked, logged_shut;
    int loud;
    int64_t start, since, spoke_at, loud_at, live_at, sounded_at;
    char said[96];              /* 返事の終わりのほう */
    const char *why, *shut_why; /* 切った理由と、マイクを閉じた理由(記録用) */
} one_turn_t;

typedef struct {
    int64_t now;
    float db;                   /* マイクの 20ms の大きさ。読めなければ -100 */
    bool live;                  /* 通話がつながっている */
    bool can_hear;              /* 返事を鳴らしている間などは、マイクが閉じている */
    bool answering, working;    /* 返事の最中、頼まれたことの最中 */
    bool finished;              /* Muse は、返事を送り終えたと言っている */
    uint32_t tail_ms, stall_ms; /* 最後の音のあとに届いた無音の長さと、最後に何か届いてからの時間 */
} one_turn_in_t;

/* 呼んだ人の声より 10 dB 小さいところ。離れた声ではそこが部屋の音に埋もれるので、部屋の音より大きくする */
static inline void one_turn_level(one_turn_t *t, float room_db)
{
    t->voice_db = t->caller_db - ONE_TURN_BELOW_DB;
    float room = room_db + ONE_TURN_ROOM_DB, most = t->caller_db - 4;
    if (room > most) room = most;
    if (room > t->voice_db) t->voice_db = room;
}

/* caller_db: 「Hey Muse」の声の大きさ。room_db: その前の部屋の音。分からなければ -100 */
static inline void one_turn_start(one_turn_t *t, int64_t now, float caller_db, float room_db)
{
    memset(t, 0, sizeof(*t));
    t->start = t->since = now;
    t->known = caller_db > ONE_TURN_FLOOR_DB;
    t->caller_db = t->known ? caller_db : ONE_TURN_FLOOR_DB + ONE_TURN_BELOW_DB;
    t->level = t->known ? caller_db : -100;     /* いま「Hey Muse」を言っている。小さい音から始めると、言い終えたと取り違える */
    t->woke_at = now - ONE_TURN_S;
    one_turn_level(t, room_db);
    t->why = t->shut_why = "answered first";
}

static inline void one_turn_listen(one_turn_t *t, int64_t now)
{
    t->phase = ONE_TURN_LISTENING;
    t->since = now;
    t->spoke = false;
    t->loud = 0;
    t->loud_at = t->spoke_at = 0;
}

static inline void one_turn_close(one_turn_t *t, int64_t now, const char *why)
{
    t->phase = ONE_TURN_WAITING;
    t->since = now;
    t->shut_why = why;
}

/* マイクの音の大きさ。呼びかけの直後にためた分は、時刻をさかのぼって渡す */
static inline void one_turn_sound(one_turn_t *t, int64_t at, float db)
{
    static float const RISE = 0.5f, FALL = 0.2f;
    t->level += (db - t->level) * (db > t->level ? RISE : FALL);
    if (t->phase != ONE_TURN_LISTENING) return;
    if (!t->past_wake) {
        t->still = t->level < t->voice_db ? t->still + 1 : 0;
        if (t->still < 3 && at < t->woke_at + ONE_TURN_TAIL_OF_WAKE) return;
        t->past_wake = true;
    }
    if (t->level > t->caller_db && !t->known) {
        t->caller_db = t->level;
        t->voice_db = t->caller_db - ONE_TURN_BELOW_DB;
    }
    if (t->level < t->voice_db) return;
    if (!t->spoke && t->loud && at - t->loud_at > ONE_TURN_BREAK) t->loud = 0;
    t->loud_at = at;
    if (++t->loud == 1) t->spoke_at = at;
    if (t->loud >= (t->asked ? ONE_TURN_ANSWERED_SPOKE : ONE_TURN_SPOKE)) t->spoke = true;
}

static inline void one_turn_said(one_turn_t *t, const char *text)
{
    size_t have = strlen(t->said), n = strlen(text), cap = sizeof(t->said) - 1;
    if (n > cap) text += n - cap, n = cap;
    if (have + n > cap) {
        memmove(t->said, t->said + have + n - cap, cap - n);
        have = cap - n;
    }
    memcpy(t->said + have, text, n);
    t->said[have + n] = '\0';
}

static inline bool one_turn_ends(const char *text, size_t n, const char *const *ends)
{
    for (; *ends; ends++) {
        size_t e = strlen(*ends);
        if (n >= e && !memcmp(text + n - e, *ends, e)) return true;
    }
    return false;
}

/* 文の終わりの句点と空白を除いた長さ */
static inline size_t one_turn_trim(const char *text)
{
    static const char *const MARKS[] = { " ", "\n", "。", ".", "!", "！", "」", "\"", "♪", "…", NULL };
    size_t n = strlen(text);
    for (size_t was = 0; was != n;) {
        was = n;
        for (const char *const *m = MARKS; *m; m++) {
            size_t e = strlen(*m);
            if (n >= e && !memcmp(text + n - e, *m, e)) n -= e;
        }
    }
    return n;
}

static inline bool one_turn_asks(const char *text)
{
    static const char *const ENDS[] = { "?", "？", "ですか", "ますか", "ませんか", "でしょうか", "ましょうか",
                                        "教えてください", "選んでください", "言ってください", "話してください", NULL };
    return one_turn_ends(text, one_turn_trim(text), ENDS);
}

static inline bool one_turn_promises(const char *text)
{
    static const char *const ENDS[] = { "待ちください", "待ってください", "待ってね", "待って", "ますね", "みます",
                                        "確認します", "調べます", "確認中です", NULL };
    return one_turn_ends(text, one_turn_trim(text), ENDS);
}

/* 言いかけの文か。「えーと」や「リビングの」のあとは、続きを待つ */
static inline bool one_turn_unfinished(const char *text)
{
    static const char *const ENDS[] = { "、", ",", "を", "は", "が", "の", "に", "と", "で", "も", "から", "まで", "けど", NULL };
    size_t n = one_turn_trim(text);
    return n < 15 || one_turn_ends(text, n, ENDS);      /* 日本語で5文字 */
}

/* 呼びかけか、雑音の聞き違いだけの文か */
static inline bool one_turn_nothing(const char *text)
{
    static const char *const ALL[] = { "", "hey", "help", "muse", "heymuse", "hey,muse", "ヘイ", "ミューズ", "ヘイミューズ",
                                       "ヘイ、ミューズ", NULL };
    char low[32];
    size_t n = one_turn_trim(text), k = 0;
    for (size_t i = 0; i < n; i++) {
        if (text[i] == ' ') continue;
        if (k + 1 >= sizeof(low)) return false;
        low[k++] = text[i] >= 'A' && text[i] <= 'Z' ? text[i] + 32 : text[i];
    }
    low[k] = '\0';
    for (const char *const *a = ALL; *a; a++) if (!strcmp(low, *a)) return true;
    return false;
}

/* Muse が、聞き取った文を返した。Muse はもう答え始めるので、テレビの音が続いていても閉じる */
static inline void one_turn_heard(one_turn_t *t, int64_t now, const char *text)
{
    if (one_turn_nothing(text)) t->mistaken = true;
    if (t->phase != ONE_TURN_LISTENING) return;
    if (!t->loud) t->spoke_at = now;
    t->spoke = true;
    if (now - t->loud_at >= ONE_TURN_HEARD_PAUSE || !one_turn_unfinished(text)) one_turn_close(t, now, "heard");
}

/* 20ms ごとに呼ぶ。true なら通話を切る */
static inline bool one_turn_step(one_turn_t *t, const one_turn_in_t *in)
{
    int64_t now = in->now;
    if (in->live && !t->live_at) t->live_at = now;
    if (t->mistaken) {
        t->why = "heard no request";
        return true;
    }
    /* 「返事は終わり」の知らせは、遅れている音を追い越して届くことがある */
    uint32_t tail = one_turn_asks(t->said) ? ONE_TURN_TAIL_ASKED_MS : ONE_TURN_TAIL_MS;
    if (in->answering) t->sounded_at = now;
    bool more = in->finished ? in->tail_ms < tail && in->stall_ms < ONE_TURN_STALL_MS
                             : now - t->sounded_at < ONE_TURN_UNFINISHED;
    bool answering = in->answering || (t->answering && more);
    bool over = !answering && t->answering;
    t->answering = answering;
    if (answering) {
        t->phase = ONE_TURN_WAITING;
        t->since = now;
        return false;       /* 話している途中では切らない */
    }
    if (over) {
        t->phase = ONE_TURN_ANSWERED;
        t->since = now;
        if (!in->working && one_turn_asks(t->said)) {
            one_turn_listen(t, now);
            t->asked = true;
            t->said[0] = '\0';
        }
    }
    if (now - t->start >= ONE_TURN_WHOLE) {
        t->why = "too long";
        return true;
    }
    switch (t->phase) {
    case ONE_TURN_LISTENING: {
        if (in->can_hear) one_turn_sound(t, now, in->db);
        if (t->spoke) {
            if (now - t->loud_at >= ONE_TURN_PAUSE) one_turn_close(t, now, "pause");
            else if (now - t->spoke_at >= (t->asked ? ONE_TURN_ASKED_LISTEN : ONE_TURN_LISTEN)) one_turn_close(t, now, "limit");
            return false;
        }
        /* つながる前に黙って待っていた人のために、つながってから数える */
        int64_t from = t->live_at > t->since ? t->live_at : t->since;
        t->why = "nobody spoke";
        return in->live && now - from >= ONE_TURN_NOBODY;
    }
    case ONE_TURN_WAITING:
        if (!in->live) t->since = now;
        t->why = in->working ? "work too long" : "no answer";
        return now - t->since >= (in->working ? ONE_TURN_WORK : ONE_TURN_ANSWER);
    default:
        if (in->working) {          /* 操作の結果を待つ。長さは通話全体の上限で決まる */
            t->since = now;
            return false;
        }
        t->why = "answered";
        return now - t->since >= (one_turn_promises(t->said) ? ONE_TURN_AFTER_PROMISE : ONE_TURN_AFTER);
    }
}

static inline bool one_turn_open(const one_turn_t *t)
{
    return t->phase == ONE_TURN_LISTENING;
}

/* まだ何も言われていない。マイクの音は、ためておいて送らない */
static inline bool one_turn_holds(const one_turn_t *t)
{
    return one_turn_open(t) && !t->spoke;
}
