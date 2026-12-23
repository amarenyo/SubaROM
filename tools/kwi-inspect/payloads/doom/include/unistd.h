#ifndef _SUBAROM_UNISTD_H
#define _SUBAROM_UNISTD_H
#include <stddef.h>
int access(const char *path, int mode);
int isatty(int fd);
int usleep(unsigned int usec);
#define F_OK 0
#define R_OK 4
#define W_OK 2
#define X_OK 1
#endif
