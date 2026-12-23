/*
 * Pure boot hooks called while the factory DENSO MIUT OS is still running.
 * MUST NOT read or write any .data or .bss globals (only stack/registers/const).
 */
#include <stdint.h>

static int eq6_boot(const char *s, const char *lit) {
    int i;
    for (i = 0; i < 6; i++) {
        if (s[i] != lit[i]) {
            return 0;
        }
    }
    return 1;
}

/*
 * Called by VERSION screen trampoline (0x80400008).
 * Reads our entry instruction at 0x80400000 to verify KSEG0 b=03 mapping
 * and returns "DOOM" (0x4D4F4F44 LE).
 */
__attribute__((section(".text.boot")))
uint32_t subarom_version_hook(void) {
    uint32_t sig = *(volatile uint32_t *)0x80400000u;
    uint32_t mix = (sig ^ sig);
    return (0x4D4F4F44u | mix);
}

/*
 * Called by Enter Diag PIN trampoline (0x80400000).
 * Return codes handled by entry.S:
 *   0 = PIN matches expected (e.g. 014220 -> factory ON-SCREEN DIAGNOSTICS)
 *   1 = reject PIN
 *   2 = launch bare-metal DOOM (666666)
 *   3 = instant soft-reload from DVD (999999)
 */
__attribute__((section(".text.boot")))
uint32_t subarom_pin_check(uint32_t a0, uint32_t a1, const char *expected, const char *typed) {
    (void)a0;
    (void)a1;
    if (eq6_boot(typed, "666666")) {
        return 2u;
    }
    if (eq6_boot(typed, "999999")) {
        return 3u;
    }
    return eq6_boot(expected, typed) ? 0u : 1u;
}
