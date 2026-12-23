#ifndef _SUBAROM_STDLIB_H
#define _SUBAROM_STDLIB_H
#include <stddef.h>
void *malloc(size_t size);
void *calloc(size_t nmemb, size_t size);
void *realloc(void *ptr, size_t size);
void free(void *ptr);
int atoi(const char *s);
long atol(const char *s);
long strtol(const char *nptr, char **endptr, int base);
unsigned long strtoul(const char *nptr, char **endptr, int base);
double atof(const char *s);
int abs(int v);
long labs(long v);
void qsort(void *base, size_t nmemb, size_t size, int (*compar)(const void *, const void *));
void exit(int status);
void abort(void);
int system(const char *cmd);
char *getenv(const char *name);
int rand(void);
void srand(unsigned int seed);
#define EXIT_SUCCESS 0
#define EXIT_FAILURE 1
#endif
