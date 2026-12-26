// 「Hey Muse」の検出器を、ブラウザから使いやすい形で呼ぶ。
#include "ww_runner.h"

extern const uint8_t hey_muse_pte[];
extern const uint32_t hey_muse_pte_length;

static float latest;

static void on_score(void *ctx, float probability)
{
    (void)ctx;
    latest = probability;
}

// 感度: 0 低、1 標準、2 高
void *wake_new(int sensitivity)
{
    ww_config_t config = {.model = hey_muse_pte, .model_len = hey_muse_pte_length,
                          .sample_rate_hz = 16000, .sensitivity = (ww_sensitivity_t)sensitivity};
    ww_runner_t *runner = ww_runner_create(&config);
    if (runner) ww_runner_set_score_hook(runner, on_score, NULL);
    return runner;
}

// 16 kHz モノラルの音を渡す。呼びかけに気づいたら 1、動かなければ -1
int wake_feed(void *runner, const int16_t *pcm, int count)
{
    ww_event_t event = ww_runner_feed(runner, pcm, count);
    return ww_runner_ok(runner) ? event == WW_EVENT_WAKE : -1;
}

float wake_score(void) { return latest; }

void wake_reset(void *runner) { ww_runner_reset(runner); }
