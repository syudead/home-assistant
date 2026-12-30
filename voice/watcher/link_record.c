/*
 * 通話ごとの通信の具合を、端末に残す。USB がなくても、Muse の device.health から読める。
 *
 * 残すのは数字だけで、話した内容や接続先は残さない。通話が終わった3秒後に、ルーターと 1.1.1.1 へ
 * 同時に3秒間 ping を送り、Wi-Fi の区間とその先のどちらが悪いかを分ける。通話がなければ何も送らない。
 */
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#include "cJSON.h"
#include "config_store.h"
#include "esp_heap_caps.h"
#include "esp_log.h"
#include "esp_netif.h"
#include "esp_wifi.h"
#include "freertos/FreeRTOS.h"
#include "freertos/semphr.h"
#include "helper_task.h"
#include "lwip/ip_addr.h"
#include "ping/ping_sock.h"

#define KEEP 8              /* 残す通話の数 */
#define LINE 280
#define KEY "link_rec"
#define PINGS 30

bool muse_voice_call_busy(void);    /* muse_voice_call_priv.h */

static const char *TAG = "link_record";

typedef struct {
    uint16_t ms[PINGS];
    int got, lost;
    SemaphoreHandle_t done;
} ping_t;

typedef struct {
    unsigned seconds, frames, dry, held_ms, mic_ms;
    int rssi, ps;
    long long wall_ms;
} call_t;

static atomic_flag s_working = ATOMIC_FLAG_INIT;     /* 記録の作業は、同時に1つ */

static void on_ok(esp_ping_handle_t h, void *arg)
{
    ping_t *p = arg;
    uint32_t ms = 0;
    esp_ping_get_profile(h, ESP_PING_PROF_TIMEGAP, &ms, sizeof(ms));
    if (p->got < PINGS) p->ms[p->got++] = ms;
}

static void on_lost(esp_ping_handle_t h, void *arg)
{
    (void)h;
    ((ping_t *)arg)->lost++;
}

static void on_end(esp_ping_handle_t h, void *arg)
{
    (void)h;
    xSemaphoreGive(((ping_t *)arg)->done);
}

static int order(const void *a, const void *b)
{
    return *(const uint16_t *)a - *(const uint16_t *)b;
}

/* "router 30/30 4/9/20ms": 届いた数と、往復時間の中央値、95%点、最大 */
static void measure(char *out, size_t cap)
{
    static const char *const NAME[2] = { "router", "internet" };
    esp_netif_ip_info_t ip = { 0 };
    esp_netif_t *sta = esp_netif_get_handle_from_ifkey("WIFI_STA_DEF");
    ping_t *p = heap_caps_calloc(2, sizeof(*p), MALLOC_CAP_SPIRAM);
    esp_ping_handle_t h[2] = { NULL, NULL };
    out[0] = '\0';
    if (p && sta && esp_netif_get_ip_info(sta, &ip) == ESP_OK && ip.gw.addr) {
        const uint32_t to[2] = { ip.gw.addr, ESP_IP4TOADDR(1, 1, 1, 1) };
        for (int i = 0; i < 2; i++) {
            esp_ping_config_t cfg = ESP_PING_DEFAULT_CONFIG();
            cfg.count = PINGS;
            cfg.interval_ms = 100;
            cfg.data_size = 1000;
            ip_addr_set_ip4_u32(&cfg.target_addr, to[i]);
            esp_ping_callbacks_t cb = { .cb_args = &p[i], .on_ping_success = on_ok, .on_ping_timeout = on_lost,
                                        .on_ping_end = on_end };
            p[i].done = xSemaphoreCreateBinary();
            if (!p[i].done || esp_ping_new_session(&cfg, &cb, &h[i]) != ESP_OK) h[i] = NULL;
            else esp_ping_start(h[i]);
        }
        size_t n = 0;
        for (int i = 0; i < 2; i++) {
            if (!h[i]) continue;
            xSemaphoreTake(p[i].done, portMAX_DELAY);   /* 1回の待ちは1秒までなので、必ず終わる */
            esp_ping_delete_session(h[i]);
            int got = p[i].got;
            qsort(p[i].ms, got, sizeof(p[i].ms[0]), order);
            if (n < cap) {
                n += snprintf(out + n, cap - n, "; %s %d/%d %d/%d/%dms", NAME[i], got, got + p[i].lost,
                              got ? p[i].ms[got / 2] : -1, got ? p[i].ms[got * 95 / 100] : -1,
                              got ? p[i].ms[got - 1] : -1);
            }
        }
    }
    for (int i = 0; p && i < 2; i++) {
        if (p[i].done) vSemaphoreDelete(p[i].done);
    }
    free(p);
}

static void add_line(const char *line)
{
    const size_t cap = KEEP * LINE;
    char *all = heap_caps_calloc(1, cap + LINE, MALLOC_CAP_SPIRAM);
    if (!all) return;
    if (!config_get_str(KEY, all, cap)) all[0] = '\0';
    int lines = 0;
    for (const char *c = all; *c; c++) lines += *c == '\n';
    char *from = all;
    for (; lines >= KEEP; lines--) from = strchr(from, '\n') + 1;
    strcat(all, line);      /* どちらも LINE までなので収まる */
    strcat(all, "\n");
    config_set_str(KEY, from);
    free(all);
}

static void record_task(void *arg)
{
    call_t c = *(call_t *)arg;
    free(arg);
    char line[LINE], net[110] = "", at[20];
    vTaskDelay(pdMS_TO_TICKS(3000));
    if (!muse_voice_call_busy()) measure(net, sizeof(net));     /* 続けて話していれば、邪魔をしない */
    time_t now = c.wall_ms / 1000 + 3;
    struct tm tm;
    gmtime_r(&now, &tm);
    strftime(at, sizeof(at), "%m-%dT%H:%MZ", &tm);
    snprintf(line, sizeof(line), "%s %us frames %u dry %u held %ums mic %ums rssi %d ps %d%s", at, c.seconds, c.frames,
             c.dry, c.held_ms, c.mic_ms, c.rssi, c.ps, net);
    ESP_LOGI(TAG, "%s", line);
    add_line(line);
    atomic_flag_clear(&s_working);
    helper_task_delete(NULL);
}

/* 通話の終わりに、通話の処理から呼ばれる(muse_voice_call.cpp) */
void link_record_call(unsigned seconds, unsigned frames, unsigned dry, unsigned held_ms, unsigned mic_ms,
                      long long wall_ms)
{
    if (atomic_flag_test_and_set(&s_working)) return;       /* 前の通話の分がまだ終わっていない */
    call_t *c = malloc(sizeof(*c));
    wifi_ap_record_t ap = { 0 };
    wifi_ps_type_t ps = WIFI_PS_NONE;
    esp_wifi_sta_get_ap_info(&ap);
    esp_wifi_get_ps(&ps);
    if (c) *c = (call_t){ seconds, frames, dry, held_ms, mic_ms, ap.rssi, ps, wall_ms };
    if (!c || helper_task_create(record_task, "link_record", 4096, c, 2, NULL) != pdPASS) {
        free(c);
        atomic_flag_clear(&s_working);
    }
}

/* device.health に、通話ごとの1行を足す */
void link_record_add_json(cJSON *health)
{
    const size_t cap = KEEP * LINE;
    char *all = heap_caps_calloc(1, cap, MALLOC_CAP_SPIRAM);
    if (!all) return;
    cJSON *list = cJSON_AddArrayToObject(health, "voice_calls");
    if (list && config_get_str(KEY, all, cap)) {
        char *rest = NULL;
        for (char *l = strtok_r(all, "\n", &rest); l; l = strtok_r(NULL, "\n", &rest)) {
            cJSON_AddItemToArray(list, cJSON_CreateString(l));
        }
    }
    free(all);
}
