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
#include "esp_crt_bundle.h"
#include "esp_heap_caps.h"
#include "esp_http_client.h"
#include "esp_log.h"
#include "esp_netif.h"
#include "esp_timer.h"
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
float muse_wakeword_wake_score(void), muse_wakeword_heard_db(void), muse_wakeword_room_db(void);    /* muse_wakeword_glue.h */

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
    snprintf(line, sizeof(line), "%s %us frames %u dry %u held %ums mic %ums rssi %d ps %d wake %.2f %.0f/%.0fdB%s", at, c.seconds, c.frames,
             c.dry, c.held_ms, c.mic_ms, c.rssi, c.ps, muse_wakeword_wake_score(), muse_wakeword_heard_db(),
             muse_wakeword_room_db(), net);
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

/* 「>bench.dl」: 通話せずに、下りの速さだけを測る。自分のファームウェアを1MBまで読み、捨てる */
#define DOWNLOAD "https://github.com/syudead/home-assistant/releases/download/watcher-9/watcher.bin"
#define DOWNLOAD_MAX (1024 * 1024)
#define DOWNLOAD_S 30

static void download_task(void *arg)
{
    (void)arg;
    char per_s[DOWNLOAD_S * 5 + 1] = "";
    char *buf = heap_caps_malloc(4096, MALLOC_CAP_SPIRAM);
    esp_http_client_config_t config = { .url = DOWNLOAD, .crt_bundle_attach = esp_crt_bundle_attach,
                                        .timeout_ms = 10000, .buffer_size = 4096, .buffer_size_tx = 2048 };
    esp_http_client_handle_t client = buf ? esp_http_client_init(&config) : NULL;
    int status = 0, total = 0;
    int64_t start = 0, last = 0, longest = 0;
    for (int hop = 0; client && hop < 4; hop++) {
        if (esp_http_client_open(client, 0) != ESP_OK) break;
        esp_http_client_fetch_headers(client);
        status = esp_http_client_get_status_code(client);
        if (status / 100 != 3) break;
        esp_http_client_set_redirection(client);
        esp_http_client_close(client);
    }
    if (status == 200) {
        start = last = esp_timer_get_time();
        int second = 0, in_second = 0;
        while (total < DOWNLOAD_MAX && second < DOWNLOAD_S && !muse_voice_call_busy()) {
            int n = esp_http_client_read(client, buf, 4096);
            int64_t now = esp_timer_get_time();
            if (n <= 0) break;
            if (now - last > longest) longest = now - last;
            last = now;
            total += n;
            for (; second < DOWNLOAD_S && now - start >= (second + 1) * 1000000LL; second++) {
                snprintf(per_s + strlen(per_s), sizeof(per_s) - strlen(per_s), " %d", in_second / 1024);
                in_second = 0;
            }
            in_second += n;
        }
    }
    wifi_ap_record_t ap = { 0 };
    int8_t tx = 0;
    esp_wifi_sta_get_ap_info(&ap);
    esp_wifi_get_max_tx_power(&tx);
    printf("@bench dl %d: %d KB in %d ms, longest wait %d ms, rssi %d tx %d; KB each second:%s\n", status, total / 1024,
           (int)((last - start) / 1000), (int)(longest / 1000), ap.rssi, tx, per_s);
    fflush(stdout);
    if (client) esp_http_client_cleanup(client);
    free(buf);
    atomic_flag_clear(&s_working);
    helper_task_delete(NULL);
}

void link_record_download(void)
{
    if (atomic_flag_test_and_set(&s_working)) return;
    if (helper_task_create(download_task, "link_dl", 8192, NULL, 2, NULL) != pdPASS) atomic_flag_clear(&s_working);
}
