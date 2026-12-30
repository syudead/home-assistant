/* self_update.c の判断だけを分けたもの。端末の外でもテストできる。 */
#pragma once

#include <stdbool.h>
#include <stdint.h>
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

/* 次の早朝までの秒数。時計が合っていなければ、丸1日 */
static inline uint32_t update_wait_s(int64_t now)
{
    if (now < 1767225600) return 86400;     /* 2026年より前 */
    int64_t wait = (UPDATE_HOUR_UTC * 3600 - now % 86400 + 86400) % 86400;
    return (uint32_t)(wait < 3600 ? wait + 86400 : wait);
}
