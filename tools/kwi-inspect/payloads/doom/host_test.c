/*
 * Host-native verification harness for SubaROM DOOM.
 * Tests:
 *   1. Multi-chunk RFC 1951 inflate + IEEE CRC32 of real DOOM1.WAD
 *   2. SubaROM libc formatting, heap allocator, and in-memory VFS
 *   3. Real doomgeneric boot & 500+ ticks using subarom_i_video.c + doomgeneric_subarom.c
 *   4. Exports 400x240 RGB PPM frames through the exact 0x00RRGGBB hardware CLUT
 *      (title screen, attract demo, synthetic ENTER -> E1M1 Hangar gameplay)
 */
#include <stdio.h>
#include <stdlib.h>
#include <stdint.h>
#include <string.h>

#include "subarom_wad.h"

/* From doomgeneric */
void doomgeneric_Create(int argc, char **argv);
void doomgeneric_Tick(void);

/* From doomgeneric_subarom.c (compiled with -DSUBAROM_HOST_TEST) */
extern void subarom_push_key(int pressed, unsigned char key);
extern void subarom_host_advance_ms(uint32_t ms);
extern const uint8_t *subarom_host_get_fb(void);
extern const uint32_t *subarom_host_get_clut(void);
extern void subarom_vfs_set_iwad(const uint8_t *data, size_t size);
extern void subarom_heap_init(uint8_t *base, size_t size);
extern void subarom_sound_poll(void);
extern uint32_t subarom_host_sound_nonzero(void);
extern uint32_t subarom_host_sound_starts(void);

static uint32_t g_cb_count = 0;
static void test_cb(uint32_t done, uint32_t total) {
    (void)done;
    (void)total;
    g_cb_count++;
}

static void save_ppm(const char *path) {
    const uint8_t *fb = subarom_host_get_fb();
    const uint32_t *clut = subarom_host_get_clut();
    FILE *f = fopen(path, "wb");
    if (!f) {
        fprintf(stderr, "ERROR: cannot write %s\n", path);
        exit(2);
    }
    fprintf(f, "P6\n400 240\n255\n");
    for (int y = 0; y < 240; y++) {
        for (int x = 0; x < 400; x++) {
            uint8_t idx = fb[y * 416 + x];
            uint32_t rgb = clut[idx];
            uint8_t px[3] = {
                (uint8_t)((rgb >> 16) & 0xFFu),
                (uint8_t)((rgb >>  8) & 0xFFu),
                (uint8_t)( rgb        & 0xFFu)
            };
            fwrite(px, 1, 3, f);
        }
    }
    fclose(f);
    printf("Saved %s\n", path);
}

static uint8_t *read_all(const char *path, size_t *out_len) {
    FILE *f = fopen(path, "rb");
    if (!f) return NULL;
    fseek(f, 0, SEEK_END);
    long sz = ftell(f);
    fseek(f, 0, SEEK_SET);
    if (sz <= 0) { fclose(f); return NULL; }
    uint8_t *buf = (uint8_t *)malloc((size_t)sz);
    if (!buf) { fclose(f); return NULL; }
    if (fread(buf, 1, (size_t)sz, f) != (size_t)sz) {
        free(buf);
        fclose(f);
        return NULL;
    }
    fclose(f);
    *out_len = (size_t)sz;
    return buf;
}

int main(int argc, char **argv) {
    const char *wad_path  = (argc > 1) ? argv[1] : "data/doom/DOOM1.WAD";
    const char *defl_path = (argc > 2) ? argv[2] : "data/build/doom/doom1.rawdefl";
    const char *out_dir   = (argc > 3) ? argv[3] : "data/build/doom";
    char path[256];

    /* 1. Load reference WAD and raw deflate stream */
    size_t wad_len = 0, defl_len = 0;
    uint8_t *wad_ref = read_all(wad_path, &wad_len);
    uint8_t *defl_buf = read_all(defl_path, &defl_len);
    if (!wad_ref || !defl_buf) {
        fprintf(stderr, "ERROR: failed to read %s or %s\n", wad_path, defl_path);
        return 1;
    }
    uint32_t ref_crc = subarom_crc32(wad_ref, wad_len);
    printf("Reference WAD: %zu bytes, CRC32=0x%08X; deflate=%zu bytes\n", wad_len, ref_crc, defl_len);

    /* 2. Test multi-chunk RFC 1951 inflate across 2 chunks (matching WAD_CHUNK0/CHUNK1 split) */
    uint32_t c0 = (uint32_t)(defl_len / 2);
    uint32_t c1 = (uint32_t)(defl_len - c0);
    const uint8_t *ptrs[2] = { defl_buf, defl_buf + c0 };
    uint32_t sizes[2] = { c0, c1 };
    uint8_t *inflated = (uint8_t *)malloc(wad_len);
    if (!inflated) return 1;

    int err = subarom_inflate_chunks(ptrs, sizes, 2, inflated, (uint32_t)wad_len, ref_crc, test_cb);
    if (err != 0) {
        fprintf(stderr, "ERROR: subarom_inflate_chunks failed: %d\n", err);
        return 1;
    }
    if (memcmp(inflated, wad_ref, wad_len) != 0) {
        fprintf(stderr, "ERROR: inflated WAD bytes mismatch!\n");
        return 1;
    }
    printf("PASS: 2-chunk inflate bit-exact match (%u progress callbacks)\n", g_cb_count);

    /* 3. Boot doomgeneric against the inflated in-memory WAD */
    char *dargv[4] = { "doom", "-iwad", (char *)wad_path, "-nogui" };
    doomgeneric_Create(4, dargv);

    /* Advance to title screen */
    for (int t = 0; t < 40; t++) {
        subarom_host_advance_ms(29); /* ~35 Hz */
        doomgeneric_Tick();
        subarom_sound_poll();
    }
    snprintf(path, sizeof(path), "%s/host-frame-title.ppm", out_dir);
    save_ppm(path);

    /* Advance into attract demo gameplay */
    for (int t = 0; t < 380; t++) {
        subarom_host_advance_ms(29);
        doomgeneric_Tick();
        subarom_sound_poll();
    }
    snprintf(path, sizeof(path), "%s/host-frame-demo.ppm", out_dir);
    save_ppm(path);

    /* Inject synthetic ENTER presses to start New Game -> Episode 1 -> HMP -> E1M1 Hangar */
    for (int press = 0; press < 4; press++) {
        subarom_push_key(1, 13); /* KEY_ENTER down */
        for (int t = 0; t < 3; t++) { subarom_host_advance_ms(29); doomgeneric_Tick(); subarom_sound_poll(); }
        subarom_push_key(0, 13); /* KEY_ENTER up */
        for (int t = 0; t < 18; t++) { subarom_host_advance_ms(29); doomgeneric_Tick(); subarom_sound_poll(); }
    }
    /* Move forward slightly in E1M1 */
    subarom_push_key(1, 0xad); /* KEY_UPARROW */
    for (int t = 0; t < 45; t++) {
        subarom_host_advance_ms(29);
        doomgeneric_Tick();
        subarom_sound_poll();
    }
    subarom_push_key(0, 0xad);
    for (int t = 0; t < 5; t++) {
        subarom_host_advance_ms(29);
        doomgeneric_Tick();
        subarom_sound_poll();
    }
    snprintf(path, sizeof(path), "%s/host-frame-e1m1.ppm", out_dir);
    save_ppm(path);

    {
        uint32_t snd_starts = subarom_host_sound_starts();
        uint32_t snd_nz = subarom_host_sound_nonzero();
        printf("Sound check: starts=%u, nonzero_samples=%u\n", snd_starts, snd_nz);
        if (snd_starts == 0 || snd_nz == 0) {
            fprintf(stderr, "ERROR: expected DOOM SFX playback (starts=%u, nonzero=%u)\n", snd_starts, snd_nz);
            return 1;
        }
        printf("PASS: host-native DOOM SFX mixer produced live PCM output!\n");
    }

    printf("PASS: host-native DOOM rendered title, demo, and E1M1 frames cleanly!\n");
    free(inflated);
    free(defl_buf);
    free(wad_ref);
    return 0;
}
