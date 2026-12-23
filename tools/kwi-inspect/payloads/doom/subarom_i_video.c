/*
 * Native 8-bit indexed CLUT video backend for SubaROM DOOM.
 * Replaces upstream doomgeneric i_video.c so DOOM's native 256-color PLAYPAL
 * maps 1:1 onto the Kenwood/DENSO hardware CLUTs (0xAF0F8000..0xAF0F9800).
 */
#include "config.h"
#include "v_video.h"
#include "m_argv.h"
#include "d_event.h"
#include "d_main.h"
#include "i_video.h"
#include "i_system.h"
#include "z_zone.h"
#include "doomkeys.h"
#include "doomgeneric.h"
#include "tables.h"

#include <stdbool.h>
#include <stdlib.h>
#include <string.h>
#include <limits.h>

extern void subarom_set_palette(const uint8_t rgb256[768]);
extern void subarom_present_frame(const uint8_t *fb320x200);
extern void I_GetEvent(void);
extern void I_InitInput(void);

byte *I_VideoBuffer = NULL;
boolean screensaver_mode = false;
boolean screenvisible = true;
float mouse_acceleration = 2.0f;
int mouse_threshold = 10;
int usegamma = 0;
int usemouse = 0;
int fb_scaling = 1;

static uint8_t g_cur_pal[768];

void I_InitGraphics(void) {
    I_VideoBuffer = (byte *)Z_Malloc(SCREENWIDTH * SCREENHEIGHT, PU_STATIC, NULL);
    memset(I_VideoBuffer, 0, SCREENWIDTH * SCREENHEIGHT);
    screenvisible = true;
    I_InitInput();
}

void I_ShutdownGraphics(void) {
    if (I_VideoBuffer) {
        Z_Free(I_VideoBuffer);
        I_VideoBuffer = NULL;
    }
}

void I_StartFrame(void) {
}

void I_StartTic(void) {
    I_GetEvent();
}

void I_UpdateNoBlit(void) {
}

void I_FinishUpdate(void) {
    if (I_VideoBuffer) {
        subarom_present_frame(I_VideoBuffer);
    }
}

void I_ReadScreen(byte *scr) {
    if (I_VideoBuffer) {
        memcpy(scr, I_VideoBuffer, SCREENWIDTH * SCREENHEIGHT);
    }
}

void I_SetPalette(byte *palette) {
    int i;
    for (i = 0; i < 256; i++) {
        g_cur_pal[i * 3 + 0] = gammatable[usegamma][palette[i * 3 + 0]];
        g_cur_pal[i * 3 + 1] = gammatable[usegamma][palette[i * 3 + 1]];
        g_cur_pal[i * 3 + 2] = gammatable[usegamma][palette[i * 3 + 2]];
    }
    subarom_set_palette(g_cur_pal);
}

int I_GetPaletteIndex(int r, int g, int b) {
    int best = 0;
    int best_diff = INT_MAX;
    int i;
    for (i = 0; i < 256; i++) {
        int dr = r - (int)g_cur_pal[i * 3 + 0];
        int dg = g - (int)g_cur_pal[i * 3 + 1];
        int db = b - (int)g_cur_pal[i * 3 + 2];
        int diff = dr * dr + dg * dg + db * db;
        if (diff < best_diff) {
            best_diff = diff;
            best = i;
            if (diff == 0) break;
        }
    }
    return best;
}

void I_BeginRead(void) {
}

void I_EndRead(void) {
}

void I_SetWindowTitle(char *title) {
    DG_SetWindowTitle(title);
}

void I_GraphicsCheckCommandLine(void) {
}

void I_SetGrabMouseCallback(grabmouse_callback_t func) {
    (void)func;
}

void I_EnableLoadingDisk(void) {
}

void I_BindVideoVariables(void) {
}

void I_DisplayFPSDots(boolean dots_on) {
    (void)dots_on;
}

void I_CheckIsScreensaver(void) {
}
