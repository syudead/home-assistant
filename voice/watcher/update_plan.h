/* self_update.c の判断だけを分けたもの。端末の外でもテストできる。 */
#pragma once

#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define UPDATE_TRIES 3          /* 同じ版を試す回数。起動しない版を、いつまでも入れ直さない */
#define UPDATE_HOUR_UTC 19      /* 日本時間の4時 */

/* 公開中の版 "watcher-12 <ハッシュ>" の番号。読めなければ 0 */
static inline long update_published(const char *text)
{
    static const char NAME[] = "watcher-";
    if (strncmp(text, NAME, sizeof(NAME) - 1)) return 0;
    const char *at = text + sizeof(NAME) - 1;
    char *end;
    if (*at < '1' || *at > '9') return 0;
    long n = strtol(at, &end, 10);
    return *end == ' ' && n < 100000 ? n : 0;
}

/* tried は、前に試した "番号:回数"。next に、今回試すことを記録する値を入れる */
static inline bool update_wanted(long published, const char *running, const char *tried, long *next_tries)
{
    if (published <= strtol(running, NULL, 10)) return false;   /* 版は "番号.0.0" */
    char *end;
    long version = strtol(tried, &end, 10);
    long tries = version == published && *end == ':' ? strtol(end + 1, NULL, 10) : 0;
    *next_tries = tries + 1;
    return tries < UPDATE_TRIES;
}

/* HTTP の Date "Wed, 30 Dec 2026 17:00:44 GMT" の時刻(UTC の秒)。読めなければ 0 */
static inline int64_t update_http_time(const char *text)
{
    static const char MONTHS[] = "JanFebMarAprMayJunJulAugSepOctNovDec";
    char month[4];
    int d, y, h, m, s;
    if (sscanf(text, "%*3s, %d %3s %d %d:%d:%d", &d, month, &y, &h, &m, &s) != 6 || strlen(month) != 3) return 0;
    const char *at = strstr(MONTHS, month);
    if (!at || (at - MONTHS) % 3 || y < 2026 || y > 2199) return 0;
    int mon = (int)(at - MONTHS) / 3 + 1;
    int64_t years = mon <= 2 ? y - 1 : y;       /* 3月始まりの年で数える */
    int64_t days = years * 365 + years / 4 - years / 100 + years / 400 + (153 * (mon + (mon > 2 ? -3 : 9)) + 2) / 5 + d - 1 - 719468;
    return days * 86400 + h * 3600 + m * 60 + s;
}

/* 次の早朝までの秒数。時計が合っていなければ、丸1日 */
static inline uint32_t update_wait_s(int64_t now)
{
    if (now < 1767225600) return 86400;     /* 2026年より前 */
    int64_t wait = (UPDATE_HOUR_UTC * 3600 - now % 86400 + 86400) % 86400;
    return (uint32_t)(wait < 3600 ? wait + 86400 : wait);
}
