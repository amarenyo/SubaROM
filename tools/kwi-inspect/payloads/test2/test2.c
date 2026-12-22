/*
 * SubaROM Test 2 — Freestanding 32-bit MIPSEL Payload
 * Target: Kenwood FVZ201ELF2 / FVZ201ERF2 (Board W02-3398-15, CORE1 MIPS2)
 * Linked at KSEG0 0x80400000 inside empty flash block b=03 (fw+0x02B2000).
 *
 * No stdlib, no floating point, no mutable .bss globals (flash starts at 0xFF).
 */

typedef unsigned char      uint8_t;
typedef signed char        int8_t;
typedef unsigned short     uint16_t;
typedef signed short       int16_t;
typedef unsigned int       uint32_t;
typedef signed int         int32_t;

#define FB_W           400
#define FB_H           240
#define FB_STRIDE_PX   416
#define FB_WORDS       ((FB_STRIDE_PX * FB_H) / 2) /* 49,920 32-bit words = 0x30C00 bytes */

#define VRAM_BASE_MASK 0xA3000000u
#define VRAM_DEFAULT0  0xA3100000u
#define VRAM_DEFAULT1  0xA3000000u

/* Scratch regions strictly inside b=03 KSEG0 (0x803FE000..0x804E7FFF). */
#define BUF_BACKUP0    ((uint32_t *)0x80420000u)
#define BUF_BACKUP1    ((uint32_t *)0x80452000u)
#define BUF_BACK       ((uint16_t *)0x80484000u)
#define BUF_BACK32     ((uint32_t *)0x80484000u)

/* Hardware MMIO & OS shadow registers (directly observed in KN24/KN26). */
#define MMIO_PIOE_DATA ((volatile uint16_t *)0xAF000086u)
#define MMIO_CRTC_00   ((volatile uint32_t *)0xAF0F0000u)
#define MMIO_CRTC_20   ((volatile uint32_t *)0xAF0F0020u)
#define MMIO_CRTC_30   ((volatile uint32_t *)0xAF0F0030u)

#define GIOS_LREGS     ((volatile uint32_t *)0x68405544u) /* 8 words: +0x00..+0x1C */
#define GIOS_LEN       ((volatile uint32_t *)0x6840557Cu)

#define SWM_W0         ((volatile uint32_t *)0x69B008F8u)
#define SWM_W1         ((volatile uint32_t *)0x69B00900u)
#define SWM_W2         ((volatile uint32_t *)0x69B00CC0u)
#define SWM_W3         ((volatile uint32_t *)0x69B00D24u)

#define TOTAL_FRAMES   450u

/* Colors in RGB565. */
#define RGB565(r, g, b) ((uint16_t)((((r) & 0xF8u) << 8) | (((g) & 0xFCu) << 3) | (((b) & 0xF8u) >> 3)))
#define COL_BLACK      0x0000u
#define COL_WHITE      0xFFFFu
#define COL_RED        0xF800u
#define COL_GREEN      0x07E0u
#define COL_BLUE       0x001Fu
#define COL_YELLOW     0xFFE0u
#define COL_CYAN       0x07FFu
#define COL_MAGENTA    0xF81Fu
#define COL_DKBG       RGB565(12, 16, 24)
#define COL_PANEL      RGB565(20, 28, 42)
#define COL_HEADER     RGB565(18, 44, 88)
#define COL_BORDER     RGB565(90, 170, 255)
#define COL_GRAY       RGB565(140, 152, 168)
#define COL_CEIL       RGB565(24, 28, 40)
#define COL_FLOOR      RGB565(46, 36, 28)

static inline void feed_watchdog(void) {
    *MMIO_PIOE_DATA ^= 0x4000u;
}

static inline uint32_t read_cp0_count(void) {
    uint32_t v;
    __asm__ volatile("mfc0 %0, $9" : "=r"(v));
    return v;
}

static uint32_t udiv32(uint32_t n, uint32_t d) {
    uint32_t q = 0u;
    uint32_t r = 0u;
    int i;
    if (d == 0u) return 0xFFFFFFFFu;
    for (i = 31; i >= 0; i--) {
        r = (r << 1) | ((n >> i) & 1u);
        if (r >= d) {
            r -= d;
            q |= (1u << i);
        }
    }
    return q;
}

/* Quarter-wave sine table (0..90 deg in 64 steps, scaled to *1024). */
static const int16_t sin_q64[65] = {
       0,   25,   50,   75,  100,  125,  150,  175,
     199,  224,  248,  272,  297,  321,  344,  368,
     391,  414,  437,  459,  482,  504,  526,  547,
     568,  589,  609,  629,  649,  668,  687,  706,
     724,  741,  758,  775,  791,  807,  822,  837,
     851,  864,  877,  890,  902,  913,  924,  934,
     944,  953,  962,  969,  977,  983,  989,  995,
     999, 1004, 1007, 1011, 1013, 1015, 1017, 1018,
    1024
};

static int32_t fp_sin(uint32_t ang256) {
    uint32_t a = ang256 & 0xFFu;
    if (a < 64u)  return  sin_q64[a];
    if (a < 128u) return  sin_q64[128u - a];
    if (a < 192u) return -sin_q64[a - 128u];
    return -sin_q64[256u - a];
}

static int32_t fp_cos(uint32_t ang256) {
    return fp_sin(ang256 + 64u);
}

/* Compact 5x7 font (each row is 5 LSBs, top row first). */
static const uint8_t *glyph5x7(char c) {
    static const uint8_t g_sp[7]    = {0x00,0x00,0x00,0x00,0x00,0x00,0x00};
    static const uint8_t g_col[7]   = {0x00,0x04,0x04,0x00,0x04,0x04,0x00};
    static const uint8_t g_dot[7]   = {0x00,0x00,0x00,0x00,0x00,0x0C,0x0C};
    static const uint8_t g_dash[7]  = {0x00,0x00,0x00,0x1F,0x00,0x00,0x00};
    static const uint8_t g_slash[7] = {0x01,0x02,0x02,0x04,0x08,0x08,0x10};
    static const uint8_t g_lpar[7]  = {0x02,0x04,0x08,0x08,0x08,0x04,0x02};
    static const uint8_t g_rpar[7]  = {0x08,0x04,0x02,0x02,0x02,0x04,0x08};
    static const uint8_t g_excl[7]  = {0x04,0x04,0x04,0x04,0x04,0x00,0x04};
    static const uint8_t g_x[7]     = {0x00,0x00,0x11,0x0A,0x04,0x0A,0x11};
    static const uint8_t g_dig[10][7] = {
        {0x0E,0x11,0x13,0x15,0x19,0x11,0x0E}, /* 0 */
        {0x04,0x0C,0x04,0x04,0x04,0x04,0x0E}, /* 1 */
        {0x0E,0x11,0x01,0x06,0x08,0x10,0x1F}, /* 2 */
        {0x1F,0x02,0x04,0x02,0x01,0x11,0x0E}, /* 3 */
        {0x02,0x06,0x0A,0x12,0x1F,0x02,0x02}, /* 4 */
        {0x1F,0x10,0x1E,0x01,0x01,0x11,0x0E}, /* 5 */
        {0x06,0x08,0x10,0x1E,0x11,0x11,0x0E}, /* 6 */
        {0x1F,0x01,0x02,0x04,0x08,0x08,0x08}, /* 7 */
        {0x0E,0x11,0x11,0x0E,0x11,0x11,0x0E}, /* 8 */
        {0x0E,0x11,0x11,0x0F,0x01,0x02,0x0C}, /* 9 */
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
    if (c >= 'a' && c <= 'z') {
        if (c == 'x') return g_x;
        return g_az[c - 'a'];
    }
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

static void fill_rect(int x, int y, int w, int h, uint16_t col) {
    int ix, iy;
    if (x < 0) { w += x; x = 0; }
    if (y < 0) { h += y; y = 0; }
    if (x + w > FB_W) w = FB_W - x;
    if (y + h > FB_H) h = FB_H - y;
    for (iy = 0; iy < h; iy++) {
        uint16_t *row = BUF_BACK + (y + iy) * FB_STRIDE_PX + x;
        for (ix = 0; ix < w; ix++) {
            row[ix] = col;
        }
    }
}

static void draw_char(int x, int y, char c, uint16_t fg) {
    const uint8_t *g = glyph5x7(c);
    int r, b;
    for (r = 0; r < 7; r++) {
        uint8_t bits = g[r];
        uint16_t *row = BUF_BACK + (y + r) * FB_STRIDE_PX + x;
        for (b = 0; b < 5; b++) {
            if (bits & (1u << (4 - b))) {
                row[b] = fg;
            }
        }
    }
}

static void draw_str(int x, int y, const char *s, uint16_t fg) {
    while (*s) {
        draw_char(x, y, *s++, fg);
        x += 6;
    }
}

static void draw_hex32(int x, int y, uint32_t v, uint16_t fg) {
    static const char hx[] = "0123456789ABCDEF";
    char buf[9];
    int i;
    for (i = 0; i < 8; i++) {
        buf[i] = hx[(v >> ((7 - i) * 4)) & 0xFu];
    }
    buf[8] = '\0';
    draw_str(x, y, buf, fg);
}

static void draw_hex16(int x, int y, uint16_t v, uint16_t fg) {
    static const char hx[] = "0123456789ABCDEF";
    char buf[5];
    int i;
    for (i = 0; i < 4; i++) {
        buf[i] = hx[(v >> ((3 - i) * 4)) & 0xFu];
    }
    buf[4] = '\0';
    draw_str(x, y, buf, fg);
}

static void draw_kv32(int x, int y, const char *lbl, uint32_t val, uint16_t lc, uint16_t vc) {
    draw_str(x, y, lbl, lc);
    draw_hex32(x + 28, y, val, vc);
}

static void copy_words(uint32_t *dst, const uint32_t *src, uint32_t count) {
    uint32_t i;
    for (i = 0; i < count; i++) {
        dst[i] = src[i];
    }
}

/* 8x8 DOOM-style mini-map for the integer DDA raycaster preview. */
static const uint8_t ray_map[8][8] = {
    {1,1,1,1,1,1,1,1},
    {1,0,0,0,0,0,0,1},
    {1,0,2,0,0,3,0,1},
    {1,0,0,0,0,0,0,1},
    {1,0,0,4,0,0,0,1},
    {1,0,2,0,0,3,0,1},
    {1,0,0,0,0,0,0,1},
    {1,1,1,1,1,1,1,1},
};

/* Renders a 192x140 integer raycaster preview at (ox, oy). */
static void render_raycaster(int ox, int oy, uint32_t frame) {
    const int rw = 192;
    const int rh = 140;
    const int half = rh / 2;

    /* Player gently orbits in 8.8 fixed point avoiding pillar at (3,4). */
    uint32_t ang = (frame * 2u) & 0xFFu;
    int32_t pos_x = (2 << 8) + 128 + ((fp_cos(ang + 64u) * 90) >> 10);
    int32_t pos_y = (3 << 8) + 128 + ((fp_sin(ang) * 200) >> 10);

    int32_t dir_x = fp_cos(ang); /* *1024 */
    int32_t dir_y = fp_sin(ang);
    /* Camera plane perpendicular to dir, FOV ~66 deg (scale ~0.66). */
    int32_t plane_x = (-dir_y * 676) >> 10;
    int32_t plane_y = ( dir_x * 676) >> 10;

    int x;
    for (x = 0; x < rw; x += 2) {
        /* cam_x in [-1024, +1024] */
        int32_t cam_x = (int32_t)udiv32((uint32_t)(x * 2048), (uint32_t)rw) - 1024;
        int32_t ray_dx = dir_x + ((plane_x * cam_x) >> 10);
        int32_t ray_dy = dir_y + ((plane_y * cam_x) >> 10);

        int map_x = pos_x >> 8;
        int map_y = pos_y >> 8;

        uint32_t abs_dx = (ray_dx < 0) ? (uint32_t)(-ray_dx) : (uint32_t)ray_dx;
        uint32_t abs_dy = (ray_dy < 0) ? (uint32_t)(-ray_dy) : (uint32_t)ray_dy;
        uint32_t delta_x = (abs_dx == 0u) ? 0x00FFFFFFu : udiv32(1024u << 8, abs_dx);
        uint32_t delta_y = (abs_dy == 0u) ? 0x00FFFFFFu : udiv32(1024u << 8, abs_dy);

        int step_x, step_y;
        uint32_t side_x, side_y;
        if (ray_dx < 0) {
            step_x = -1;
            side_x = ((uint32_t)(pos_x - (map_x << 8)) * delta_x) >> 8;
        } else {
            step_x = 1;
            side_x = ((uint32_t)(((map_x + 1) << 8) - pos_x) * delta_x) >> 8;
        }
        if (ray_dy < 0) {
            step_y = -1;
            side_y = ((uint32_t)(pos_y - (map_y << 8)) * delta_y) >> 8;
        } else {
            step_y = 1;
            side_y = ((uint32_t)(((map_y + 1) << 8) - pos_y) * delta_y) >> 8;
        }

        int hit = 0, side = 0, steps = 0;
        uint8_t tile = 1;
        while (!hit && steps < 16) {
            steps++;
            if (side_x < side_y) {
                side_x += delta_x;
                map_x += step_x;
                side = 0;
            } else {
                side_y += delta_y;
                map_y += step_y;
                side = 1;
            }
            if (map_x < 0 || map_x >= 8 || map_y < 0 || map_y >= 8) {
                tile = 1;
                hit = 1;
            } else if (ray_map[map_y][map_x] != 0) {
                tile = ray_map[map_y][map_x];
                hit = 1;
            }
        }

        uint32_t dist = side ? (side_y - delta_y) : (side_x - delta_x);
        if (dist < 48u) dist = 48u;
        int line_h = (int)udiv32((uint32_t)(rh << 8), dist);
        if (line_h > rh) line_h = rh;
        int y0 = half - (line_h >> 1);
        int y1 = half + (line_h >> 1);

        /* Distance + side shading in RGB565. */
        uint32_t shade = (dist > 1400u) ? 40u : (255u - udiv32(dist * 215u, 1400u));
        if (side) shade = (shade * 3u) >> 2;
        uint16_t wcol;
        if (tile == 1)      wcol = RGB565(shade, (shade * 3u) >> 2, (shade * 3u) >> 2);
        else if (tile == 2) wcol = RGB565(shade, shade >> 2, shade >> 2);
        else if (tile == 3) wcol = RGB565(shade >> 2, shade, shade >> 2);
        else                wcol = RGB565(shade, shade, shade >> 2);

        int y;
        for (y = 0; y < rh; y++) {
            uint16_t c = (y < y0) ? COL_CEIL : ((y >= y1) ? COL_FLOOR : wcol);
            uint16_t *p = BUF_BACK + (oy + y) * FB_STRIDE_PX + ox + x;
            p[0] = c;
            p[1] = c;
        }
    }
    /* Crisp viewport border */
    fill_rect(ox, oy, rw, 1, COL_BORDER);
    fill_rect(ox, oy + rh - 1, rw, 1, COL_BORDER);
    fill_rect(ox, oy, 1, rh, COL_BORDER);
    fill_rect(ox + rw - 1, oy, 1, rh, COL_BORDER);
}

static void draw_doom_brackets(void) {
    /* 320x200 DOOM viewport centered at (40, 20)..(359, 219). */
    const int x0 = 40, y0 = 20, x1 = 359, y1 = 219;
    fill_rect(x0, y0, 12, 1, COL_YELLOW);
    fill_rect(x0, y0, 1, 12, COL_YELLOW);
    fill_rect(x1 - 11, y0, 12, 1, COL_YELLOW);
    fill_rect(x1, y0, 1, 12, COL_YELLOW);
    fill_rect(x0, y1, 12, 1, COL_YELLOW);
    fill_rect(x0, y1 - 11, 1, 12, COL_YELLOW);
    fill_rect(x1 - 11, y1, 12, 1, COL_YELLOW);
    fill_rect(x1, y1 - 11, 1, 12, COL_YELLOW);
}

static void subarom_soft_reload(void) {
    *(volatile uint32_t *)0x80016800u = 0u;
    *(volatile uint32_t *)0xA0016800u = 0u;
    *(volatile uint32_t *)0x800E4400u = 0xAA551234u;
    *(volatile uint32_t *)0xA00E4400u = 0xAA551234u;
    /* Stop feeding PIOE14 so IC106's 300ms watchdog triggers reset + DVD reload. */
    for (;;) {
        __asm__ volatile("nop");
    }
}

static void subarom_playground(void) {
    static const uint16_t bars[8] = {
        COL_RED, COL_GREEN, COL_BLUE, COL_WHITE,
        COL_YELLOW, COL_CYAN, COL_MAGENTA, COL_BLACK
    };
    static const char *const bar_names[8] = {
        "RED", "GRN", "BLU", "WHT", "YEL", "CYN", "MAG", "BLK"
    };

    uint32_t l_en = *GIOS_LEN;
    uint32_t l_regs[8];
    uint32_t cr0  = *MMIO_CRTC_00;
    uint32_t cr20 = *MMIO_CRTC_20;
    uint32_t cr30 = *MMIO_CRTC_30;
    uint32_t s64_0 = *(volatile uint32_t *)0xA0400000u;
    uint32_t s64_1 = *(volatile uint32_t *)0xA1800000u;
    uint32_t s64_2 = *(volatile uint32_t *)0xA2000000u;
    uint32_t s64_3 = *(volatile uint32_t *)0xA3800000u;
    uint32_t targets[2];
    int n_targets = 0;
    int i;

    feed_watchdog();
    for (i = 0; i < 8; i++) {
        l_regs[i] = GIOS_LREGS[i];
    }

    /* Collect up to 2 unique uncached VRAM targets (always include 0xA3100000). */
    targets[n_targets++] = VRAM_DEFAULT0;
    for (i = 0; i < 8 && n_targets < 2; i++) {
        uint32_t v = l_regs[i];
        uint32_t off = v & 0x003FFFFFu;
        if (v != 0u && off <= 0x003C0000u && (off & 0xFFFu) == 0u) {
            uint32_t cand = VRAM_BASE_MASK | off;
            if (cand != targets[0]) {
                targets[n_targets++] = cand;
            }
        }
    }
    if (n_targets < 2) {
        targets[n_targets++] = VRAM_DEFAULT1;
    }
    (void)cr20;
    (void)s64_1;
    (void)s64_2;

    /* Back up original VRAM content into b=03 scratch buffers. */
    copy_words(BUF_BACKUP0, (const uint32_t *)targets[0], FB_WORDS);
    feed_watchdog();
    if (n_targets > 1) {
        copy_words(BUF_BACKUP1, (const uint32_t *)targets[1], FB_WORDS);
    }
    feed_watchdog();

    /* Static background chrome into cached backbuffer. */
    fill_rect(0, 0, FB_W, FB_H, COL_DKBG);
    fill_rect(0, 0, FB_W, 18, COL_HEADER);
    draw_str(6, 5, "SUBAROM TEST 2  FVZ201ELF2", COL_WHITE);

    /* 8 RGB565 color test bars (y=20..44). */
    for (i = 0; i < 8; i++) {
        int bx = 4 + i * 49;
        fill_rect(bx, 20, 48, 22, bars[i]);
        draw_str(bx + 15, 28, bar_names[i], (bars[i] == COL_WHITE || bars[i] == COL_YELLOW || bars[i] == COL_CYAN) ? COL_BLACK : COL_WHITE);
    }

    /* Telemetry panel background. */
    fill_rect(206, 48, 190, 144, COL_PANEL);
    fill_rect(206, 48, 190, 1, COL_BORDER);
    fill_rect(206, 191, 190, 1, COL_BORDER);
    fill_rect(206, 48, 1, 144, COL_BORDER);
    fill_rect(395, 48, 1, 144, COL_BORDER);

    draw_str(212, 53, "TELEMETRY (64MB)", COL_YELLOW);
    draw_kv32(212,  75, "LEN:", l_en,      COL_CYAN,  COL_WHITE);
    draw_kv32(212,  86, "L0 :", l_regs[0], COL_CYAN,  COL_WHITE);
    draw_kv32(212,  97, "L1 :", l_regs[1], COL_CYAN,  COL_WHITE);
    draw_kv32(212, 108, "L2 :", l_regs[2], COL_CYAN,  COL_WHITE);
    draw_kv32(212, 119, "CR0:", cr0,       COL_CYAN,  COL_WHITE);
    draw_kv32(212, 130, "C30:", cr30,      COL_CYAN,  COL_WHITE);
    draw_kv32(212, 163, "FB0:", targets[0],COL_CYAN,  COL_GREEN);
    draw_kv32(212, 174, "S64:", (s64_0 ^ s64_1 ^ s64_2 ^ s64_3), COL_CYAN, COL_WHITE);

    uint32_t prev_cnt = read_cp0_count();
    uint32_t frame;
    for (frame = 0; frame < TOTAL_FRAMES; frame++) {
        uint32_t now_cnt = read_cp0_count();
        uint32_t dt = now_cnt - prev_cnt;
        prev_cnt = now_cnt;

        feed_watchdog();

        /* Header frame counter */
        fill_rect(310, 4, 84, 10, COL_HEADER);
        draw_str(312, 5, "FRM:", COL_YELLOW);
        draw_hex16(338, 5, (uint16_t)frame, COL_WHITE);

        /* Live 3D DDA raycaster */
        render_raycaster(8, 50, frame);

        /* Live telemetry fields */
        fill_rect(240, 64, 150, 10, COL_PANEL);
        draw_str(212, 64, "CNT:", COL_CYAN);
        draw_hex32(240, 64, now_cnt, COL_GREEN);
        draw_str(296, 64, "DT:", COL_CYAN);
        draw_hex16(316, 64, (uint16_t)(dt >> 4), COL_WHITE);

        fill_rect(240, 141, 150, 21, COL_PANEL);
        draw_kv32(212, 141, "SW0:", *SWM_W0, COL_CYAN, COL_YELLOW);
        draw_kv32(212, 152, "SW1:", *SWM_W1, COL_CYAN, COL_YELLOW);
        draw_str(296, 152, "P:", COL_CYAN);
        draw_hex16(310, 152, *MMIO_PIOE_DATA, COL_GREEN);
        (void)SWM_W2;
        (void)SWM_W3;

        /* 320x200 DOOM frame corner brackets */
        draw_doom_brackets();

        /* Footer & auto-exit progress bar */
        fill_rect(0, 198, FB_W, 42, COL_DKBG);
        draw_str(8, 204, "320x200 DOOM FRAME / AUTO EXIT", COL_GRAY);
        fill_rect(8, 218, 384, 10, COL_PANEL);
        fill_rect(9, 219, (int)udiv32((frame + 1u) * 382u, TOTAL_FRAMES), 8, COL_GREEN);

        /* Push full backbuffer to active VRAM targets */
        copy_words((uint32_t *)targets[0], BUF_BACK32, FB_WORDS);
        feed_watchdog();
        if (n_targets > 1) {
            copy_words((uint32_t *)targets[1], BUF_BACK32, FB_WORDS);
        }
        feed_watchdog();
    }

    /* Restore original VRAM so Enter Diag PIN returns cleanly. */
    copy_words((uint32_t *)targets[0], BUF_BACKUP0, FB_WORDS);
    feed_watchdog();
    if (n_targets > 1) {
        copy_words((uint32_t *)targets[1], BUF_BACKUP1, FB_WORDS);
    }
    feed_watchdog();
}

static int eq6(const char *s, const char *lit) {
    int i;
    for (i = 0; i < 6; i++) {
        if (s[i] != lit[i]) return 0;
    }
    return 1;
}

/*
 * Entry 0x80400008: VERSION "0910" hook.
 * Reads our entry instruction at 0x80400000 (proving b=03 KSEG0 is mapped/readable)
 * and dynamically computes 0x4D4F4F44 ("DOOM" LE) to display on VERSION.
 */
uint32_t subarom_version_hook(void) {
    uint32_t sig = *(volatile uint32_t *)0x80400000u;
    uint32_t mix = (sig ^ sig);
    return (0x4D4F4F44u | mix);
}

/*
 * Entry 0x80400000: Enter Diag PIN hook (replaces jal 0x4C406DD4).
 * Returns 0 on match (opens factory ON-SCREEN DIAGNOSTICS), 1 otherwise.
 */
uint32_t subarom_pin_hook(uint32_t a0, uint32_t a1, const char *expected, const char *typed) {
    (void)a0;
    (void)a1;
    if (eq6(typed, "666666")) {
        subarom_playground();
        return 1u;
    }
    if (eq6(typed, "999999")) {
        subarom_soft_reload();
        return 1u;
    }
    return eq6(expected, typed) ? 0u : 1u;
}
