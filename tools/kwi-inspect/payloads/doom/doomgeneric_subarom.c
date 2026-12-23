/*
 * SubaROM DOOM Platform Driver (Bare-Metal 32-bit MIPSEL + Host Test Support)
 * Target: 2006 Subaru Legacy 3.0R Kenwood/DENSO FVZ201ELF2 / FVZ201ERF2
 *
 * v3 Features:
 *   - Read-only active 8-bit CLUT VRAM detection (fixes 0xA30F8000 wrap without altering windows)
 *   - Fast partial-viewport VRAM flushing (320x200 = 64 KB vs 99.8 KB full frame)
 *   - Direct 256-color PLAYPAL hardware CLUT updates (all 4 CLUT banks, stride 8)
 *   - Dynamic closest-match HUD colors so all 256 DOOM colors remain untouched
 *   - Cooperative CORE1 DOUT0 Ping-Pong DMA sound polling (subarom_sound_poll)
 *   - Multi-channel UART sniffer (U2 vs non-U2 + 12-bit active mask) + SwM decoding
 *   - Wrap-safe 64-bit CP0 Count timer (24,162 ticks/ms) + PIOE14 watchdog feeding
 *   - On-screen fatal error handler & loading progress bar with live window regs
 */
#include "doomgeneric.h"
#include "doomkeys.h"
#include "subarom_wad.h"
#include "subarom_libc.h"

#include <stdint.h>
#include <stddef.h>
#include <string.h>
#include <stdio.h>

#define FB_W           400
#define FB_H           240
#define FB_STRIDE      416
#define FB_BYTES       (FB_STRIDE * FB_H) /* 99,840 bytes = 24,960 words */
#define FB_WORDS32     (FB_BYTES / 4)

#define DOOM_X0        40
#define DOOM_Y0        20
#define DOOM_W         320
#define DOOM_H         200

/* Dedicated SDRAM layout (bare-metal, IRQs disabled) */
#define MEM_BACKBUF    ((uint8_t *)0x82E00000u)
#define MEM_HEAP_BASE  ((uint8_t *)0x81F00000u)
#define MEM_HEAP_SIZE  (14u * 1024u * 1024u) /* 14 MB (0x81F00000..0x82CFFFFF) */

/* Hardware MMIO registers (verified in KN24/KN26) */
#define MMIO_PIOE_DATA ((volatile uint16_t *)0xAF000086u)
#define MMIO_CRTC_00   ((volatile uint32_t *)0xAF0F0000u)
#define MMIO_CRTC_20   ((volatile uint32_t *)0xAF0F0020u)
#define MMIO_WIN_BASE  0xAF0F2000u
#define MMIO_CLUT0     ((volatile uint32_t *)0xAF0F8000u)
#define MMIO_CLUT1     ((volatile uint32_t *)0xAF0F8800u)
#define MMIO_CLUT2     ((volatile uint32_t *)0xAF0F9000u)
#define MMIO_CLUT3     ((volatile uint32_t *)0xAF0F9800u)

#define VRAM_BASE_MASK 0xA3000000u
#define VRAM_DEFAULT   0xA30F8000u

extern void subarom_sound_poll(void);

/* CP0 Count runs at ~24.162 MHz (2x 12.080964 MHz XTAL, matching Test 2 dt ~568k @ ~45 FPS) */
#define TICKS_PER_MS   24162u

/* UART banks (verified in IO_ASIC 0x31039A08) */
static const uint32_t g_uart_bases[12] = {
    0xAF043000u, 0xAF043020u, 0xAF043040u, 0xAF043060u,
    0xAF043080u, 0xAF0430A0u, 0xAF0430C0u, 0xAF0430E0u,
    0xAF043400u, 0xAF043800u, 0xAF043C00u, 0xAF044000u
};

/* Runtime state */
static uint8_t  g_pal_rgb[768];
static uint32_t g_clut_words[256];
static uint8_t  g_hud_bg     = 0;
static uint8_t  g_hud_panel  = 0;
static uint8_t  g_hud_border = 1;
static uint8_t  g_hud_text   = 1;
static uint8_t  g_hud_yellow = 1;
static uint8_t  g_hud_red    = 1;
static uint8_t  g_hud_green  = 1;

static uint8_t *g_vram_ptrs[2] = { (uint8_t *)VRAM_DEFAULT, NULL };
static int      g_num_vram     = 1;
static uint8_t *g_backbuf      = NULL;
static int      g_chosen_win   = -1;
static int      g_hud_dirty    = 1;
static int      g_topbar_dirty = 1;
static uint32_t g_orig_win_ctrl[8];
static uint32_t g_orig_cr0  = 0;
static uint32_t g_orig_cr20 = 0;
static uint32_t g_orig_cr30 = 0;

static uint32_t g_last_cp0   = 0;
static uint64_t g_total_ticks = 0;
static uint32_t g_fps_last_ms = 0;
static uint32_t g_fps_frames  = 0;
static uint32_t g_fps_val     = 0;
static uint32_t g_frame_count = 0;

/* UART diagnostic ring & key event FIFO */
#define KEYQ_SIZE 64
static uint8_t g_keyq_key[KEYQ_SIZE];
static uint8_t g_keyq_prs[KEYQ_SIZE];
static uint32_t g_keyq_r = 0;
static uint32_t g_keyq_w = 0;

static uint16_t g_uart_mask = 0;
static uint8_t  g_u2_bytes[4] = {0, 0, 0, 0};
static int      g_other_ch = -1;
static uint8_t  g_other_bytes[4] = {0, 0, 0, 0};
static uint32_t g_uart_rx_count = 0;
static uint8_t  g_uart_ring[12][16];
static uint8_t  g_uart_rlen[12];
static uint8_t  g_uart_in_nmea[12];
static uint16_t g_last_pioe = 0;

/* Host-mode hooks */
#ifdef SUBAROM_HOST_TEST
static uint8_t g_host_backbuf[FB_BYTES];
static uint32_t g_host_ticks_ms = 1;
void subarom_host_advance_ms(uint32_t ms) { g_host_ticks_ms += ms; }
const uint8_t *subarom_host_get_fb(void) { return g_backbuf; }
const uint32_t *subarom_host_get_clut(void) { return g_clut_words; }
#endif

/* ==================== Watchdog & Timing ==================== */

void subarom_watchdog_feed(void) {
#ifndef SUBAROM_HOST_TEST
    *MMIO_PIOE_DATA ^= 0x4000u;
#endif
}

static inline uint32_t read_cp0_count(void) {
#ifndef SUBAROM_HOST_TEST
    uint32_t v;
    __asm__ volatile("mfc0 %0, $9" : "=r"(v));
    return v;
#else
    return g_host_ticks_ms * TICKS_PER_MS;
#endif
}

uint32_t DG_GetTicksMs(void) {
#ifdef SUBAROM_HOST_TEST
    return g_host_ticks_ms ? g_host_ticks_ms : 1u;
#else
    uint32_t now = read_cp0_count();
    uint32_t delta = now - g_last_cp0;
    g_last_cp0 = now;
    g_total_ticks += (uint64_t)delta;
    /* Start at >= 1 so doomgeneric i_timer.c initializes basetime correctly. */
    return 1u + (uint32_t)(g_total_ticks / (uint64_t)TICKS_PER_MS);
#endif
}

void DG_SleepMs(uint32_t ms) {
    uint32_t start = DG_GetTicksMs();
    while ((DG_GetTicksMs() - start) < ms) {
        subarom_watchdog_feed();
#ifdef SUBAROM_HOST_TEST
        g_host_ticks_ms += 1;
#endif
    }
}

void subarom_console_putc(char c) {
    (void)c;
}

/* ==================== Key Event Queue ==================== */

void subarom_push_key(int pressed, unsigned char key) {
    uint32_t next = (g_keyq_w + 1u) % KEYQ_SIZE;
    if (next == g_keyq_r) return;
    g_keyq_key[g_keyq_w] = key;
    g_keyq_prs[g_keyq_w] = pressed ? 1u : 0u;
    g_keyq_w = next;
}

int DG_GetKey(int *pressed, unsigned char *key) {
    if (g_keyq_r == g_keyq_w) {
        return 0;
    }
    *pressed = (int)g_keyq_prs[g_keyq_r];
    *key = g_keyq_key[g_keyq_r];
    g_keyq_r = (g_keyq_r + 1u) % KEYQ_SIZE;
    return 1;
}

void DG_SetWindowTitle(const char *title) {
    (void)title;
}

/* ==================== 5x7 Bitmap Font ==================== */

static const uint8_t *glyph5x7(char c) {
    static const uint8_t g_sp[7]    = {0x00,0x00,0x00,0x00,0x00,0x00,0x00};
    static const uint8_t g_col[7]   = {0x00,0x04,0x04,0x00,0x04,0x04,0x00};
    static const uint8_t g_dot[7]   = {0x00,0x00,0x00,0x00,0x00,0x0C,0x0C};
    static const uint8_t g_dash[7]  = {0x00,0x00,0x00,0x1F,0x00,0x00,0x00};
    static const uint8_t g_slash[7] = {0x01,0x02,0x02,0x04,0x08,0x08,0x10};
    static const uint8_t g_lpar[7]  = {0x02,0x04,0x08,0x08,0x08,0x04,0x02};
    static const uint8_t g_rpar[7]  = {0x08,0x04,0x02,0x02,0x02,0x04,0x08};
    static const uint8_t g_excl[7]  = {0x04,0x04,0x04,0x04,0x04,0x00,0x04};
    static const uint8_t g_dig[10][7] = {
        {0x0E,0x11,0x13,0x15,0x19,0x11,0x0E},
        {0x04,0x0C,0x04,0x04,0x04,0x04,0x0E},
        {0x0E,0x11,0x01,0x06,0x08,0x10,0x1F},
        {0x1F,0x02,0x04,0x02,0x01,0x11,0x0E},
        {0x02,0x06,0x0A,0x12,0x1F,0x02,0x02},
        {0x1F,0x10,0x1E,0x01,0x01,0x11,0x0E},
        {0x06,0x08,0x10,0x1E,0x11,0x11,0x0E},
        {0x1F,0x01,0x02,0x04,0x08,0x08,0x08},
        {0x0E,0x11,0x11,0x0E,0x11,0x11,0x0E},
        {0x0E,0x11,0x11,0x0F,0x01,0x02,0x0C},
    };
    static const uint8_t g_az[26][7] = {
        {0x0E,0x11,0x11,0x1F,0x11,0x11,0x11}, /* A */
        {0x1E,0x11,0x11,0x1E,0x11,0x11,0x1E}, /* B */
        {0x0E,0x11,0x10,0x10,0x10,0x11,0x0E}, /* C */
        {0x1C,0x12,0x11,0x11,0x11,0x12,0x1C}, /* D */
        {0x1F,0x10,0x10,0x1E,0x10,0x10,0x1F}, /* E */
        {0x1F,0x10,0x10,0x1E,0x10,0x10,0x10}, /* F */
        {0x0E,0x11,0x10,0x17,0x11,0x11,0x0F}, /* G */
        {0x11,0x11,0x11,0x1F,0x11,0x11,0x11}, /* H */
        {0x0E,0x04,0x04,0x04,0x04,0x04,0x0E}, /* I */
        {0x07,0x02,0x02,0x02,0x02,0x12,0x0C}, /* J */
        {0x11,0x12,0x14,0x18,0x14,0x12,0x11}, /* K */
        {0x10,0x10,0x10,0x10,0x10,0x10,0x1F}, /* L */
        {0x11,0x1B,0x15,0x15,0x11,0x11,0x11}, /* M */
        {0x11,0x11,0x19,0x15,0x13,0x11,0x11}, /* N */
        {0x0E,0x11,0x11,0x11,0x11,0x11,0x0E}, /* O */
        {0x1E,0x11,0x11,0x1E,0x10,0x10,0x10}, /* P */
        {0x0E,0x11,0x11,0x11,0x15,0x12,0x0D}, /* Q */
        {0x1E,0x11,0x11,0x1E,0x14,0x12,0x11}, /* R */
        {0x0F,0x10,0x10,0x0E,0x01,0x01,0x1E}, /* S */
        {0x1F,0x04,0x04,0x04,0x04,0x04,0x04}, /* T */
        {0x11,0x11,0x11,0x11,0x11,0x11,0x0E}, /* U */
        {0x11,0x11,0x11,0x11,0x11,0x0A,0x04}, /* V */
        {0x11,0x11,0x11,0x15,0x15,0x1B,0x11}, /* W */
        {0x11,0x11,0x0A,0x04,0x0A,0x11,0x11}, /* X */
        {0x11,0x11,0x0A,0x04,0x04,0x04,0x04}, /* Y */
        {0x1F,0x01,0x02,0x04,0x08,0x10,0x1F}, /* Z */
    };
    if (c >= '0' && c <= '9') return g_dig[c - '0'];
    if (c >= 'A' && c <= 'Z') return g_az[c - 'A'];
    if (c >= 'a' && c <= 'z') return g_az[c - 'a'];
    switch (c) {
    case ':': return g_col;
    case '.': return g_dot;
    case '-': return g_dash;
    case '/': return g_slash;
    case '(': return g_lpar;
    case ')': return g_rpar;
    case '!': return g_excl;
    default:  return g_sp;
    }
}

static void fill_rect(int x, int y, int w, int h, uint8_t col) {
    int iy;
    if (!g_backbuf) return;
    if (x < 0) { w += x; x = 0; }
    if (y < 0) { h += y; y = 0; }
    if (x + w > FB_W) w = FB_W - x;
    if (y + h > FB_H) h = FB_H - y;
    if (w <= 0 || h <= 0) return;
    for (iy = 0; iy < h; iy++) {
        memset(g_backbuf + (y + iy) * FB_STRIDE + x, col, (size_t)w);
    }
}

static void draw_box(int x, int y, int w, int h, uint8_t bg, uint8_t border) {
    fill_rect(x, y, w, h, bg);
    fill_rect(x, y, w, 1, border);
    fill_rect(x, y + h - 1, w, 1, border);
    fill_rect(x, y, 1, h, border);
    fill_rect(x + w - 1, y, 1, h, border);
}

static void draw_char(int x, int y, char c, uint8_t fg) {
    const uint8_t *g = glyph5x7(c);
    int r, b;
    if (!g_backbuf || x < 0 || y < 0 || x + 5 > FB_W || y + 7 > FB_H) return;
    for (r = 0; r < 7; r++) {
        uint8_t bits = g[r];
        uint8_t *row = g_backbuf + (y + r) * FB_STRIDE + x;
        for (b = 0; b < 5; b++) {
            if (bits & (1u << (4 - b))) {
                row[b] = fg;
            }
        }
    }
}

static void draw_str(int x, int y, const char *s, uint8_t fg) {
    while (*s && x + 5 <= FB_W) {
        draw_char(x, y, *s++, fg);
        x += 6;
    }
}

/* ==================== 8-Bit Indexed CLUT Display Takeover ==================== */

static uint8_t closest_color(int r, int g, int b) {
    int i, best = 0;
    int best_d = 0x7FFFFFFF;
    for (i = 0; i < 256; i++) {
        int dr = r - (int)g_pal_rgb[i * 3 + 0];
        int dg = g - (int)g_pal_rgb[i * 3 + 1];
        int db = b - (int)g_pal_rgb[i * 3 + 2];
        int d = dr * dr + dg * dg + db * db;
        if (d < best_d) {
            best_d = d;
            best = i;
        }
    }
    return (uint8_t)best;
}

static void push_clut_hw(void) {
#ifndef SUBAROM_HOST_TEST
    int i;
    for (i = 0; i < 256; i++) {
        uint32_t c = g_clut_words[i];
        MMIO_CLUT0[i * 2] = c;
        MMIO_CLUT1[i * 2] = c;
        MMIO_CLUT2[i * 2] = c;
        MMIO_CLUT3[i * 2] = c;
    }
#endif
}

void subarom_set_palette(const uint8_t rgb256[768]) {
    int i;
    memcpy(g_pal_rgb, rgb256, 768);
    for (i = 0; i < 256; i++) {
        uint32_t r = rgb256[i * 3 + 0];
        uint32_t g = rgb256[i * 3 + 1];
        uint32_t b = rgb256[i * 3 + 2];
        /* Bit 31 = 0 (opaque) */
        g_clut_words[i] = (r << 16) | (g << 8) | b;
    }
    push_clut_hw();

    /* Remap HUD indices dynamically inside DOOM's current PLAYPAL */
    g_hud_bg     = closest_color(10, 12, 18);
    g_hud_panel  = closest_color(28, 32, 42);
    g_hud_border = closest_color(120, 130, 150);
    g_hud_text   = closest_color(240, 240, 240);
    g_hud_yellow = closest_color(250, 220, 40);
    g_hud_red    = closest_color(230, 40, 32);
    g_hud_green  = closest_color(48, 220, 64);
    g_hud_dirty  = 1;
    g_topbar_dirty = 1;
}

static void init_default_palette(void) {
    uint8_t pal[768];
    int i;
    memset(pal, 0, sizeof(pal));
    pal[0*3+0]=0;   pal[0*3+1]=0;   pal[0*3+2]=0;     /* 0: black */
    pal[1*3+0]=255; pal[1*3+1]=255; pal[1*3+2]=255;   /* 1: white */
    pal[2*3+0]=240; pal[2*3+1]=210; pal[2*3+2]=30;    /* 2: yellow */
    pal[3*3+0]=200; pal[3*3+1]=20;  pal[3*3+2]=20;    /* 3: red */
    pal[4*3+0]=40;  pal[4*3+1]=210; pal[4*3+2]=60;    /* 4: green */
    pal[5*3+0]=40;  pal[5*3+1]=50;  pal[5*3+2]=75;    /* 5: panel */
    pal[6*3+0]=100; pal[6*3+1]=160; pal[6*3+2]=255;   /* 6: border */
    for (i = 7; i < 256; i++) {
        pal[i*3+0] = (uint8_t)i;
        pal[i*3+1] = (uint8_t)i;
        pal[i*3+2] = (uint8_t)i;
    }
    subarom_set_palette(pal);
}

static void add_vram_candidate(int win_idx, uint32_t addr) {
    int k;
    /* Deduplicate and avoid overlapping buffers (FB_BYTES = 0x18600) */
    for (k = 0; k < g_num_vram; k++) {
        uint32_t prev = (uint32_t)(uintptr_t)g_vram_ptrs[k];
        uint32_t diff = (addr >= prev) ? (addr - prev) : (prev - addr);
        if (diff < (uint32_t)FB_BYTES) {
            return;
        }
    }
    if (g_num_vram < 2) {
        if (g_num_vram == 0) {
            g_chosen_win = win_idx;
        }
        g_vram_ptrs[g_num_vram++] = (uint8_t *)(uintptr_t)addr;
    }
}

static void take_over_display_fullscreen(void) {
#ifndef SUBAROM_HOST_TEST
    int i, pass;

    g_orig_cr0  = *MMIO_CRTC_00;
    g_orig_cr20 = *MMIO_CRTC_20;
    g_orig_cr30 = *(volatile uint32_t *)0xAF0F0030u;

    /* Read-only snapshot of all 8 hardware windows; NEVER disable or overwrite any window. */
    g_chosen_win = -1;
    g_num_vram   = 0;
    g_vram_ptrs[0] = NULL;
    g_vram_ptrs[1] = NULL;

    for (i = 0; i < 8; i++) {
        volatile uint32_t *win = (volatile uint32_t *)(MMIO_WIN_BASE + (uint32_t)i * 0x200u);
        g_orig_win_ctrl[i] = win[0x28 / 4];
    }

    /* Pass 0: prefer active 8-bit CLUT windows with exact 416-byte stride.
     * Pass 1: accept any active 8-bit CLUT window with page-aligned offset. */
    for (pass = 0; pass < 2; pass++) {
        for (i = 0; i < 8 && g_num_vram < 2; i++) {
            volatile uint32_t *win = (volatile uint32_t *)(MMIO_WIN_BASE + (uint32_t)i * 0x200u);
            uint32_t ctrl = g_orig_win_ctrl[i];
            if ((ctrl & 0xC0000000u) == 0x80000000u) {
                uint32_t vram_off = ctrl & 0x003FFFFFu;
                if ((vram_off & 0x00000FFFu) == 0u && vram_off < 0x003C0000u) {
                    if (pass == 0 && (win[0x20 / 4] & 0xFFFFu) != (uint32_t)FB_STRIDE) {
                        continue;
                    }
                    add_vram_candidate(i, VRAM_BASE_MASK | vram_off);
                }
            }
        }
    }

    if (g_num_vram == 0) {
        /* Safe fallback observed in v2 hardware test (~2.mp4 active buffer = 0xA30F8000).
         * Single buffer avoids overlapping writes into 0xA3100000 (only 0x8000 bytes away). */
        g_vram_ptrs[0] = (uint8_t *)VRAM_DEFAULT;
        g_vram_ptrs[1] = NULL;
        g_num_vram = 1;
    }
#else
    g_chosen_win = 0;
    g_vram_ptrs[0] = g_host_backbuf;
    g_vram_ptrs[1] = NULL;
    g_num_vram = 1;
#endif
}

static void flush_vram_full(void) {
#ifndef SUBAROM_HOST_TEST
    const uint32_t *src = (const uint32_t *)g_backbuf;
    int b;
    for (b = 0; b < g_num_vram; b++) {
        uint32_t *dst = (uint32_t *)g_vram_ptrs[b];
        uint32_t i;
        if (!dst) continue;
        for (i = 0; i < FB_WORDS32; i++) {
            dst[i] = src[i];
            if ((i & 0x0FFFu) == 0u) {
                subarom_watchdog_feed();
                subarom_sound_poll();
            }
        }
    }
#endif
}

static void flush_vram_topbar(void) {
#ifndef SUBAROM_HOST_TEST
    const uint32_t *src = (const uint32_t *)g_backbuf;
    uint32_t words = (uint32_t)(DOOM_Y0 * (FB_STRIDE / 4));
    int b;
    for (b = 0; b < g_num_vram; b++) {
        uint32_t *dst = (uint32_t *)g_vram_ptrs[b];
        uint32_t i;
        if (!dst) continue;
        for (i = 0; i < words; i++) {
            dst[i] = src[i];
        }
    }
#endif
}

static void flush_vram_viewport(void) {
#ifndef SUBAROM_HOST_TEST
    const uint32_t stride_w = FB_STRIDE / 4;
    const uint32_t x0_w = DOOM_X0 / 4;
    const uint32_t w_w  = DOOM_W / 4; /* 80 words/row * 200 rows = 64 KB */
    int b;
    for (b = 0; b < g_num_vram; b++) {
        uint32_t *dst_base = (uint32_t *)g_vram_ptrs[b];
        const uint32_t *src_base = (const uint32_t *)g_backbuf;
        int y;
        if (!dst_base) continue;
        for (y = 0; y < DOOM_H; y++) {
            uint32_t row_off = (uint32_t)(DOOM_Y0 + y) * stride_w + x0_w;
            uint32_t *dst = dst_base + row_off;
            const uint32_t *src = src_base + row_off;
            uint32_t x;
            for (x = 0; x < w_w; x++) {
                dst[x] = src[x];
            }
            if ((y & 31) == 0) {
                subarom_watchdog_feed();
                subarom_sound_poll();
            }
        }
    }
#endif
}

/* ==================== HUD & Progress Screens ==================== */

static void draw_topbar(void) {
    char topbuf[68];
    uint32_t vpage = ((uint32_t)(uintptr_t)g_vram_ptrs[0] >> 12) & 0xFFFFu;
    uint32_t u2w = ((uint32_t)g_u2_bytes[0] << 24) | ((uint32_t)g_u2_bytes[1] << 16)
                 | ((uint32_t)g_u2_bytes[2] << 8)  |  (uint32_t)g_u2_bytes[3];
    uint32_t othw = ((uint32_t)g_other_bytes[0] << 24) | ((uint32_t)g_other_bytes[1] << 16)
                  | ((uint32_t)g_other_bytes[2] << 8)  |  (uint32_t)g_other_bytes[3];

    /* Top 20 px telemetry bar */
    fill_rect(0, 0, FB_W, DOOM_Y0, g_hud_bg);
    fill_rect(0, DOOM_Y0 - 1, FB_W, 1, g_hud_border);

    if (g_other_ch >= 0) {
        snprintf(topbuf, sizeof(topbuf), "DOOM F:%2u V:%04X U2:%08X O%X:%08X M:%03X",
            (unsigned)g_fps_val,
            (unsigned)vpage,
            (unsigned)u2w,
            (unsigned)g_other_ch,
            (unsigned)othw,
            (unsigned)g_uart_mask);
    } else {
        snprintf(topbuf, sizeof(topbuf), "DOOM F:%2u V:%04X U2:%08X O-:%08X M:%03X",
            (unsigned)g_fps_val,
            (unsigned)vpage,
            (unsigned)u2w,
            (unsigned)othw,
            (unsigned)g_uart_mask);
    }
    draw_str(6, 6, topbuf, g_hud_yellow);
}

static void draw_margin_hud(void) {
    draw_topbar();

    /* Left 40 px margin: directional touch buttons */
    fill_rect(0, DOOM_Y0, DOOM_X0, DOOM_H, g_hud_bg);
    draw_box(2,  24, 36, 44, g_hud_panel, g_hud_border); draw_str(14,  42, "UP", g_hud_text);
    draw_box(2,  74, 36, 44, g_hud_panel, g_hud_border); draw_str(14,  92, "LT", g_hud_text);
    draw_box(2, 124, 36, 44, g_hud_panel, g_hud_border); draw_str(14, 142, "RT", g_hud_text);
    draw_box(2, 174, 36, 42, g_hud_panel, g_hud_border); draw_str(14, 191, "DN", g_hud_text);

    /* Right 40 px margin: action touch buttons */
    fill_rect(DOOM_X0 + DOOM_W, DOOM_Y0, DOOM_X0, DOOM_H, g_hud_bg);
    draw_box(362,  24, 36, 44, g_hud_panel, g_hud_red);    draw_str(368,  42, "FIRE", g_hud_text);
    draw_box(362,  74, 36, 44, g_hud_panel, g_hud_green);  draw_str(371,  92, "USE",  g_hud_text);
    draw_box(362, 124, 36, 44, g_hud_panel, g_hud_border); draw_str(368, 142, "WEAP", g_hud_text);
    draw_box(362, 174, 36, 42, g_hud_panel, g_hud_border); draw_str(368, 191, "MENU", g_hud_text);

    /* Bottom 20 px bar: utility buttons */
    fill_rect(0, DOOM_Y0 + DOOM_H, FB_W, 20, g_hud_bg);
    fill_rect(0, DOOM_Y0 + DOOM_H, FB_W, 1, g_hud_border);
    draw_box(  4, 222, 74, 16, g_hud_panel, g_hud_yellow); draw_str( 26, 227, "ENTER", g_hud_text);
    draw_box( 84, 222, 70, 16, g_hud_panel, g_hud_border); draw_str(110, 227, "MAP",   g_hud_text);
    draw_box(160, 222, 76, 16, g_hud_panel, g_hud_border); draw_str(183, 227, "STR-L", g_hud_text);
    draw_box(242, 222, 76, 16, g_hud_panel, g_hud_border); draw_str(265, 227, "STR-R", g_hud_text);
    draw_box(324, 222, 72, 16, g_hud_panel, g_hud_red);    draw_str(348, 227, "EXIT",  g_hud_text);
}

static void draw_loading_bar(uint32_t done, uint32_t total) {
    static uint32_t last_drawn = 0;
    int bar_w = 340;
    int fill_w;
    char pct[48];
    char dbg[64];

    subarom_watchdog_feed();
    if (done != 0 && done < total && (done - last_drawn) < 65536u) {
        return;
    }
    last_drawn = done;
    fill_w = (total > 0) ? (int)(((uint64_t)done * (uint64_t)bar_w) / (uint64_t)total) : 0;

    fill_rect(0, 0, FB_W, FB_H, 0);
    draw_box(16, 36, 368, 168, 5, 6);
    draw_str(96, 52, "SUBAROM DOOM LOADER", 2);
    draw_str(64, 72, "INFLATING DOOM1.WAD TO SDRAM...", 1);

    draw_box(30, 96, bar_w + 4, 20, 0, 1);
    if (fill_w > 0) {
        if (fill_w > bar_w) fill_w = bar_w;
        fill_rect(32, 98, fill_w, 16, 4);
    }
    snprintf(pct, sizeof(pct), "%u / %u KB", (unsigned)(done / 1024u), (unsigned)(total / 1024u));
    draw_str(140, 124, pct, 1);
    snprintf(dbg, sizeof(dbg), "W0:%08X W1:%08X W2:%08X",
        (unsigned)g_orig_win_ctrl[0],
        (unsigned)g_orig_win_ctrl[1],
        (unsigned)g_orig_win_ctrl[2]);
    draw_str(28, 146, dbg, 2);
    snprintf(dbg, sizeof(dbg), "W3:%08X V:%08X",
        (unsigned)g_orig_win_ctrl[3],
        (unsigned)(uintptr_t)g_vram_ptrs[0]);
    draw_str(28, 162, dbg, 2);
    snprintf(dbg, sizeof(dbg), "W:%d N:%d C0:%08X C3:%08X",
        g_chosen_win, g_num_vram, (unsigned)g_orig_cr0, (unsigned)g_orig_cr30);
    draw_str(28, 178, dbg, 1);
    flush_vram_full();
}

void subarom_fatal(const char *msg) {
    if (!g_backbuf) {
#ifdef SUBAROM_HOST_TEST
        g_backbuf = g_host_backbuf;
#else
        g_backbuf = MEM_BACKBUF;
#endif
    }
    init_default_palette();
    fill_rect(0, 0, FB_W, FB_H, 3);
    draw_box(12, 50, 376, 140, 0, 2);
    draw_str(116, 74, "SUBAROM DOOM ERROR", 2);
    if (msg) {
        draw_str(24, 110, msg, 1);
    }
    draw_str(54, 152, "CYCLE IGNITION TO RELOAD", 2);
    flush_vram_full();
#ifndef SUBAROM_HOST_TEST
    for (;;) {
        subarom_watchdog_feed();
    }
#endif
}

/* ==================== Multi-Channel UART / SwM / AVC422 Polling ==================== */

static int handle_swm_packet(const uint8_t *p) {
    /* Verified SwM 7-byte frame: 0x09 0x01 <state> <code_hi> <code_lo> <state> <~state> */
    uint8_t state = p[2];
    uint16_t code = ((uint16_t)p[3] << 8) | (uint16_t)p[4];
    if (p[5] != state || p[6] != (uint8_t)(~state & 0xFFu)) {
        return 0;
    }
    if (state == 0 && code == 0) {
        /* All-release frame */
        subarom_push_key(0, KEY_UPARROW);
        subarom_push_key(0, KEY_DOWNARROW);
        subarom_push_key(0, KEY_LEFTARROW);
        subarom_push_key(0, KEY_RIGHTARROW);
        subarom_push_key(0, KEY_ENTER);
        subarom_push_key(0, KEY_ESCAPE);
        subarom_push_key(0, KEY_FIRE);
        subarom_push_key(0, KEY_USE);
        return 1;
    }
    /* Map common hard switches (heuristic until verified live on UART log) */
    if (code == 0x0001u || code == 0x4441u) subarom_push_key(state != 0, KEY_UPARROW);
    if (code == 0x0002u || code == 0x4442u) subarom_push_key(state != 0, KEY_DOWNARROW);
    if (code == 0x0004u || code == 0x4443u) subarom_push_key(state != 0, KEY_LEFTARROW);
    if (code == 0x0008u || code == 0x4440u) subarom_push_key(state != 0, KEY_RIGHTARROW);
    if (code == 0x0010u) subarom_push_key(state != 0, KEY_ENTER);
    if (code == 0x0020u) subarom_push_key(state != 0, KEY_ESCAPE);
    if (code == 0x0040u) subarom_push_key(state != 0, KEY_FIRE);
    if (code == 0x0080u) subarom_push_key(state != 0, KEY_USE);
    return 1;
}

static void feed_uart_byte(int ch, uint8_t b) {
    uint8_t *ring = g_uart_ring[ch];
    uint8_t len = g_uart_rlen[ch];
    if (len < 16) {
        ring[len++] = b;
    } else {
        memmove(ring, ring + 1, 15);
        ring[15] = b;
    }
    g_uart_rlen[ch] = len;

    /* Filter out NMEA GPS stream ($GP... \n) so display shows active control UART */
    if (b == '$') {
        g_uart_in_nmea[ch] = 1;
    } else if (g_uart_in_nmea[ch] == 1) {
        if (b == 'G') {
            g_uart_in_nmea[ch] = 2; /* confirmed NMEA sentence until \n */
        } else {
            g_uart_in_nmea[ch] = 0;
        }
    } else if (g_uart_in_nmea[ch] == 2 && b == '\n') {
        g_uart_in_nmea[ch] = 0;
        return;
    }
    if (g_uart_in_nmea[ch] != 2) {
        g_uart_mask |= (uint16_t)(1u << ch);
        if (ch == 2) {
            g_u2_bytes[0] = g_u2_bytes[1];
            g_u2_bytes[1] = g_u2_bytes[2];
            g_u2_bytes[2] = g_u2_bytes[3];
            g_u2_bytes[3] = b;
        } else {
            g_other_ch = ch;
            g_other_bytes[0] = g_other_bytes[1];
            g_other_bytes[1] = g_other_bytes[2];
            g_other_bytes[2] = g_other_bytes[3];
            g_other_bytes[3] = b;
        }
        g_topbar_dirty = 1;
        g_uart_rx_count++;
    }

    /* Detect SwM 7-byte frame ending at ring[len-1] */
    if (len >= 7 && ring[len - 7] == 0x09u && ring[len - 6] == 0x01u) {
        if (handle_swm_packet(&ring[len - 7])) {
            g_uart_rlen[ch] = 0;
        }
    }
}

static void poll_inputs(void) {
#ifndef SUBAROM_HOST_TEST
    int ch, n;
    g_last_pioe = *MMIO_PIOE_DATA;
    for (ch = 0; ch < 12; ch++) {
        volatile uint32_t *base = (volatile uint32_t *)g_uart_bases[ch];
        for (n = 0; n < 32; n++) {
            uint32_t st = base[0x0C / 4];
            if (st & 0x0Eu) {
                base[0x0C / 4] = ~0x0Eu;
            }
            if (!(st & 0x10u)) {
                break;
            }
            uint8_t b = (uint8_t)(base[0x10 / 4] & 0xFFu);
            /* Verified in IO_ASIC+0x1BBA0: clear latched RX-ready bit 0x10 after reading RX data */
            base[0x0C / 4] = ~0x10u;
            feed_uart_byte(ch, b);
        }
    }
#endif
}

/* ==================== Frame Presentation & Platform Entry ==================== */

void subarom_present_frame(const uint8_t *fb320x200) {
    int y;
    uint32_t now_ms;

    subarom_watchdog_feed();
    subarom_sound_poll();
    poll_inputs();

    if (!g_backbuf) {
#ifdef SUBAROM_HOST_TEST
        g_backbuf = g_host_backbuf;
#else
        g_backbuf = MEM_BACKBUF;
#endif
    }

    /* Blit native 8-bit 320x200 DOOM buffer directly into centered viewport (40, 20) */
    for (y = 0; y < DOOM_H; y++) {
        memcpy(g_backbuf + (DOOM_Y0 + y) * FB_STRIDE + DOOM_X0,
               fb320x200 + y * DOOM_W,
               DOOM_W);
    }

    /* Partial flush when HUD is unchanged (64 KB viewport vs 99.8 KB full frame) */
    if (g_hud_dirty) {
        draw_margin_hud();
        flush_vram_full();
        g_hud_dirty = 0;
        g_topbar_dirty = 0;
    } else {
        if (g_topbar_dirty) {
            draw_topbar();
            flush_vram_topbar();
            g_topbar_dirty = 0;
        }
        flush_vram_viewport();
    }

    subarom_sound_poll();

    /* Update live FPS counter once per second */
    g_frame_count++;
    g_fps_frames++;
    now_ms = DG_GetTicksMs();
    if (g_fps_last_ms == 0) {
        g_fps_last_ms = now_ms;
    } else if ((now_ms - g_fps_last_ms) >= 1000u) {
        if (g_fps_val != g_fps_frames) {
            g_fps_val = g_fps_frames;
            g_topbar_dirty = 1;
        }
        g_fps_frames = 0;
        g_fps_last_ms = now_ms;
    }
}

void DG_Init(void) {
#ifdef SUBAROM_HOST_TEST
    g_backbuf = g_host_backbuf;
#else
    g_backbuf = MEM_BACKBUF;
    g_last_cp0 = read_cp0_count();
    g_total_ticks = 0;
#endif
    take_over_display_fullscreen();
    init_default_palette();
    memset(g_backbuf, 0, FB_BYTES);
    draw_margin_hud();
    flush_vram_full();
    g_hud_dirty = 0;
    g_topbar_dirty = 0;
}

void DG_DrawFrame(void) {
    /* Handled directly by subarom_i_video.c -> subarom_present_frame(). */
}

#ifndef SUBAROM_HOST_TEST
void subarom_doom_main(void) {
    const swad_header_t *hdr = (const swad_header_t *)SWAD_HEADER_ADDR;
    const uint8_t *chunk_ptrs[SWAD_MAX_CHUNKS];
    uint32_t chunk_sizes[SWAD_MAX_CHUNKS];
    uint32_t i;
    int err;
    char *argv[4];

    g_backbuf = MEM_BACKBUF;
    g_last_cp0 = read_cp0_count();
    g_total_ticks = 0;

    subarom_watchdog_feed();
    take_over_display_fullscreen();
    init_default_palette();
    subarom_heap_init(MEM_HEAP_BASE, MEM_HEAP_SIZE);

    if (hdr->magic != SWAD_MAGIC) {
        subarom_fatal("BAD SWAD MAGIC");
    }
    if (hdr->num_chunks == 0 || hdr->num_chunks > SWAD_MAX_CHUNKS) {
        subarom_fatal("BAD SWAD CHUNK COUNT");
    }
    if (hdr->raw_size == 0 || hdr->raw_size > SWAD_MAX_RAW_SIZE) {
        subarom_fatal("BAD SWAD RAW SIZE");
    }
    for (i = 0; i < hdr->num_chunks; i++) {
        chunk_ptrs[i] = (const uint8_t *)(uintptr_t)hdr->chunks[i].addr;
        chunk_sizes[i] = hdr->chunks[i].size;
    }

    draw_loading_bar(0, hdr->raw_size);
    err = subarom_inflate_chunks(
        chunk_ptrs,
        chunk_sizes,
        hdr->num_chunks,
        (uint8_t *)SWAD_DEST_ADDR,
        hdr->raw_size,
        hdr->raw_crc32,
        draw_loading_bar);
    if (err != 0) {
        char ebuf[48];
        snprintf(ebuf, sizeof(ebuf), "WAD INFLATE FAILED (%d)", err);
        subarom_fatal(ebuf);
    }

    subarom_vfs_set_iwad((const uint8_t *)SWAD_DEST_ADDR, hdr->raw_size);

    argv[0] = "doom";
    argv[1] = "-iwad";
    argv[2] = "doom1.wad";
    argv[3] = "-nogui";
    doomgeneric_Create(4, argv);

    for (;;) {
        subarom_watchdog_feed();
        subarom_sound_poll();
        poll_inputs();
        doomgeneric_Tick();
    }
}
#endif
