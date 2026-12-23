/*
 * Minimal self-contained RFC 1951 (raw DEFLATE) decompressor + IEEE CRC32.
 * Supports multi-chunk input streams with periodic progress/watchdog callback.
 * Zero dynamic allocation, zero floating point, freestanding C99.
 */
#include "subarom_wad.h"
#include <string.h>

#define MAXBITS 15
#define FIXLCODES 288

static uint32_t crc32_update_cb(const uint8_t *data, size_t len, swad_progress_cb_t cb) {
    uint32_t tbl[256];
    uint32_t crc = 0xFFFFFFFFu;
    uint32_t i, b;
    size_t pos;

    for (i = 0; i < 256u; i++) {
        uint32_t c = i;
        for (b = 0; b < 8u; b++) {
            c = (c >> 1) ^ (0xEDB88320u & (uint32_t)(-(int32_t)(c & 1u)));
        }
        tbl[i] = c;
    }
    for (pos = 0; pos < len; pos++) {
        crc = tbl[(crc ^ data[pos]) & 0xFFu] ^ (crc >> 8);
        if (cb && (pos & 0xFFFFu) == 0u) {
            cb((uint32_t)pos, (uint32_t)len);
        }
    }
    return ~crc;
}

uint32_t subarom_crc32(const uint8_t *data, size_t len) {
    return crc32_update_cb(data, len, NULL);
}

typedef struct {
    const uint8_t *const *chunks;
    const uint32_t *sizes;
    uint32_t num_chunks;
    uint32_t cur_chunk;
    uint32_t cur_pos;
    uint32_t total_read;
    uint32_t total_comp;

    uint32_t bitbuf;
    int bitcnt;

    uint8_t *out;
    uint32_t out_len;
    uint32_t out_pos;
    uint32_t next_cb;
    swad_progress_cb_t cb;
} inf_state_t;

typedef struct {
    int16_t count[MAXBITS + 1];
    int16_t symbol[FIXLCODES];
} huff_t;

static int next_byte(inf_state_t *s) {
    while (s->cur_chunk < s->num_chunks) {
        if (s->cur_pos < s->sizes[s->cur_chunk]) {
            uint8_t b = s->chunks[s->cur_chunk][s->cur_pos++];
            s->total_read++;
            return (int)b;
        }
        s->cur_chunk++;
        s->cur_pos = 0;
    }
    return -1;
}

static int bits(inf_state_t *s, int need) {
    int val = (int)s->bitbuf;
    while (s->bitcnt < need) {
        int b = next_byte(s);
        if (b < 0) {
            return -1;
        }
        val |= b << s->bitcnt;
        s->bitcnt += 8;
    }
    s->bitbuf = (uint32_t)val >> need;
    s->bitcnt -= need;
    return val & ((1 << need) - 1);
}

static int construct(huff_t *h, const int16_t *length, int n) {
    int len, left, symbol;
    int16_t offs[MAXBITS + 1];

    for (len = 0; len <= MAXBITS; len++) {
        h->count[len] = 0;
    }
    for (symbol = 0; symbol < n; symbol++) {
        h->count[length[symbol]]++;
    }
    if (h->count[0] == n) {
        return 0;
    }
    left = 1;
    for (len = 1; len <= MAXBITS; len++) {
        left <<= 1;
        left -= h->count[len];
        if (left < 0) {
            return left;
        }
    }
    offs[1] = 0;
    for (len = 1; len < MAXBITS; len++) {
        offs[len + 1] = (int16_t)(offs[len] + h->count[len]);
    }
    for (symbol = 0; symbol < n; symbol++) {
        if (length[symbol] != 0) {
            h->symbol[offs[length[symbol]]++] = (int16_t)symbol;
        }
    }
    return left;
}

static int decode(inf_state_t *s, const huff_t *h) {
    int len, code = 0, first = 0, count, index = 0;
    int bitbuf = (int)s->bitbuf;
    int left = s->bitcnt;
    const int16_t *next = h->count + 1;

    len = 1;
    for (;;) {
        while (left-- > 0) {
            code |= bitbuf & 1;
            bitbuf >>= 1;
            count = *next++;
            if (code - count < first) {
                s->bitbuf = (uint32_t)bitbuf;
                s->bitcnt = (s->bitcnt - len) & 7;
                return h->symbol[index + (code - first)];
            }
            index += count;
            first += count;
            first <<= 1;
            code <<= 1;
            len++;
            if (len > MAXBITS) {
                return -10;
            }
        }
        left = (MAXBITS + 1) - len;
        if (left == 0) {
            break;
        }
        {
            int b = next_byte(s);
            if (b < 0) {
                return -1;
            }
            bitbuf = b;
            if (left > 8) {
                left = 8;
            }
            s->bitcnt += 8;
        }
    }
    return -10;
}

static void maybe_progress(inf_state_t *s) {
    if (s->cb && s->out_pos >= s->next_cb) {
        s->cb(s->out_pos, s->out_len);
        s->next_cb = s->out_pos + 16384u;
    }
}

static int stored(inf_state_t *s) {
    uint32_t len, nlen;
    int b0, b1, b2, b3;

    s->bitbuf = 0;
    s->bitcnt = 0;

    b0 = next_byte(s);
    b1 = next_byte(s);
    b2 = next_byte(s);
    b3 = next_byte(s);
    if (b0 < 0 || b1 < 0 || b2 < 0 || b3 < 0) {
        return -2;
    }
    len  = (uint32_t)b0 | ((uint32_t)b1 << 8);
    nlen = (uint32_t)b2 | ((uint32_t)b3 << 8);
    if (len != ((~nlen) & 0xFFFFu)) {
        return -3;
    }
    if (s->out_pos + len > s->out_len) {
        return -4;
    }
    while (len--) {
        int b = next_byte(s);
        if (b < 0) {
            return -5;
        }
        s->out[s->out_pos++] = (uint8_t)b;
        maybe_progress(s);
    }
    return 0;
}

static int codes(inf_state_t *s, const huff_t *lencode, const huff_t *distcode) {
    static const int16_t lens[29] = {
        3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31,
        35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258
    };
    static const int16_t lext[29] = {
        0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2,
        3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0
    };
    static const int16_t dists[30] = {
        1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193,
        257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145,
        8193, 12289, 16385, 24577
    };
    static const int16_t dext[30] = {
        0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6,
        7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13
    };

    for (;;) {
        int symbol = decode(s, lencode);
        if (symbol < 0) {
            return symbol;
        }
        if (symbol < 256) {
            if (s->out_pos >= s->out_len) {
                return -6;
            }
            s->out[s->out_pos++] = (uint8_t)symbol;
            maybe_progress(s);
        } else if (symbol == 256) {
            return 0;
        } else {
            int len, dist, ex;
            symbol -= 257;
            if (symbol >= 29) {
                return -7;
            }
            ex = bits(s, lext[symbol]);
            if (ex < 0) {
                return -8;
            }
            len = lens[symbol] + ex;
            symbol = decode(s, distcode);
            if (symbol < 0 || symbol >= 30) {
                return -9;
            }
            ex = bits(s, dext[symbol]);
            if (ex < 0) {
                return -11;
            }
            dist = dists[symbol] + ex;
            if ((uint32_t)dist > s->out_pos) {
                return -12;
            }
            if (s->out_pos + (uint32_t)len > s->out_len) {
                return -13;
            }
            while (len--) {
                s->out[s->out_pos] = s->out[s->out_pos - (uint32_t)dist];
                s->out_pos++;
            }
            maybe_progress(s);
        }
    }
}

static int fixed(inf_state_t *s) {
    huff_t lencode, distcode;
    int16_t lengths[FIXLCODES];
    int sym;

    for (sym = 0; sym < 144; sym++) lengths[sym] = 8;
    for (; sym < 256; sym++)        lengths[sym] = 9;
    for (; sym < 280; sym++)        lengths[sym] = 7;
    for (; sym < FIXLCODES; sym++)  lengths[sym] = 8;
    construct(&lencode, lengths, FIXLCODES);

    for (sym = 0; sym < 30; sym++)  lengths[sym] = 5;
    construct(&distcode, lengths, 30);

    return codes(s, &lencode, &distcode);
}

static int dynamic(inf_state_t *s) {
    static const int16_t order[19] = {
        16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15
    };
    int nlen, ndist, ncode, index, err;
    int16_t lengths[FIXLCODES + 32];
    huff_t lencode, distcode;

    nlen  = bits(s, 5);
    ndist = bits(s, 5);
    ncode = bits(s, 4);
    if (nlen < 0 || ndist < 0 || ncode < 0) {
        return -14;
    }
    nlen  += 257;
    ndist += 1;
    ncode += 4;
    if (nlen > 286 || ndist > 30) {
        return -15;
    }
    for (index = 0; index < ncode; index++) {
        int b = bits(s, 3);
        if (b < 0) return -16;
        lengths[order[index]] = (int16_t)b;
    }
    for (; index < 19; index++) {
        lengths[order[index]] = 0;
    }
    err = construct(&lencode, lengths, 19);
    if (err != 0) {
        return -17;
    }

    index = 0;
    while (index < nlen + ndist) {
        int symbol = decode(s, &lencode);
        if (symbol < 0) {
            return -18;
        }
        if (symbol < 16) {
            lengths[index++] = (int16_t)symbol;
        } else {
            int len = 0, rep, ex;
            if (symbol == 16) {
                if (index == 0) return -19;
                len = lengths[index - 1];
                ex = bits(s, 2);
                if (ex < 0) return -20;
                rep = 3 + ex;
            } else if (symbol == 17) {
                ex = bits(s, 3);
                if (ex < 0) return -21;
                rep = 3 + ex;
            } else {
                ex = bits(s, 7);
                if (ex < 0) return -22;
                rep = 11 + ex;
            }
            if (index + rep > nlen + ndist) {
                return -23;
            }
            while (rep--) {
                lengths[index++] = (int16_t)len;
            }
        }
    }
    if (lengths[256] == 0) {
        return -24;
    }
    err = construct(&lencode, lengths, nlen);
    if (err && (err < 0 || nlen != lencode.count[0] + lencode.count[1])) {
        return -25;
    }
    err = construct(&distcode, lengths + nlen, ndist);
    if (err && (err < 0 || ndist != distcode.count[0] + distcode.count[1])) {
        return -26;
    }
    return codes(s, &lencode, &distcode);
}

int subarom_inflate_chunks(
    const uint8_t *const *chunk_ptrs,
    const uint32_t *chunk_sizes,
    uint32_t num_chunks,
    uint8_t *dst_buf,
    uint32_t expected_raw_size,
    uint32_t expected_crc32,
    swad_progress_cb_t progress_cb)
{
    inf_state_t s;
    uint32_t i;
    int last, type, err = 0;

    if (!chunk_ptrs || !chunk_sizes || num_chunks == 0 || !dst_buf) {
        return -1;
    }
    memset(&s, 0, sizeof(s));
    s.chunks = chunk_ptrs;
    s.sizes = chunk_sizes;
    s.num_chunks = num_chunks;
    for (i = 0; i < num_chunks; i++) {
        s.total_comp += chunk_sizes[i];
    }
    s.out = dst_buf;
    s.out_len = expected_raw_size;
    s.cb = progress_cb;
    s.next_cb = 16384u;

    do {
        last = bits(&s, 1);
        type = bits(&s, 2);
        if (last < 0 || type < 0) {
            return -30;
        }
        if (type == 0) {
            err = stored(&s);
        } else if (type == 1) {
            err = fixed(&s);
        } else if (type == 2) {
            err = dynamic(&s);
        } else {
            err = -31;
        }
        if (err != 0) {
            return err;
        }
    } while (!last);

    if (s.cb) {
        s.cb(s.out_pos, s.out_len);
    }
    if (s.out_pos != expected_raw_size) {
        return -32;
    }
    if (expected_crc32 != 0u) {
        uint32_t got_crc = crc32_update_cb(dst_buf, expected_raw_size, s.cb);
        if (got_crc != expected_crc32) {
            return -33;
        }
    }
    return 0;
}
