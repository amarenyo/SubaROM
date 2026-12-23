#ifndef SUBAROM_WAD_H
#define SUBAROM_WAD_H

#include <stdint.h>
#include <stddef.h>

#define SWAD_MAGIC        0x44415753u /* "SWAD" little-endian */
#define SWAD_MAX_CHUNKS   4
#define SWAD_HEADER_ADDR  0x806CD000u /* WAD_CHUNK0 KSEG0 start (fw+0x057F000) */
#define SWAD_DEST_ADDR    0x81800000u /* Inflated DOOM1.WAD destination in 64MB SDRAM */
#define SWAD_MAX_RAW_SIZE 0x00440000u /* 4.25 MB safety limit (DOOM1.WAD = 4,196,020 B) */

typedef struct {
    uint32_t addr;
    uint32_t size;
} swad_chunk_t;

typedef struct {
    uint32_t magic;
    uint32_t raw_size;
    uint32_t raw_crc32;
    uint32_t comp_size;
    uint32_t num_chunks;
    swad_chunk_t chunks[SWAD_MAX_CHUNKS];
} swad_header_t;

typedef void (*swad_progress_cb_t)(uint32_t done, uint32_t total);

int subarom_inflate_chunks(
    const uint8_t *const *chunk_ptrs,
    const uint32_t *chunk_sizes,
    uint32_t num_chunks,
    uint8_t *dst_buf,
    uint32_t expected_raw_size,
    uint32_t expected_crc32,
    swad_progress_cb_t progress_cb);

uint32_t subarom_crc32(const uint8_t *data, size_t len);

#endif /* SUBAROM_WAD_H */
