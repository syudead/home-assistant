/*
 * 音声端末の画面に出す顔。SDK の標準のキャラクターは Apache License の対象外で配れないので、代わりに使う。
 * SDK の components/muse/avatar/muse_pixel.c に置いてビルドする。関数の役割は SDK の muse_pixel.h を参照。
 */
#define MUSE_PIXEL_OPTIONAL_CELLS
#include "muse_pixel.h"

#include <math.h>
#include <string.h>

#define W MUSE_PX_W
#define H MUSE_PX_H

enum { BACK, FACE, SHADE, INK, RING, COLORS };

static uint8_t s_cell[H][W];
static uint16_t s_color[COLORS];
static uint32_t s_back;
static uint8_t s_map[MUSE_PIXEL_MAX_PX];   /* 画面の位置から、マス目の番号へ */
static int s_size;

static uint16_t rgb565(uint32_t c)
{
    return (uint16_t)((c >> 8 & 0xf800) | (c >> 5 & 0x07e0) | (c >> 3 & 0x001f));
}

uint32_t muse_pixel_accent(muse_mode_t mode)
{
    switch (mode) {
    case MUSE_MODE_LISTENING: return 0x4db8ff;
    case MUSE_MODE_THINKING:  return 0xffc14d;
    case MUSE_MODE_SPEAKING:  return 0x5fe0a0;
    case MUSE_MODE_ERROR:     return 0xff6b5c;
    case MUSE_MODE_OFF:       return 0x556070;
    default:                  return 0x9fb4c8;
    }
}

void muse_pixel_set_background(uint32_t rgb)
{
    s_back = rgb;
}

/* 中心 (cx, cy)、半径 (rx, ry) の楕円。inner が 0 より大きければ、その割合より内側を抜く */
static void ellipse(float cx, float cy, float rx, float ry, float inner, uint8_t color)
{
    if (rx <= 0 || ry <= 0) return;
    for (int y = 0; y < H; y++) {
        for (int x = 0; x < W; x++) {
            float dx = (x + 0.5f - cx) / rx, dy = (y + 0.5f - cy) / ry, d = dx * dx + dy * dy;
            if (d <= 1 && d >= inner * inner) s_cell[y][x] = color;
        }
    }
}

static void box(int x0, int y0, int w, int h, uint8_t color)
{
    for (int y = y0; y < y0 + h; y++) {
        for (int x = x0; x < x0 + w; x++) {
            if (x >= 0 && x < W && y >= 0 && y < H) s_cell[y][x] = color;
        }
    }
}

static void eye(int cx, int cy, const muse_pose_t *p)
{
    if (p->mode == MUSE_MODE_ERROR) {
        for (int i = -3; i <= 3; i++) {
            box(cx + i, cy + i, 2, 1, INK);
            box(cx + i, cy - i, 2, 1, INK);
        }
    } else if (p->mode == MUSE_MODE_OFF || fmodf(p->t, 4.2f) < 0.14f) {
        box(cx - 3, cy, 7, 2, INK);
    } else if (p->happy > 0.3f) {
        for (int i = -3; i <= 3; i++) box(cx + i, cy - 2 + (i < 0 ? -i : i), 1, 2, INK);
    } else {
        int look = p->mode == MUSE_MODE_THINKING ? (int)lroundf(2 * sinf(p->mode_t * 2)) : 0;
        float r = p->mode == MUSE_MODE_LISTENING ? 4.2f : 3.4f;
        ellipse(cx + 0.5f + look, cy + (look ? -1 : 0), r, r + 1, 0, INK);
        box(cx + look, cy - 3, 2, 2, FACE);
    }
}

void muse_pixel_render(const muse_pose_t *p)
{
    float level = p->level < 0 ? 0 : p->level > 1 ? 1 : p->level;
    uint32_t accent = muse_pixel_accent(p->mode);
    s_color[BACK] = rgb565(s_back);
    s_color[FACE] = rgb565(0xf4f1ea);
    s_color[SHADE] = rgb565(0xd6d0c4);
    s_color[INK] = rgb565(0x26303a);
    s_color[RING] = rgb565(accent);
    memset(s_cell, BACK, sizeof(s_cell));

    /* まわりの輪が状態を表す。聞いている間と話している間は、声の大きさで太くなる */
    float pulse = p->mode == MUSE_MODE_THINKING ? 0.5f + 0.5f * sinf(p->mode_t * 5) : level;
    ellipse(32, 32, 31, 31, 0.93f - 0.08f * pulse, RING);
    ellipse(32, 32.5f, 25, 24, 0, SHADE);
    ellipse(32, 31, 24.5f, 22.5f, 0, FACE);
    eye(22, 28, p);
    eye(41, 28, p);

    if (p->mode == MUSE_MODE_SPEAKING) {
        ellipse(32, 41, 5, 1.2f + 5 * level, 0, INK);
    } else if (p->mode == MUSE_MODE_THINKING) {
        int lit = (int)(p->mode_t * 3) % 3;
        for (int i = 0; i < 3; i++) box(25 + i * 6, 41, 3, 3, i == lit ? INK : SHADE);
    } else if (p->mode == MUSE_MODE_ERROR) {
        box(28, 42, 9, 2, INK);
    } else {
        for (int i = -4; i <= 4; i++) box(32 + i, 42 - (i * i) / 6, 1, 2, INK);
    }
}

void muse_pixel_set_size(int px)
{
    s_size = px < 1 ? 1 : px > MUSE_PIXEL_MAX_PX ? MUSE_PIXEL_MAX_PX : px;
    for (int i = 0; i < s_size; i++) s_map[i] = (uint8_t)(i * W / s_size);
}

static int cell(int at)
{
    return at < 0 ? 0 : at < s_size ? s_map[at] : W - 1;
}

void muse_pixel_scale(uint16_t *dst, int stride_px, int x0, int x1, int y0, int y1)
{
    if (!s_size) muse_pixel_set_size(W);
    for (int y = y0; y <= y1; y++, dst += stride_px) {
        const uint8_t *row = s_cell[cell(y)];
        for (int x = x0; x <= x1; x++) dst[x - x0] = s_color[row[cell(x)]];
    }
}
