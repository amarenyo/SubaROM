# Phase 1: DVD Validation & Integrity Checks in `LOADING.KWI`

This document records verified static analysis findings from `KN24_fw.bin` (`21,964,800` bytes extracted from `LOADING.KWI`) regarding what checks the navigation firmware performs on an inserted MAP DVD.

## Summary Verdict

Static MIPS little-endian (`MIPSEL`) disassembly of `KN24_fw.bin` shows **no full-file checksum, CRC32, or cryptographic signature verification on `ALLDATA.KWI`** (or on the UDF disc image as a whole). Instead, the firmware validates DVD media using file-presence checks, `Version.TXT`, and **only Sector 0 (`2,048` bytes)** of `ALLDATA.KWI`, plus the `AFEU:` specification prefix.

By contrast, firmware updates loaded from `LOADING.KWI` **are** strictly checksummed via `sum32BE` (`Program Block` headers and all `32` flash blocks; see [Phase 1 graphics & validation](phase1-graphics-and-validation.md)).

## Verified Firmware Evidence (`KN24_fw.bin`)

### 1. Disc Validation Module Strings (`fw+0x0D35904..0x0D35A74`)

The MIPS code region mapped at virtual base **`0x49E00000`** (`fw+0x0D31000`) references an adjacent disc-validation string table:

| Offset (`KN24_fw.bin`) | Virtual Address | String / Entry |
| --- | --- | --- |
| `0x0D35904` | `0x49E04904` | `/dev/cd/cd1/slot0/` |
| `0x0D3591C..0x0D35A14` | `0x49E0491C..0x49E04A14` | `KN00` .. `KN31` |
| `0x0D35A1C` | `0x49E04A1C` | `LOADING.KWI` |
| `0x0D35A28` | `0x49E04A28` | `DENSO       ` |
| `0x0D35A38` | `0x49E04A38` | `Version.TXT` |
| `0x0D35A44` | `0x49E04A44` | `ALLDATA.KWI` |
| `0x0D35A50` | `0x49E04A50` | `ALLDATA.KWI` |
| `0x0D35A5C` | `0x49E04A5C` | `LOADING.KWI` |
| `0x0D35A68` | `0x49E04A68` | `INDEXDAT.KWI` |

Additional disc-check strings elsewhere in `KN24_fw.bin`:
- `fw+0x0A778E2`: `"...installed is not a MAP DVD."`
- `fw+0x0A77D29`: `"...version of MAP DVD is different."` / `"DVD lid is open..."`
- `fw+0x001C61C` (`SLIB` module, `VirtBase = 0x30400000`, referenced at `fw+0x0032FE0` / `VA 0x30427FE0`): region spec prefixes `AFJ:`, `AFEU:`, `AFUS:`, `AFAU:` (plus lowercase variants).

### 2. Disassembled Validation Functions (`fw+0x0D34E60..0x0D352B0`)

1. **`0x49E03E60` (`fw+0x0D34E60`) — `Version.TXT` Reader:**
   - Opens `Version.TXT` (`0x49E04A38` at `0x49E03E88`).
   - Reads up to `0x400` (`1,024`) bytes (`ori a2, zero, 0x0400` at `0x49E03EC0`), stores the byte count/result, and closes the file (`jal 0x49E0454C` at `0x49E03EE4`).

2. **`0x49E03F08` (`fw+0x0D34F08`) — `ALLDATA.KWI` Sector 0 Validator:**
   - Opens `ALLDATA.KWI` (`0x49E04A44` at `0x49E03FA0`).
   - Reads **strictly `0x800` (`2,048`) bytes — Sector 0 only** (`ori a2, zero, 0x0800` at `0x49E03FE8`) into `s2 = 0xD99016B8`.
   - Closes `ALLDATA.KWI` immediately (`jal 0x49E0454C` at `0x49E03FFC`) without reading any further sectors.
   - Extracts and copies the exact KIWI Sector 0 header fields (matching [ALLDATA.KWI layout](phase1-kiwi-map-data.md)):
     - `0x49E04030`: `s2+0x1A8` (up to `32` B — `InternalVer`, `V 02.02.12`)
     - `0x49E04074`: `s2+0x0A0` (up to `32` B — `FormatVersion`, `FORMAT VERSION KIWI01-22-00`)
     - `0x49E040B4`: `s2+0x0E0` (up to `24` B — `DataVersion`, `DATA VERSION 04/12/13/01`)
     - `0x49E040F4`: `s2+0x120` (up to `40` B — `FormatTitle`, `EU A-Format 2.47`)
     - `0x49E04134`: `s2+0x00C` (up to `40` B — `SpecString`, `AFEU:2.47,AGEU:2.47`)
     - `0x49E04178`: `s2+0x040` (`12` B header flags/version bytes)
     - `0x49E04198`: `s2+0x2EC` (`0x514` = `1,300` B remaining Sector 0 table block)
   - Sets valid flag = `1` (`0x49E041A8..0x49E041AC`) and returns `0`.

3. **`0x49E041D4` (`fw+0x0D351D4`) — File Registration Helper:**
   - Registers paths for `ALLDATA.KWI` (`0x49E04A50` / `0x49E04A5C`) and `INDEXDAT.KWI` (`0x49E04A68`) depending on bitmask flags (`0x1`, `0x2`) in `a1`.

### 3. Firmware-Wide Checksum/Crypto Constant Scan

Scanning the entire `21,964,800`-byte `KN24_fw.bin` image found **`0` occurrences** of standard integrity/hashing constants:
- `CRC32-IEEE` (`0xEDB88320`): `0` hits
- `CRC32-BE` (`0x04C11DB7`): `0` hits
- `MD5 / SHA-1` IV (`0x67452301`): `0` hits
- `SHA-256` IV (`0x6A09E667`): `0` hits

## Implications for Custom OpenStreetMap (OSM) DVD Mastering

1. **Preserve system & header metadata unchanged:** Keep `LOADING.KWI`, `VERSION.TXT`, `SPEC.KWI`, `METADATA.KWI`, and `ALLDATA.KWI` Sector 0 (`+0x000..+0x7FF`, except updated size/directory extents where applicable) intact. Keeping `LOADING.KWI` untouched ensures the car's existing flash firmware is never triggered into a firmware-update cycle.
2. **Master as OSTA UDF 1.02:** Burnable media (`DVD-R` / `DVD+R DL` or ATAPI optical drive emulator) must use **UDF 1.02** (`2048`-byte logical blocks) with volume metadata matching the expected directory layout.
3. **Custom map data scope:** New OSM-derived `Frame 0` (roads), `Frame 1` (landuse/water/railways), and `Frame 2` (names/shields) parcels only need to satisfy the KIWI structural & directory pointers inside `ALLDATA.KWI` (plus optional `IDX/SADSR*.IDX` search tables if address lookup is updated). Routing topology (`ConnTrailer`) and turn/guidance metadata remain to be decoded for full turn-by-turn navigation on custom maps.
