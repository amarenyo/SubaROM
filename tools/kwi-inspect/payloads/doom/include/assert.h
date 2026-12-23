#ifndef _SUBAROM_ASSERT_H
#define _SUBAROM_ASSERT_H
void subarom_fatal(const char *msg);
#define assert(expr) do { if (!(expr)) subarom_fatal("ASSERT FAILED: " #expr); } while (0)
#endif
