#ifndef _SUBAROM_SYS_STAT_H
#define _SUBAROM_SYS_STAT_H
#include <sys/types.h>
struct stat {
    off_t st_size;
    mode_t st_mode;
};
int stat(const char *path, struct stat *buf);
int mkdir(const char *path, mode_t mode);
#define S_IFDIR 0040000
#define S_IFREG 0100000
#endif
