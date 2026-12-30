/*
 * GitHub に新しい版が出ていたら、Wi-Fi で更新する。
 *
 * 見に行くのは、起動して Muse につながったあとと、毎日の早朝だけ。読むのは main の release.txt の1行で、
 * 新しい版があるときだけ、SDK の更新の仕組み(ota.h)に渡す。SDK は、再起動してほかの処理を始める前に
 * もう一方の領域へ書き、署名とハッシュを確かめてから切り替える。新しい版が Muse につながらなければ、
 * 元の版に戻す。
 */
#include <stdio.h>
#include <strings.h>
#include <time.h>

#include "app.h"
#include "config_store.h"
#include "esp_app_desc.h"
#include "esp_crt_bundle.h"
#include "esp_http_client.h"
#include "esp_log.h"
#include "helper_task.h"
#include "noise_control.h"
#include "update_plan.h"

#define PUBLISHED "https://raw.githubusercontent.com/syudead/home-assistant/main/voice/watcher/release.txt"
#define IMAGE "https://github.com/syudead/home-assistant/releases/download/watcher-%ld/watcher.bin"
#define TRIED_KEY "upd_tried"

static const char *TAG = "self_update";

bool muse_voice_call_busy(void);    /* muse_voice_call_priv.h */

static int64_t s_now;       /* 直前に読みに行った時刻。端末の時計は、合っていないことがある */

static esp_err_t on_http(esp_http_client_event_t *ev)
{
    if (ev->event_id == HTTP_EVENT_ON_HEADER && !strcasecmp(ev->header_key, "Date")) s_now = update_http_time(ev->header_value);
    return ESP_OK;
}

static long published_version(void)
{
    char text[128] = "";
    esp_http_client_config_t config = { .url = PUBLISHED, .crt_bundle_attach = esp_crt_bundle_attach, .timeout_ms = 15000,
                                        .event_handler = on_http };
    esp_http_client_handle_t client = esp_http_client_init(&config);
    if (!client) return 0;
    esp_err_t err = esp_http_client_open(client, 0);
    if (err == ESP_OK) {
        esp_http_client_fetch_headers(client);
        int got = esp_http_client_read_response(client, text, sizeof(text) - 1);
        text[got > 0 && esp_http_client_get_status_code(client) == 200 ? got : 0] = '\0';
    }
    esp_http_client_cleanup(client);
    long version = update_published(text);
    if (!version) ESP_LOGW(TAG, "couldn't read the published version (%s)", esp_err_to_name(err));
    return version;
}

static void on_result(const ota_event_t *ev, void *user)
{
    (void)user;
    ESP_LOGI(TAG, "update: result %d (%s)", (int)ev->result, ev->detail ? ev->detail : "");
}

static void check(void)
{
    const char *running = esp_app_get_description()->version;
    long version = published_version(), tries;
    if (!version) return;
    char tried[24] = "", url[128];
    config_get_str(TRIED_KEY, tried, sizeof(tried));
    if (!update_wanted(version, running, tried, &tries)) {
        ESP_LOGI(TAG, "no update: running %s, published %ld, tried %s", running, version, tried[0] ? tried : "-");
        return;
    }
    while (muse_voice_call_busy()) vTaskDelay(pdMS_TO_TICKS(10000));
    snprintf(tried, sizeof(tried), "%ld:%ld", version, tries);
    if (!config_set_str(TRIED_KEY, tried)) return;      /* 回数を残せなければ、繰り返すおそれがある */
    ESP_LOGI(TAG, "updating %s to %ld (try %ld)", running, version, tries);
    snprintf(url, sizeof(url), IMAGE, version);
    if (!app_start_remote_ota(url, false, on_result, NULL)) ESP_LOGW(TAG, "busy: trying again tomorrow");
}

static void update_task(void *arg)
{
    (void)arg;
    for (;;) {
        while (!noise_ctrl_is_connected()) vTaskDelay(pdMS_TO_TICKS(10000));
        vTaskDelay(pdMS_TO_TICKS(60000));
        check();
        vTaskDelay(pdMS_TO_TICKS(1000) * update_wait_s(s_now ? s_now : time(NULL)));
    }
}

void self_update_start(void)
{
    if (helper_task_create(update_task, "self_update", 8192, NULL, 2, NULL) != pdPASS) {
        ESP_LOGE(TAG, "couldn't start");
    }
}
