#ifndef SUBAROM_LIBC_H
#define SUBAROM_LIBC_H

#include <stdint.h>
#include <stddef.h>

void subarom_heap_init(uint8_t *base, size_t size);
void subarom_vfs_set_iwad(const uint8_t *data, size_t size);
void subarom_fatal(const char *msg);
void subarom_watchdog_feed(void);
void subarom_console_putc(char c);
size_t subarom_heap_used(void);

#endif /* SUBAROM_LIBC_H */
