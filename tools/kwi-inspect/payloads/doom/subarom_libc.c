/*
 * Freestanding minimal libc + 8-byte aligned heap + in-memory WAD VFS for SubaROM DOOM.
 * Compiled identically for both MIPSEL target and Windows host verification tests
 * (on host, SUBAROM_HOST_TEST prefixes nothing; host_test.c links against it directly
 * or renames symbols to avoid clash with MSVCRT).
 */
#include "subarom_libc.h"
#include <stddef.h>
#include <stdint.h>
#include <stdarg.h>
#include <limits.h>
#include <errno.h>
#include <ctype.h>
#include <string.h>
#include <stdlib.h>
#include <stdio.h>
#include <math.h>
#include <time.h>
#include <unistd.h>
#include <sys/stat.h>
#include <sys/time.h>

int errno = 0;

/* ==================== Heap Allocator (8-byte aligned, coalescing) ==================== */

#define BLOCK_MAGIC_USED 0x55424D55u /* "UBMU" */
#define BLOCK_MAGIC_FREE 0x55424D46u /* "UBMF" */
#define ALIGN8(x) (((size_t)(x) + (size_t)7u) & ~(size_t)7u)

typedef struct heap_hdr {
    uint32_t magic;
    size_t   size;   /* usable bytes following header */
    struct heap_hdr *next;
    uint32_t pad;
} heap_hdr_t;

static heap_hdr_t *g_heap_head = NULL;
static size_t g_heap_total = 0;

void subarom_heap_init(uint8_t *base, size_t size) {
    uintptr_t start = ((uintptr_t)base + 7u) & ~(uintptr_t)7u;
    size_t trim = (size_t)(start - (uintptr_t)base);
    if (size <= trim + sizeof(heap_hdr_t) + 16u) {
        g_heap_head = NULL;
        g_heap_total = 0;
        return;
    }
    size -= trim;
    g_heap_head = (heap_hdr_t *)start;
    g_heap_head->magic = BLOCK_MAGIC_FREE;
    g_heap_head->size = (size - sizeof(heap_hdr_t)) & ~7u;
    g_heap_head->next = NULL;
    g_heap_head->pad = 0;
    g_heap_total = g_heap_head->size;
}

size_t subarom_heap_used(void) {
    size_t used = 0;
    heap_hdr_t *cur = g_heap_head;
    while (cur) {
        if (cur->magic == BLOCK_MAGIC_USED) {
            used += cur->size;
        }
        cur = cur->next;
    }
    return used;
}

static void heap_coalesce(void) {
    heap_hdr_t *cur = g_heap_head;
    while (cur && cur->next) {
        if (cur->magic == BLOCK_MAGIC_FREE && cur->next->magic == BLOCK_MAGIC_FREE) {
            uint8_t *cur_end = (uint8_t *)(cur + 1) + cur->size;
            if (cur_end == (uint8_t *)cur->next) {
                cur->size += sizeof(heap_hdr_t) + cur->next->size;
                cur->next = cur->next->next;
                continue;
            }
        }
        cur = cur->next;
    }
}

void *malloc(size_t size) {
    heap_hdr_t *cur;
    size_t need;

    if (size == 0) {
        size = 8;
    }
    if (size > SIZE_MAX - 7u) {
        errno = ENOMEM;
        return NULL;
    }
    need = ALIGN8(size);
    cur = g_heap_head;
    while (cur) {
        if (cur->magic == BLOCK_MAGIC_FREE && cur->size >= need) {
            if (cur->size - need >= sizeof(heap_hdr_t) + 16u) {
                heap_hdr_t *rem = (heap_hdr_t *)((uint8_t *)(cur + 1) + need);
                rem->magic = BLOCK_MAGIC_FREE;
                rem->size = cur->size - need - sizeof(heap_hdr_t);
                rem->next = cur->next;
                rem->pad = 0;
                cur->size = need;
                cur->next = rem;
            }
            cur->magic = BLOCK_MAGIC_USED;
            return (void *)(cur + 1);
        }
        cur = cur->next;
    }
    errno = ENOMEM;
    return NULL;
}

void *calloc(size_t nmemb, size_t size) {
    size_t total;
    void *p;
    if (nmemb != 0 && size > SIZE_MAX / nmemb) {
        errno = ENOMEM;
        return NULL;
    }
    total = nmemb * size;
    p = malloc(total);
    if (p) {
        memset(p, 0, total);
    }
    return p;
}

void free(void *ptr) {
    heap_hdr_t *h;
    if (!ptr) {
        return;
    }
    h = ((heap_hdr_t *)ptr) - 1;
    if (h->magic != BLOCK_MAGIC_USED) {
        subarom_fatal("HEAP CORRUPT FREE");
        return;
    }
    h->magic = BLOCK_MAGIC_FREE;
    heap_coalesce();
}

void *realloc(void *ptr, size_t size) {
    heap_hdr_t *h;
    size_t need;
    void *np;

    if (!ptr) {
        return malloc(size);
    }
    if (size == 0) {
        free(ptr);
        return NULL;
    }
    h = ((heap_hdr_t *)ptr) - 1;
    if (h->magic != BLOCK_MAGIC_USED) {
        subarom_fatal("HEAP CORRUPT REALLOC");
        return NULL;
    }
    if (size > SIZE_MAX - 7u) {
        errno = ENOMEM;
        return NULL;
    }
    need = ALIGN8(size);
    if (h->size >= need) {
        return ptr;
    }
    if (h->next && h->next->magic == BLOCK_MAGIC_FREE) {
        uint8_t *end = (uint8_t *)(h + 1) + h->size;
        if (end == (uint8_t *)h->next && h->size + sizeof(heap_hdr_t) + h->next->size >= need) {
            h->size += sizeof(heap_hdr_t) + h->next->size;
            h->next = h->next->next;
            if (h->size - need >= sizeof(heap_hdr_t) + 16u) {
                heap_hdr_t *rem = (heap_hdr_t *)((uint8_t *)(h + 1) + need);
                rem->magic = BLOCK_MAGIC_FREE;
                rem->size = h->size - need - sizeof(heap_hdr_t);
                rem->next = h->next;
                rem->pad = 0;
                h->size = need;
                h->next = rem;
            }
            return ptr;
        }
    }
    np = malloc(need);
    if (!np) {
        return NULL;
    }
    memcpy(np, ptr, h->size);
    free(ptr);
    return np;
}

/* ==================== String / Memory / Ctype ==================== */

void *memcpy(void *dst, const void *src, size_t n) {
    uint8_t *d = (uint8_t *)dst;
    const uint8_t *s = (const uint8_t *)src;
    if ((((uintptr_t)d | (uintptr_t)s) & 3u) == 0u) {
        while (n >= 4u) {
            *(uint32_t *)d = *(const uint32_t *)s;
            d += 4;
            s += 4;
            n -= 4;
        }
    }
    while (n--) {
        *d++ = *s++;
    }
    return dst;
}

void *memmove(void *dst, const void *src, size_t n) {
    uint8_t *d = (uint8_t *)dst;
    const uint8_t *s = (const uint8_t *)src;
    if (d == s || n == 0) {
        return dst;
    }
    if (d < s) {
        while (n--) {
            *d++ = *s++;
        }
    } else {
        d += n;
        s += n;
        while (n--) {
            *--d = *--s;
        }
    }
    return dst;
}

void *memset(void *dst, int c, size_t n) {
    uint8_t *d = (uint8_t *)dst;
    uint8_t b = (uint8_t)c;
    if (n >= 8u) {
        uint32_t w = (uint32_t)b;
        w |= w << 8;
        w |= w << 16;
        while (((uintptr_t)d & 3u) != 0u && n > 0) {
            *d++ = b;
            n--;
        }
        while (n >= 4u) {
            *(uint32_t *)d = w;
            d += 4;
            n -= 4;
        }
    }
    while (n--) {
        *d++ = b;
    }
    return dst;
}

int memcmp(const void *a, const void *b, size_t n) {
    const uint8_t *pa = (const uint8_t *)a;
    const uint8_t *pb = (const uint8_t *)b;
    while (n--) {
        if (*pa != *pb) {
            return (int)*pa - (int)*pb;
        }
        pa++;
        pb++;
    }
    return 0;
}

void *memchr(const void *s, int c, size_t n) {
    const uint8_t *p = (const uint8_t *)s;
    uint8_t ch = (uint8_t)c;
    while (n--) {
        if (*p == ch) {
            return (void *)p;
        }
        p++;
    }
    return NULL;
}

int isupper(int c) { return c >= 'A' && c <= 'Z'; }
int islower(int c) { return c >= 'a' && c <= 'z'; }
int isalpha(int c) { return isupper(c) || islower(c); }
int isdigit(int c) { return c >= '0' && c <= '9'; }
int isalnum(int c) { return isalpha(c) || isdigit(c); }
int isspace(int c) { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'; }
int isxdigit(int c) { return isdigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'); }
int isprint(int c) { return c >= 0x20 && c <= 0x7E; }
int ispunct(int c) { return isprint(c) && !isspace(c) && !isalnum(c); }
int tolower(int c) { return isupper(c) ? (c + ('a' - 'A')) : c; }
int toupper(int c) { return islower(c) ? (c - ('a' - 'A')) : c; }

size_t strlen(const char *s) {
    const char *p = s;
    while (*p) p++;
    return (size_t)(p - s);
}

size_t strnlen(const char *s, size_t maxlen) {
    size_t i = 0;
    while (i < maxlen && s[i]) i++;
    return i;
}

char *strcpy(char *dst, const char *src) {
    char *d = dst;
    while ((*d++ = *src++) != '\0') {}
    return dst;
}

char *strncpy(char *dst, const char *src, size_t n) {
    size_t i = 0;
    while (i < n && src[i]) {
        dst[i] = src[i];
        i++;
    }
    while (i < n) {
        dst[i++] = '\0';
    }
    return dst;
}

char *strcat(char *dst, const char *src) {
    char *d = dst + strlen(dst);
    while ((*d++ = *src++) != '\0') {}
    return dst;
}

char *strncat(char *dst, const char *src, size_t n) {
    char *d = dst + strlen(dst);
    while (n-- && *src) {
        *d++ = *src++;
    }
    *d = '\0';
    return dst;
}

int strcmp(const char *a, const char *b) {
    while (*a && (*a == *b)) {
        a++;
        b++;
    }
    return (int)(unsigned char)*a - (int)(unsigned char)*b;
}

int strncmp(const char *a, const char *b, size_t n) {
    while (n && *a && (*a == *b)) {
        a++;
        b++;
        n--;
    }
    if (n == 0) return 0;
    return (int)(unsigned char)*a - (int)(unsigned char)*b;
}

int strcasecmp(const char *a, const char *b) {
    while (*a && (tolower((unsigned char)*a) == tolower((unsigned char)*b))) {
        a++;
        b++;
    }
    return tolower((unsigned char)*a) - tolower((unsigned char)*b);
}

int strncasecmp(const char *a, const char *b, size_t n) {
    while (n && *a && (tolower((unsigned char)*a) == tolower((unsigned char)*b))) {
        a++;
        b++;
        n--;
    }
    if (n == 0) return 0;
    return tolower((unsigned char)*a) - tolower((unsigned char)*b);
}

char *strchr(const char *s, int c) {
    char ch = (char)c;
    while (*s) {
        if (*s == ch) return (char *)s;
        s++;
    }
    return (ch == '\0') ? (char *)s : NULL;
}

char *strrchr(const char *s, int c) {
    const char *last = NULL;
    char ch = (char)c;
    do {
        if (*s == ch) last = s;
    } while (*s++);
    return (char *)last;
}

char *strstr(const char *hay, const char *needle) {
    size_t nlen;
    if (!*needle) return (char *)hay;
    nlen = strlen(needle);
    while (*hay) {
        if (*hay == *needle && strncmp(hay, needle, nlen) == 0) {
            return (char *)hay;
        }
        hay++;
    }
    return NULL;
}

char *strdup(const char *s) {
    size_t len = strlen(s) + 1;
    char *p = (char *)malloc(len);
    if (p) memcpy(p, s, len);
    return p;
}

char *strerror(int errnum) {
    (void)errnum;
    return "error";
}

/* ==================== Stdlib / Math / Misc ==================== */

int abs(int v) { return (v < 0) ? -v : v; }
long labs(long v) { return (v < 0) ? -v : v; }

static int digit_val(int c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'z') return c - 'a' + 10;
    if (c >= 'A' && c <= 'Z') return c - 'A' + 10;
    return 99;
}

static unsigned long strtoul_nosign(const char *nptr, const char *s, char **endptr, int base) {
    unsigned long acc = 0;
    int any = 0;

    if ((base == 0 || base == 16) && s[0] == '0' && (s[1] == 'x' || s[1] == 'X')) {
        s += 2;
        base = 16;
    } else if (base == 0) {
        base = (s[0] == '0') ? 8 : 10;
    }

    for (;;) {
        int d = digit_val((unsigned char)*s);
        if (d >= base) break;
        acc = acc * (unsigned long)base + (unsigned long)d;
        any = 1;
        s++;
    }
    if (endptr) {
        *endptr = (char *)(any ? s : nptr);
    }
    return acc;
}

unsigned long strtoul(const char *nptr, char **endptr, int base) {
    const char *s = nptr;
    int neg = 0;
    unsigned long acc;

    while (isspace((unsigned char)*s)) s++;
    if (*s == '-') { neg = 1; s++; }
    else if (*s == '+') { s++; }

    acc = strtoul_nosign(nptr, s, endptr, base);
    return neg ? (0UL - acc) : acc;
}

long strtol(const char *nptr, char **endptr, int base) {
    const char *s = nptr;
    int neg = 0;
    unsigned long val;

    while (isspace((unsigned char)*s)) s++;
    if (*s == '-') { neg = 1; s++; }
    else if (*s == '+') { s++; }

    val = strtoul_nosign(nptr, s, endptr, base);
    return neg ? (long)(0UL - val) : (long)val;
}

int atoi(const char *s) { return (int)strtol(s, NULL, 10); }
long atol(const char *s) { return strtol(s, NULL, 10); }

double atof(const char *s) {
    return (double)atoi(s);
}

static void swap_bytes(uint8_t *a, uint8_t *b, size_t sz) {
    while (sz--) {
        uint8_t t = *a;
        *a++ = *b;
        *b++ = t;
    }
}

void qsort(void *base, size_t nmemb, size_t size, int (*compar)(const void *, const void *)) {
    uint8_t *arr = (uint8_t *)base;
    size_t i, j;
    if (nmemb < 2 || size == 0) return;
    /* Simple shell sort: compact, zero recursion, zero extra stack risk on embedded MIPS. */
    for (size_t gap = nmemb / 2; gap > 0; gap /= 2) {
        for (i = gap; i < nmemb; i++) {
            for (j = i; j >= gap && compar(arr + (j - gap) * size, arr + j * size) > 0; j -= gap) {
                swap_bytes(arr + (j - gap) * size, arr + j * size, size);
            }
        }
    }
}

static uint32_t g_rng_state = 0x12345678u;
void srand(unsigned int seed) { g_rng_state = seed ? seed : 1u; }
int rand(void) {
    g_rng_state = g_rng_state * 1103515245u + 12345u;
    return (int)((g_rng_state >> 16) & 0x7FFFu);
}

static uint64_t double_to_bits(double x) {
    union { double d; uint64_t u; } v;
    v.d = x;
    return v.u;
}

static double bits_to_double(uint64_t u) {
    union { double d; uint64_t u; } v;
    v.u = u;
    return v.d;
}

double fabs(double x) { return bits_to_double(double_to_bits(x) & 0x7FFFFFFFFFFFFFFFull); }
float fabsf(float x) {
    union { float f; uint32_t u; } v;
    v.f = x;
    v.u &= 0x7FFFFFFFu;
    return v.f;
}
double floor(double x) {
    uint64_t b = double_to_bits(x);
    int exp = (int)((b >> 52) & 0x7FFu) - 1023;
    uint64_t sign = b >> 63;
    if (exp >= 52) return x; /* integer, inf, or NaN */
    if (exp < 0) {
        if ((b & 0x7FFFFFFFFFFFFFFFull) == 0u) return x;
        return sign ? -1.0 : 0.0;
    }
    {
        uint64_t mask = (1ull << (52 - exp)) - 1u;
        if ((b & mask) == 0u) return x;
        b &= ~mask;
        if (sign) {
            return bits_to_double(b) - 1.0;
        }
        return bits_to_double(b);
    }
}
double ceil(double x) {
    uint64_t b = double_to_bits(x);
    int exp = (int)((b >> 52) & 0x7FFu) - 1023;
    uint64_t sign = b >> 63;
    if (exp >= 52) return x; /* integer, inf, or NaN */
    if (exp < 0) {
        if ((b & 0x7FFFFFFFFFFFFFFFull) == 0u) return x;
        return sign ? -0.0 : 1.0;
    }
    {
        uint64_t mask = (1ull << (52 - exp)) - 1u;
        if ((b & mask) == 0u) return x;
        b &= ~mask;
        if (!sign) {
            return bits_to_double(b) + 1.0;
        }
        return bits_to_double(b);
    }
}
double sqrt(double x) {
    double g;
    int i;
    if (x <= 0.0) return 0.0;
    g = x > 1.0 ? x * 0.5 : 1.0;
    for (i = 0; i < 24; i++) {
        g = 0.5 * (g + x / g);
    }
    return g;
}

void exit(int status) {
    char buf[48];
    snprintf(buf, sizeof(buf), "EXIT(%d)", status);
    subarom_fatal(buf);
    for (;;) { subarom_watchdog_feed(); }
}

void abort(void) {
    subarom_fatal("ABORT()");
    for (;;) { subarom_watchdog_feed(); }
}

int system(const char *cmd) {
    (void)cmd;
    return -1;
}

char *getenv(const char *name) {
    (void)name;
    return NULL;
}

time_t time(time_t *tloc) {
    if (tloc) *tloc = 0;
    return 0;
}

int gettimeofday(struct timeval *tv, void *tz) {
    (void)tz;
    if (tv) {
        tv->tv_sec = 0;
        tv->tv_usec = 0;
    }
    return 0;
}

int isatty(int fd) {
    (void)fd;
    return 0;
}

int usleep(unsigned int usec) {
    (void)usec;
    subarom_watchdog_feed();
    return 0;
}

/* ==================== In-Memory VFS (IWAD + RAM config/saves) ==================== */

#define VFS_MAX_RAM_FILES 8
#define VFS_MAX_RAM_SIZE  262144u /* 256 KB per RAM file (fits DOOM savegames) */
#define VFS_MAX_HANDLES   16

typedef struct {
    int used;
    char name[64];
    uint8_t *buf;
    size_t size;
    size_t cap;
} ram_file_t;

struct subarom_file {
    int in_use;
    int is_stdio;
    int is_iwad;
    int ram_idx;
    int writable;
    int eof;
    int err;
    size_t pos;
};

static const uint8_t *g_iwad_data = NULL;
static size_t g_iwad_size = 0;
static ram_file_t g_ram_files[VFS_MAX_RAM_FILES];
static struct subarom_file g_handles[VFS_MAX_HANDLES];
static struct subarom_file g_stdin_obj  = {1, 1, 0, -1, 0, 1, 0, 0};
static struct subarom_file g_stdout_obj = {1, 1, 0, -1, 1, 0, 0, 0};
static struct subarom_file g_stderr_obj = {1, 1, 0, -1, 1, 0, 0, 0};

FILE *stdin  = &g_stdin_obj;
FILE *stdout = &g_stdout_obj;
FILE *stderr = &g_stderr_obj;

void subarom_vfs_set_iwad(const uint8_t *data, size_t size) {
    g_iwad_data = data;
    g_iwad_size = size;
}

static const char *basename_of(const char *path) {
    const char *p = path;
    const char *last = path;
    while (*p) {
        if (*p == '/' || *p == '\\') {
            last = p + 1;
        }
        p++;
    }
    return last;
}

static int is_iwad_name(const char *path) {
    const char *b;
    if (!path || !g_iwad_data || g_iwad_size == 0) return 0;
    b = basename_of(path);
    return (strcasecmp(b, "doom1.wad") == 0 || strcasecmp(b, "doom.wad") == 0);
}

static int find_ram_file(const char *path) {
    const char *b = basename_of(path);
    int i;
    for (i = 0; i < VFS_MAX_RAM_FILES; i++) {
        if (g_ram_files[i].used && strcasecmp(g_ram_files[i].name, b) == 0) {
            return i;
        }
    }
    return -1;
}

static int alloc_ram_file(const char *path) {
    const char *b = basename_of(path);
    int i;
    for (i = 0; i < VFS_MAX_RAM_FILES; i++) {
        if (!g_ram_files[i].used) {
            g_ram_files[i].used = 1;
            strncpy(g_ram_files[i].name, b, sizeof(g_ram_files[i].name) - 1);
            g_ram_files[i].name[sizeof(g_ram_files[i].name) - 1] = '\0';
            g_ram_files[i].buf = NULL;
            g_ram_files[i].size = 0;
            g_ram_files[i].cap = 0;
            return i;
        }
    }
    return -1;
}

static FILE *alloc_handle(void) {
    int i;
    for (i = 0; i < VFS_MAX_HANDLES; i++) {
        if (!g_handles[i].in_use) {
            memset(&g_handles[i], 0, sizeof(g_handles[i]));
            g_handles[i].in_use = 1;
            g_handles[i].ram_idx = -1;
            return &g_handles[i];
        }
    }
    return NULL;
}

FILE *fopen(const char *path, const char *mode) {
    int write = 0, append = 0, trunc = 0, idx;
    FILE *f;

    if (!path || !mode) return NULL;
    if (strchr(mode, 'w')) { write = 1; trunc = 1; }
    if (strchr(mode, 'a')) { write = 1; append = 1; }
    if (strchr(mode, '+')) { write = 1; }

    if (is_iwad_name(path)) {
        if (write && !strchr(mode, 'r')) {
            errno = EACCES;
            return NULL;
        }
        f = alloc_handle();
        if (!f) return NULL;
        f->is_iwad = 1;
        f->writable = 0;
        f->pos = 0;
        return f;
    }

    idx = find_ram_file(path);
    if (idx < 0) {
        if (!write) {
            errno = ENOENT;
            return NULL;
        }
        idx = alloc_ram_file(path);
        if (idx < 0) {
            errno = ENOSPC;
            return NULL;
        }
    } else if (trunc) {
        g_ram_files[idx].size = 0;
    }

    f = alloc_handle();
    if (!f) return NULL;
    f->ram_idx = idx;
    f->writable = write;
    f->pos = append ? g_ram_files[idx].size : 0;
    return f;
}

int fclose(FILE *stream) {
    if (!stream || stream->is_stdio) return 0;
    stream->in_use = 0;
    return 0;
}

size_t fread(void *ptr, size_t size, size_t nmemb, FILE *stream) {
    size_t total, avail, ncopy;
    const uint8_t *src;

    if (!ptr || !stream || size == 0 || nmemb == 0 || stream->is_stdio) {
        return 0;
    }
    if (size > SIZE_MAX / nmemb) {
        stream->err = 1;
        return 0;
    }
    total = size * nmemb;
    if (stream->is_iwad) {
        src = g_iwad_data;
        avail = (stream->pos < g_iwad_size) ? (g_iwad_size - stream->pos) : 0;
    } else if (stream->ram_idx >= 0 && stream->ram_idx < VFS_MAX_RAM_FILES && g_ram_files[stream->ram_idx].used) {
        ram_file_t *rf = &g_ram_files[stream->ram_idx];
        src = rf->buf;
        avail = (stream->pos < rf->size) ? (rf->size - stream->pos) : 0;
    } else {
        stream->err = 1;
        return 0;
    }
    if (avail == 0 || !src) {
        stream->eof = 1;
        return 0;
    }
    ncopy = (total < avail) ? total : avail;
    memcpy(ptr, src + stream->pos, ncopy);
    stream->pos += ncopy;
    if (ncopy < total) {
        stream->eof = 1;
    }
    return ncopy / size;
}

size_t fwrite(const void *ptr, size_t size, size_t nmemb, FILE *stream) {
    size_t total, i;
    const uint8_t *src = (const uint8_t *)ptr;

    if (!ptr || !stream || size == 0 || nmemb == 0) {
        return 0;
    }
    if (size > SIZE_MAX / nmemb) {
        stream->err = 1;
        return 0;
    }
    total = size * nmemb;
    if (stream->is_stdio) {
        for (i = 0; i < total; i++) {
            subarom_console_putc((char)src[i]);
        }
        return nmemb;
    }
    if (!stream->writable || stream->is_iwad || stream->ram_idx < 0 || !g_ram_files[stream->ram_idx].used) {
        stream->err = 1;
        return 0;
    }
    {
        ram_file_t *rf = &g_ram_files[stream->ram_idx];
        size_t need;
        if (total > VFS_MAX_RAM_SIZE || stream->pos > VFS_MAX_RAM_SIZE - total) {
            stream->err = 1;
            return 0;
        }
        need = stream->pos + total;
        if (need > rf->cap) {
            size_t new_cap = rf->cap ? rf->cap * 2u : 1024u;
            while (new_cap < need) new_cap *= 2u;
            if (new_cap > VFS_MAX_RAM_SIZE) new_cap = VFS_MAX_RAM_SIZE;
            uint8_t *nb = (uint8_t *)realloc(rf->buf, new_cap);
            if (!nb) {
                stream->err = 1;
                return 0;
            }
            rf->buf = nb;
            rf->cap = new_cap;
        }
        if (stream->pos > rf->size) {
            memset(rf->buf + rf->size, 0, stream->pos - rf->size);
        }
        memcpy(rf->buf + stream->pos, src, total);
        stream->pos += total;
        if (stream->pos > rf->size) {
            rf->size = stream->pos;
        }
    }
    return nmemb;
}

int fseek(FILE *stream, long offset, int whence) {
    size_t sz;
    long target;
    if (!stream || stream->is_stdio) return -1;
    if (stream->is_iwad) {
        sz = g_iwad_size;
    } else if (stream->ram_idx >= 0) {
        sz = g_ram_files[stream->ram_idx].size;
    } else {
        return -1;
    }
    if (whence == SEEK_SET)      target = offset;
    else if (whence == SEEK_CUR) target = (long)stream->pos + offset;
    else if (whence == SEEK_END) target = (long)sz + offset;
    else return -1;

    if (target < 0) return -1;
    stream->pos = (size_t)target;
    stream->eof = 0;
    return 0;
}

long ftell(FILE *stream) {
    if (!stream || stream->is_stdio) return -1;
    return (long)stream->pos;
}

void rewind(FILE *stream) {
    if (stream) {
        stream->pos = 0;
        stream->eof = 0;
        stream->err = 0;
    }
}

int feof(FILE *stream) { return stream ? stream->eof : 1; }
int ferror(FILE *stream) { return stream ? stream->err : 1; }
int fflush(FILE *stream) { (void)stream; return 0; }
int fileno(FILE *stream) { (void)stream; return 0; }

int fgetc(FILE *stream) {
    unsigned char c;
    return (fread(&c, 1, 1, stream) == 1) ? (int)c : EOF;
}
int getc(FILE *stream) { return fgetc(stream); }
int getchar(void) { return EOF; }

int fputc(int c, FILE *stream) {
    unsigned char b = (unsigned char)c;
    return (fwrite(&b, 1, 1, stream) == 1) ? (int)b : EOF;
}
int putc(int c, FILE *stream) { return fputc(c, stream); }
int putchar(int c) { subarom_console_putc((char)c); return c; }

int fputs(const char *s, FILE *stream) {
    size_t len = strlen(s);
    return (fwrite(s, 1, len, stream) == len) ? 0 : EOF;
}

int puts(const char *s) {
    while (*s) subarom_console_putc(*s++);
    subarom_console_putc('\n');
    return 0;
}

char *fgets(char *s, int size, FILE *stream) {
    int i = 0;
    if (!s || size <= 0 || !stream) return NULL;
    while (i < size - 1) {
        int c = fgetc(stream);
        if (c == EOF) {
            if (i == 0) return NULL;
            break;
        }
        s[i++] = (char)c;
        if (c == '\n') break;
    }
    s[i] = '\0';
    return s;
}

int remove(const char *path) {
    int idx = find_ram_file(path);
    if (idx >= 0) {
        free(g_ram_files[idx].buf);
        memset(&g_ram_files[idx], 0, sizeof(g_ram_files[idx]));
        return 0;
    }
    return -1;
}

int rename(const char *oldpath, const char *newpath) {
    int idx = find_ram_file(oldpath);
    int dst;
    if (idx < 0 || !newpath) {
        return -1;
    }
    dst = find_ram_file(newpath);
    if (dst >= 0 && dst != idx) {
        free(g_ram_files[dst].buf);
        memset(&g_ram_files[dst], 0, sizeof(g_ram_files[dst]));
    }
    {
        const char *b = basename_of(newpath);
        strncpy(g_ram_files[idx].name, b, sizeof(g_ram_files[idx].name) - 1);
        g_ram_files[idx].name[sizeof(g_ram_files[idx].name) - 1] = '\0';
    }
    return 0;
}

int stat(const char *path, struct stat *buf) {
    if (!path || !buf) return -1;
    if (is_iwad_name(path)) {
        buf->st_size = (off_t)g_iwad_size;
        buf->st_mode = S_IFREG;
        return 0;
    }
    {
        int idx = find_ram_file(path);
        if (idx >= 0) {
            buf->st_size = (off_t)g_ram_files[idx].size;
            buf->st_mode = S_IFREG;
            return 0;
        }
    }
    errno = ENOENT;
    return -1;
}

int access(const char *path, int mode) {
    struct stat st;
    if (stat(path, &st) == 0) {
        if ((mode & W_OK) && is_iwad_name(path)) return -1;
        return 0;
    }
    return -1;
}

int mkdir(const char *path, mode_t mode) {
    (void)path; (void)mode;
    return 0;
}

/* ==================== Formatted I/O (vsnprintf / sscanf) ==================== */

typedef struct {
    char *dst;
    size_t cap;
    size_t len;
} fmt_out_t;

static void fmt_putc(fmt_out_t *o, char c) {
    if (o->dst && o->len + 1u < o->cap) {
        o->dst[o->len] = c;
    }
    o->len++;
}

static void fmt_pad(fmt_out_t *o, char ch, int count) {
    while (count-- > 0) fmt_putc(o, ch);
}

static int fmt_uint64(char *tmp, uint64_t v, unsigned base, int upper) {
    static const char lo[] = "0123456789abcdef";
    static const char hi[] = "0123456789ABCDEF";
    const char *tab = upper ? hi : lo;
    int n = 0;
    if (v == 0) {
        tmp[n++] = '0';
        return n;
    }
    while (v != 0) {
        tmp[n++] = tab[v % base];
        v /= base;
    }
    return n;
}

int vsnprintf(char *str, size_t size, const char *fmt, va_list ap) {
    fmt_out_t o;
    o.dst = str;
    o.cap = size;
    o.len = 0;

    while (*fmt) {
        int left_align = 0, zero_pad = 0, plus = 0, alt = 0;
        int width = 0, prec = -1, len_mod = 0;
        char num[32], sign = 0;
        const char *prefix = "";
        int nlen = 0, pfxlen = 0, zprec = 0, total, pad;

        if (*fmt != '%') {
            fmt_putc(&o, *fmt++);
            continue;
        }
        fmt++;
        /* Flags */
        for (;;) {
            if (*fmt == '-')      { left_align = 1; fmt++; }
            else if (*fmt == '0') { zero_pad = 1; fmt++; }
            else if (*fmt == '+') { plus = 1; fmt++; }
            else if (*fmt == '#') { alt = 1; fmt++; }
            else if (*fmt == ' ') { fmt++; }
            else break;
        }
        /* Width */
        if (*fmt == '*') {
            width = va_arg(ap, int);
            if (width < 0) { left_align = 1; width = -width; }
            fmt++;
        } else {
            while (isdigit((unsigned char)*fmt)) {
                width = width * 10 + (*fmt++ - '0');
            }
        }
        /* Precision */
        if (*fmt == '.') {
            fmt++;
            prec = 0;
            if (*fmt == '*') {
                prec = va_arg(ap, int);
                fmt++;
            } else {
                while (isdigit((unsigned char)*fmt)) {
                    prec = prec * 10 + (*fmt++ - '0');
                }
            }
            if (prec < 0) prec = -1;
        }
        /* Length modifier */
        if (*fmt == 'l') {
            len_mod = 1;
            fmt++;
            if (*fmt == 'l') { len_mod = 2; fmt++; }
        } else if (*fmt == 'z' || *fmt == 't') {
            len_mod = 1;
            fmt++;
        } else if (*fmt == 'h') {
            fmt++;
            if (*fmt == 'h') fmt++;
        }

        switch (*fmt) {
        case '%':
            fmt_putc(&o, '%');
            break;
        case 'c': {
            char ch = (char)va_arg(ap, int);
            if (!left_align) fmt_pad(&o, ' ', width - 1);
            fmt_putc(&o, ch);
            if (left_align) fmt_pad(&o, ' ', width - 1);
            break;
        }
        case 's': {
            const char *s = va_arg(ap, const char *);
            size_t slen;
            if (!s) s = "(null)";
            slen = (prec >= 0) ? strnlen(s, (size_t)prec) : strlen(s);
            pad = width - (int)slen;
            if (!left_align) fmt_pad(&o, ' ', pad);
            while (slen--) fmt_putc(&o, *s++);
            if (left_align) fmt_pad(&o, ' ', pad);
            break;
        }
        case 'd':
        case 'i': {
            int64_t sv = (len_mod == 2) ? va_arg(ap, int64_t)
                       : (len_mod == 1) ? (int64_t)va_arg(ap, long)
                                        : (int64_t)va_arg(ap, int);
            uint64_t uv;
            if (sv < 0) { sign = '-'; uv = (uint64_t)(-(sv + 1)) + 1u; }
            else { if (plus) sign = '+'; uv = (uint64_t)sv; }
            if (!(prec == 0 && uv == 0)) {
                nlen = fmt_uint64(num, uv, 10u, 0);
            }
            if (prec >= 0) {
                zero_pad = 0;
                zprec = (prec > nlen) ? (prec - nlen) : 0;
            }
            total = (sign ? 1 : 0) + zprec + nlen;
            pad = width - total;
            if (!left_align && !zero_pad) fmt_pad(&o, ' ', pad);
            if (sign) fmt_putc(&o, sign);
            if (!left_align && zero_pad) fmt_pad(&o, '0', pad);
            fmt_pad(&o, '0', zprec);
            while (nlen--) fmt_putc(&o, num[nlen]);
            if (left_align) fmt_pad(&o, ' ', pad);
            break;
        }
        case 'u':
        case 'o':
        case 'x':
        case 'X':
        case 'p': {
            unsigned base = (*fmt == 'o') ? 8u : (*fmt == 'u') ? 10u : 16u;
            int upper = (*fmt == 'X');
            uint64_t uv;
            if (*fmt == 'p') {
                uv = (uint64_t)(uintptr_t)va_arg(ap, void *);
                prefix = "0x";
                pfxlen = 2;
            } else {
                uv = (len_mod == 2) ? va_arg(ap, uint64_t)
                   : (len_mod == 1) ? (uint64_t)va_arg(ap, unsigned long)
                                    : (uint64_t)va_arg(ap, unsigned int);
                if (alt && uv != 0) {
                    if (*fmt == 'x') { prefix = "0x"; pfxlen = 2; }
                    else if (*fmt == 'X') { prefix = "0X"; pfxlen = 2; }
                    else if (*fmt == 'o') { prefix = "0"; pfxlen = 1; }
                }
            }
            if (!(prec == 0 && uv == 0)) {
                nlen = fmt_uint64(num, uv, base, upper);
            }
            if (prec >= 0) {
                zero_pad = 0;
                zprec = (prec > nlen) ? (prec - nlen) : 0;
            }
            total = pfxlen + zprec + nlen;
            pad = width - total;
            if (!left_align && !zero_pad) fmt_pad(&o, ' ', pad);
            while (pfxlen--) fmt_putc(&o, *prefix++);
            if (!left_align && zero_pad) fmt_pad(&o, '0', pad);
            fmt_pad(&o, '0', zprec);
            while (nlen--) fmt_putc(&o, num[nlen]);
            if (left_align) fmt_pad(&o, ' ', pad);
            break;
        }
        case '\0':
            goto done;
        default:
            fmt_putc(&o, *fmt);
            break;
        }
        fmt++;
    }
done:
    if (str && size > 0) {
        str[(o.len < size) ? o.len : (size - 1u)] = '\0';
    }
    return (int)o.len;
}

int vsprintf(char *str, const char *fmt, va_list ap) {
    return vsnprintf(str, INT_MAX, fmt, ap);
}

int snprintf(char *str, size_t size, const char *fmt, ...) {
    int n;
    va_list ap;
    va_start(ap, fmt);
    n = vsnprintf(str, size, fmt, ap);
    va_end(ap);
    return n;
}

int sprintf(char *str, const char *fmt, ...) {
    int n;
    va_list ap;
    va_start(ap, fmt);
    n = vsnprintf(str, INT_MAX, fmt, ap);
    va_end(ap);
    return n;
}

int vfprintf(FILE *stream, const char *fmt, va_list ap) {
    char buf[256];
    int n = vsnprintf(buf, sizeof(buf), fmt, ap);
    size_t write_len = (n > 0) ? (((size_t)n < sizeof(buf)) ? (size_t)n : (sizeof(buf) - 1u)) : 0u;
    if (stream && !stream->is_stdio) {
        if (write_len > 0 && fwrite(buf, 1, write_len, stream) != write_len) {
            return -1;
        }
        return (int)write_len;
    }
    for (size_t i = 0; i < write_len; i++) {
        subarom_console_putc(buf[i]);
    }
    return n;
}

int fprintf(FILE *stream, const char *fmt, ...) {
    int n;
    va_list ap;
    va_start(ap, fmt);
    n = vfprintf(stream, fmt, ap);
    va_end(ap);
    return n;
}

int printf(const char *fmt, ...) {
    int n;
    va_list ap;
    va_start(ap, fmt);
    n = vfprintf(stdout, fmt, ap);
    va_end(ap);
    return n;
}

/* Minimal sscanf supporting %d, %i, %u, %x, %s, %c, whitespace & literal matching. */
int sscanf(const char *str, const char *fmt, ...) {
    va_list ap;
    int assigned = 0;
    va_start(ap, fmt);
    while (*fmt) {
        if (isspace((unsigned char)*fmt)) {
            while (isspace((unsigned char)*fmt)) fmt++;
            while (isspace((unsigned char)*str)) str++;
            continue;
        }
        if (*fmt != '%') {
            if (*str != *fmt) break;
            str++;
            fmt++;
            continue;
        }
        fmt++;
        if (*fmt == '%') {
            if (*str != '%') break;
            str++;
            fmt++;
            continue;
        }
        {
            int width = 0;
            while (isdigit((unsigned char)*fmt)) {
                width = width * 10 + (*fmt++ - '0');
            }
            if (*fmt == 's') {
                char *out = va_arg(ap, char *);
                int i = 0;
                while (isspace((unsigned char)*str)) str++;
                if (!*str) break;
                while (*str && !isspace((unsigned char)*str) && (width == 0 || i < width)) {
                    out[i++] = *str++;
                }
                out[i] = '\0';
                assigned++;
            } else if (*fmt == 'c') {
                char *out = va_arg(ap, char *);
                if (!*str) break;
                *out = *str++;
                assigned++;
            } else if (*fmt == 'd' || *fmt == 'i' || *fmt == 'u' || *fmt == 'x' || *fmt == 'X') {
                char *end = NULL;
                int base = (*fmt == 'x' || *fmt == 'X') ? 16 : (*fmt == 'i' ? 0 : 10);
                while (isspace((unsigned char)*str)) str++;
                if (!*str) break;
                if (*fmt == 'u' || *fmt == 'x' || *fmt == 'X') {
                    unsigned int *out = va_arg(ap, unsigned int *);
                    unsigned long v = strtoul(str, &end, base);
                    if (end == str) break;
                    *out = (unsigned int)v;
                } else {
                    int *out = va_arg(ap, int *);
                    long v = strtol(str, &end, base);
                    if (end == str) break;
                    *out = (int)v;
                }
                str = end;
                assigned++;
            } else {
                break;
            }
            fmt++;
        }
    }
    va_end(ap);
    return assigned;
}

int fscanf(FILE *stream, const char *fmt, ...) {
    char line[256];
    (void)fmt;
    if (!fgets(line, sizeof(line), stream)) return EOF;
    return 0;
}
