/*
 * Native CORE1 12-bit DOUT0 Ping-Pong DMA Sound Driver for SubaROM DOOM.
 * Replaces upstream doomgeneric i_sound.c (zero SDL, zero FPU, zero interrupts).
 *
 * Verified hardware registers from KN24 (IO_ASIC @ fw+0x87000):
 *   - DOUT0 DAC data   : 0xAF000480 (16-bit, 12-bit unsigned PCM 0x0000..0x0FFF, mid=0x0800)
 *   - DMA Ch0 buf0     : 0xAF080400 (physical 0x02D00000)
 *   - DMA Ch0 zero     : 0xAF080408 (0)
 *   - DMA Ch0 buf1     : 0xAF080600 (physical 0x02D01000)
 *   - DMA Ch0 count    : 0xAF080700 (512 samples/half-buffer -> ~46.4 ms @ 11,025 Hz)
 *   - DMA Ch0 ctrl/stat: 0xAF080680 (0x8580 = 16-bit Mem->DOUT0 ping-pong; bit 0x0800 = active half)
 *   - Timer 0 period   : 0xAF000280 (87 -> 959,160 / 87 = 11,024.83 Hz)
 *   - Timer 0 half     : 0xAF000290 (43)
 *   - Timer 0 prescaler: 0xAF0002A0 (0)
 *
 * Safety: PIOC (0xAF0000C0/0xAF0000C2) is intentionally NOT modified.
 */
#include "config.h"
#include "doomtype.h"
#include "i_sound.h"
#include "m_argv.h"
#include "m_config.h"
#include "w_wad.h"
#include "z_zone.h"

#include <stdint.h>
#include <stddef.h>
#include <string.h>
#include <stdio.h>

#define SUBAROM_SND_RATE      11025u
#define SUBAROM_DMA_SAMPLES   512u
#define SUBAROM_MAX_CHANNELS  8
#define SUBAROM_DAC_MID       0x0800

#ifndef SUBAROM_HOST_TEST
#define MMIO_DOUT0_DATA       ((volatile uint16_t *)0xAF000480u)
#define MMIO_TMR0_PERIOD      ((volatile uint16_t *)0xAF000280u)
#define MMIO_TMR0_HALF        ((volatile uint16_t *)0xAF000290u)
#define MMIO_TMR0_PRESC       ((volatile uint8_t  *)0xAF0002A0u)

#define MMIO_DMA0_BUF0        ((volatile uint32_t *)0xAF080400u)
#define MMIO_DMA0_ZERO        ((volatile uint32_t *)0xAF080408u)
#define MMIO_DMA0_BUF1        ((volatile uint32_t *)0xAF080600u)
#define MMIO_DMA0_COUNT       ((volatile uint32_t *)0xAF080700u)
#define MMIO_DMA0_CTRL        ((volatile uint32_t *)0xAF080680u)

#define DMA0_BUF0_UNCACHED    ((volatile uint16_t *)0xA2D00000u)
#define DMA0_BUF1_UNCACHED    ((volatile uint16_t *)0xA2D01000u)
#define DMA0_BUF0_PHYS        0x02D00000u
#define DMA0_BUF1_PHYS        0x02D01000u

#define DMA0_CTRL_PINGPONG    0x8580u
#define DMA0_STAT_HALF_BIT    0x0800u
#endif

/* Public sound config variables referenced by doomgeneric */
int snd_samplerate = (int)SUBAROM_SND_RATE;
int snd_cachesize = 4 * 1024 * 1024;
int snd_maxslicetime_ms = 46;
char *snd_musiccmd = "";
int snd_musicdevice = SNDDEVICE_NONE;
int snd_sfxdevice = SNDDEVICE_SB;

static int snd_sbport = 0;
static int snd_sbirq = 0;
static int snd_sbdma = 0;
static int snd_mport = 0;

typedef struct {
    int            active;
    const uint8_t *samples;
    uint32_t       len;
    uint32_t       pos_fp;   /* 16.16 fixed-point sample index */
    uint32_t       step_fp;  /* 16.16 fixed-point step per 11,025 Hz output sample */
    int            vol;      /* 0..127 */
} snd_chan_t;

static snd_chan_t g_ch[SUBAROM_MAX_CHANNELS];
static boolean g_use_sfx_prefix = true;
static int g_sound_inited = 0;
static int g_last_half = 0;
static uint32_t g_sound_starts = 0;

#ifdef SUBAROM_HOST_TEST
static uint16_t g_host_pcm[SUBAROM_DMA_SAMPLES];
static uint32_t g_host_nonzero_total = 0;

uint32_t subarom_host_sound_nonzero(void) {
    return g_host_nonzero_total;
}

uint32_t subarom_host_sound_starts(void) {
    return g_sound_starts;
}
#endif

static void fill_silence(volatile uint16_t *dst, uint32_t count) {
    uint32_t i;
    for (i = 0; i < count; i++) {
        dst[i] = (uint16_t)SUBAROM_DAC_MID;
    }
}

static void fill_startup_chime(volatile uint16_t *dst, uint32_t count) {
    /* Pure-integer 440 Hz -> 660 Hz two-tone chime (12-bit unsigned around 0x0800) */
    uint32_t i;
    uint32_t phase = 0;
    uint32_t half = count / 2u;
    for (i = 0; i < count; i++) {
        uint32_t freq = (i < half) ? 440u : 660u;
        uint32_t tri;
        int32_t val;
        phase = (phase + freq) % SUBAROM_SND_RATE;
        /* Triangle wave in [-512, +511] */
        if (phase < (SUBAROM_SND_RATE / 2u)) {
            tri = (phase * 1024u) / (SUBAROM_SND_RATE / 2u);
        } else {
            tri = ((SUBAROM_SND_RATE - phase) * 1024u) / (SUBAROM_SND_RATE / 2u);
        }
        val = SUBAROM_DAC_MID + ((int32_t)tri - 512);
        if (val < 0) val = 0;
        if (val > 4095) val = 4095;
        dst[i] = (uint16_t)val;
    }
}

static void mix_block(volatile uint16_t *dst, uint32_t count) {
    uint32_t i;
    int c;
#ifdef SUBAROM_HOST_TEST
    uint32_t nz = 0;
#endif
    for (i = 0; i < count; i++) {
        int32_t acc = 0;
        for (c = 0; c < SUBAROM_MAX_CHANNELS; c++) {
            snd_chan_t *ch = &g_ch[c];
            uint32_t idx;
            int32_t s;
            if (!ch->active) {
                continue;
            }
            idx = ch->pos_fp >> 16;
            if (idx >= ch->len) {
                ch->active = 0;
                continue;
            }
            s = (int32_t)ch->samples[idx] - 128;
            acc += s * ch->vol;
            ch->pos_fp += ch->step_fp;
        }
        /* Single max-vol sample: 127*127 = 16,129 -> >>3 = 2,016 (fits 12-bit +/-2047) */
        {
            int32_t out = SUBAROM_DAC_MID + (acc >> 3);
            if (out < 0) out = 0;
            if (out > 4095) out = 4095;
            dst[i] = (uint16_t)out;
#ifdef SUBAROM_HOST_TEST
            if (out != SUBAROM_DAC_MID) {
                nz++;
            }
#endif
        }
    }
#ifdef SUBAROM_HOST_TEST
    g_host_nonzero_total += nz;
#endif
}

static void hw_sound_init(void) {
#ifndef SUBAROM_HOST_TEST
    fill_startup_chime(DMA0_BUF0_UNCACHED, SUBAROM_DMA_SAMPLES);
    fill_silence(DMA0_BUF1_UNCACHED, SUBAROM_DMA_SAMPLES);

    *MMIO_DOUT0_DATA = (uint16_t)SUBAROM_DAC_MID;

    /* Timer 0 sample clock: 959,160 Hz / 87 = 11,024.83 Hz */
    *MMIO_TMR0_PRESC  = 0u;
    *MMIO_TMR0_HALF   = 43u;
    *MMIO_TMR0_PERIOD = 87u;

    /* Ping-pong DMA Ch 0 -> DOUT0 */
    *MMIO_DMA0_BUF0  = DMA0_BUF0_PHYS;
    *MMIO_DMA0_ZERO  = 0u;
    *MMIO_DMA0_BUF1  = DMA0_BUF1_PHYS;
    *MMIO_DMA0_COUNT = SUBAROM_DMA_SAMPLES;
    *MMIO_DMA0_CTRL  = DMA0_CTRL_PINGPONG;

    g_last_half = ((*MMIO_DMA0_CTRL) & DMA0_STAT_HALF_BIT) ? 1 : 0;
#else
    fill_startup_chime(g_host_pcm, SUBAROM_DMA_SAMPLES);
    g_last_half = 0;
#endif
}

void subarom_sound_poll(void) {
    if (!g_sound_inited) {
        return;
    }
#ifndef SUBAROM_HOST_TEST
    {
        uint32_t st = *MMIO_DMA0_CTRL;
        int cur_half = (st & DMA0_STAT_HALF_BIT) ? 1 : 0;
        if (cur_half != g_last_half) {
            volatile uint16_t *done_buf = (g_last_half == 0)
                ? DMA0_BUF0_UNCACHED
                : DMA0_BUF1_UNCACHED;
            mix_block(done_buf, SUBAROM_DMA_SAMPLES);
            g_last_half = cur_half;
        }
    }
#else
    mix_block(g_host_pcm, SUBAROM_DMA_SAMPLES);
#endif
}

static void CheckVolumeSeparation(int *vol, int *sep) {
    if (*sep < 0) *sep = 0;
    else if (*sep > 254) *sep = 254;
    if (*vol < 0) *vol = 0;
    else if (*vol > 127) *vol = 127;
}

void I_InitSound(boolean use_sfx_prefix) {
    int i;
    g_use_sfx_prefix = use_sfx_prefix;
    for (i = 0; i < SUBAROM_MAX_CHANNELS; i++) {
        g_ch[i].active = 0;
        g_ch[i].samples = NULL;
        g_ch[i].len = 0;
        g_ch[i].pos_fp = 0;
        g_ch[i].step_fp = 65536u;
        g_ch[i].vol = 0;
    }
    if (M_CheckParm("-nosound") > 0 || M_CheckParm("-nosfx") > 0) {
        g_sound_inited = 0;
        return;
    }
    hw_sound_init();
    g_sound_inited = 1;
}

void I_ShutdownSound(void) {
    int i;
    for (i = 0; i < SUBAROM_MAX_CHANNELS; i++) {
        g_ch[i].active = 0;
    }
    g_sound_inited = 0;
#ifndef SUBAROM_HOST_TEST
    *MMIO_DOUT0_DATA = (uint16_t)SUBAROM_DAC_MID;
#endif
}

int I_GetSfxLumpNum(sfxinfo_t *sfxinfo) {
    char namebuf[9];
    const char *base;
    if (!sfxinfo) {
        return -1;
    }
    if (sfxinfo->link != NULL) {
        sfxinfo = sfxinfo->link;
    }
    base = sfxinfo->name;
    if (g_use_sfx_prefix) {
        snprintf(namebuf, sizeof(namebuf), "ds%s", base);
    } else {
        snprintf(namebuf, sizeof(namebuf), "%s", base);
    }
    return W_CheckNumForName(namebuf);
}

void I_UpdateSound(void) {
    subarom_sound_poll();
}

void I_UpdateSoundParams(int channel, int vol, int sep) {
    if (channel < 0 || channel >= SUBAROM_MAX_CHANNELS) {
        return;
    }
    CheckVolumeSeparation(&vol, &sep);
    g_ch[channel].vol = vol;
}

int I_StartSound(sfxinfo_t *sfxinfo, int channel, int vol, int sep) {
    int lumpnum;
    int lumplen;
    uint8_t *data;
    uint32_t rate;
    uint32_t len;

    if (!g_sound_inited || !sfxinfo) {
        return -1;
    }
    if (channel < 0 || channel >= SUBAROM_MAX_CHANNELS) {
        return -1;
    }
    CheckVolumeSeparation(&vol, &sep);

    if (sfxinfo->link != NULL) {
        sfxinfo = sfxinfo->link;
    }
    lumpnum = sfxinfo->lumpnum;
    if (lumpnum < 0) {
        lumpnum = I_GetSfxLumpNum(sfxinfo);
        sfxinfo->lumpnum = lumpnum;
    }
    if (lumpnum < 0) {
        return -1;
    }

    lumplen = W_LumpLength((unsigned int)lumpnum);
    if (lumplen < 8) {
        return -1;
    }
    data = (uint8_t *)W_CacheLumpNum(lumpnum, PU_STATIC);
    if (!data) {
        return -1;
    }

    /* Standard DMX SFX header: uint16 format=3, uint16 samplerate, uint32 length */
    if (data[0] != 0x03u || data[1] != 0x00u) {
        return -1;
    }
    rate = ((uint32_t)data[3] << 8) | (uint32_t)data[2];
    len  = ((uint32_t)data[7] << 24) | ((uint32_t)data[6] << 16)
         | ((uint32_t)data[5] << 8)  |  (uint32_t)data[4];

    if (len > (uint32_t)(lumplen - 8) || len <= 48u) {
        return -1;
    }
    if (rate == 0u) {
        rate = SUBAROM_SND_RATE;
    }
    if (rate > 65535u) {
        rate = 65535u;
    }

    /* Skip DMX's 16 leading and 16 trailing padding bytes */
    g_ch[channel].samples = data + 8 + 16;
    g_ch[channel].len     = len - 32u;
    g_ch[channel].pos_fp  = 0u;
    g_ch[channel].step_fp = (rate << 16) / SUBAROM_SND_RATE;
    g_ch[channel].vol     = vol;
    g_ch[channel].active  = 1;
    g_sound_starts++;
    return channel;
}

void I_StopSound(int channel) {
    if (channel >= 0 && channel < SUBAROM_MAX_CHANNELS) {
        g_ch[channel].active = 0;
    }
}

boolean I_SoundIsPlaying(int channel) {
    if (channel >= 0 && channel < SUBAROM_MAX_CHANNELS) {
        return g_ch[channel].active ? true : false;
    }
    return false;
}

void I_PrecacheSounds(sfxinfo_t *sounds, int num_sounds) {
    (void)sounds;
    (void)num_sounds;
}

/* Music stubs (FM/MIDI synth not implemented yet) */
void I_InitMusic(void) {}
void I_ShutdownMusic(void) {}
void I_SetMusicVolume(int volume) { (void)volume; }
void I_PauseSong(void) {}
void I_ResumeSong(void) {}
void *I_RegisterSong(void *data, int len) { (void)data; (void)len; return NULL; }
void I_UnRegisterSong(void *handle) { (void)handle; }
void I_PlaySong(void *handle, boolean looping) { (void)handle; (void)looping; }
void I_StopSong(void) {}
boolean I_MusicIsPlaying(void) { return false; }

void I_BindSoundVariables(void) {
    M_BindVariable("snd_musicdevice",     &snd_musicdevice);
    M_BindVariable("snd_sfxdevice",       &snd_sfxdevice);
    M_BindVariable("snd_sbport",          &snd_sbport);
    M_BindVariable("snd_sbirq",           &snd_sbirq);
    M_BindVariable("snd_sbdma",           &snd_sbdma);
    M_BindVariable("snd_mport",           &snd_mport);
    M_BindVariable("snd_maxslicetime_ms", &snd_maxslicetime_ms);
    M_BindVariable("snd_musiccmd",        &snd_musiccmd);
    M_BindVariable("snd_samplerate",      &snd_samplerate);
    M_BindVariable("snd_cachesize",       &snd_cachesize);
}
