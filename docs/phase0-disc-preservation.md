# Phase 0: Navigation DVD Preservation & Inventory

This document records the preserved original navigation DVD image, its verified checksum, UDF filesystem properties, and file inventory.

> **Note:** Original proprietary files, disc images, and extracted binaries remain strictly outside version control under `data/` (ignored by `.gitignore`).

## Disc Image Summary

| Property | Verified Value |
| --- | --- |
| Local image path (gitignored) | `data/SubaROM/subaru-navi.iso` |
| Exact file size | `8,378,548,224` bytes (7.803 GiB) |
| SHA-256 checksum | `356c8e40187b43222717d0150dd6c0146dffaa10ea448b62e3bb8ad03a81dbb7` |
| Original optical drive (capture log) | `MATSHITA DVD-R UJ-868` (DVD-ROM, Dual-Layer, 16,363,320 × 512-byte blocks) |
| Filesystem | OSTA UDF 1.02 (Read-Only, 2048-byte sectors, `*Smart Storage, Inc.`) |
| Volume ID / Logical Volume ID | `464210-4771` |
| UDF Created / Modified timestamp | `2004-12-15 23:09:00` |
| Total files / directories | `200` files in `1` subdirectory (`IDX/`) |
| Sum of file payloads | `8,375,937,676` bytes |

## Disc Metadata (`VERSION.TXT`, `SPEC.KWI`, `METADATA.KWI`, `PCT2MAN.KWI`)

- **`VERSION.TXT`** (18 bytes):
  ```text
  COMMENT=2004 ver.1
  ```
- **`SPEC.KWI`** (34 bytes):
  ```text
  SUPERMETA::=AFEU:2.47, AGEU:2.47 ;
  ```
- **`METADATA.KWI`** (145 bytes):
  ```text
  LANG::=US English,UK English,German,French,Spanish,Italian,Dutch,Swedish,Danish,Portuguese,Norwegian,Finish ; CHCD ::=ISO 8859-1 ; COOR::=WGS84 ;
  ```
- **`PCT2MAN.KWI`** (54 bytes):
  Lists `PCT2DAT.KWI` and `KPCT2DT.KWI`.

## Categorized File Inventory

### Root Directory (`16` files)

| File | Size (bytes) | Timestamp | Observed Role / Notes |
| --- | ---: | --- | --- |
| `LOADING.KWI` | `44,550,144` | `2004-12-09 21:08:00` | DENSO firmware & splash screen container (`KN24`, `KN26` rev `0910`) |
| `ALLDATA.KWI` | `2,744,621,057` | `2004-12-14 11:25:06` | Primary KIWI navigation map & geographic database |
| `STDKIR.KWI` | `1,711,553,706` | `2004-05-17 17:36:00` | Large KIWI data container (likely routing / intersection / guidance data; pending format analysis) |
| `STDVCE.KWI` | `541,597,352` | `2004-05-13 16:31:00` | Voice guidance audio data (`VCE`) |
| `DICVCE56.KWI` | `4417172` | `2004-04-28 22:19:00` | Voice recognition / pronunciation dictionary (`DICVCE`) |
| `PCT2DAT.KWI` | `2,314,448` | `2003-03-22 02:16:00` | Graphics / picture resource data (referenced by `PCT2MAN.KWI`) |
| `HWMAP.KWI` | `1,798,618` | `2004-04-02 02:01:00` | Highway / overview map data (`HWMAP`) |
| `INDEXDAT.KWI` | `169,568` | `2004-03-28 17:49:00` | Master index metadata (`DCTR2.47_EU`, `DENSO CORPORATION`) |
| `KGRPDAT.KWI` | `4,740` | `2003-03-22 02:16:00` | Small binary index/lookup table |
| `KPCT2DT.KWI` | `4,740` | `2003-03-22 02:16:00` | Small binary index/lookup table (referenced by `PCT2MAN.KWI`) |
| `METADATA.KWI` | `145` | `2002-12-14 02:16:00` | Supported languages, `ISO 8859-1` charset, `WGS84` coordinate system |
| `PCT2MAN.KWI` | `54` | `2003-03-09 02:16:00` | Picture manifest referencing `PCT2DAT.KWI` and `KPCT2DT.KWI` |
| `SPEC.KWI` | `34` | `2003-03-09 02:16:00` | KIWI/format version specification (`AFEU:2.47, AGEU:2.47`) |
| `VERSION.TXT` | `18` | `2004-02-01 17:28:00` | Disc edition string (`COMMENT=2004 ver.1`) |
| `VIRTUAL0.DAT` | `458,752` | `2001-05-14 02:16:00` | Zero-filled file (`0 / 458,752` non-zero bytes) |
| `VIRTUAL1.DAT` | `458,752` | `2001-05-14 02:16:00` | Zero-filled file (`0 / 458,752` non-zero bytes) |

### `IDX/` Directory (`184` files, `3,323,988,376` bytes total)

Search and regional index files, mostly partitioned across 16 regional slices (`100`–`115` or 7 regional codes `DM0`, `FD1`, `GM0`, `JG0`, `LR0`, `SA0`):

| Prefix | File Count | Total Size (bytes) | Notes |
| --- | ---: | ---: | --- |
| `SADSR` | 16 | `1,547,245,456` | Street / address search indices (`SADSR100`–`115`) |
| `ITSSR` | 16 | `892,603,504` | Intersection search indices (`100`–`115`) |
| `POISR` | 16 | `625,282,124` | POI search indices (`POISR100`–`115`) |
| `POIDT` | 49 | `201,407,040` | POI detail data |
| `PSTSR` | 16 | `15,966,968` | Postal code search indices (`PSTSR100`–`115`) |
| `ARSSR` | 1 | `11,687,954` | Area search index |
| `FMCDT` | 1 | `9,820,968` | TMC / FM traffic location data (unconfirmed hypothesis) |
| `TELSR` | 16 | `9,605,092` | Telephone number search indices (`TELSR100`–`115`) |
| `FWYSR` | 16 | `5,954,702` | Freeway / motorway search indices (`100`–`115`) |
| `ARSNC` | 16 | `3,998,476` | Area / city name indices (`ARSNC100`–`115`) |
| `EM2SR` | 1 | `173,828` | Extended search index |
| `ARGSR` | 7 | `115,128` | Regional area group indices |
| `EM1SR` | 4 | `110,558` | Extended search indices |
| `EMGSR` | 7 | `6,682` | Small regional search indices |
| `ZONEZSRC` | 1 | `6,384` | Zone search index |
| `ZONESEL` | 1 | `3,512` | Zone selection index |

## Remaining Phase 0 Open Items

- Record the physical navigation computer, display unit, and DVD label part numbers from the vehicle (`KN24` vs. `KN26` identification).
- Document the installed firmware/map version shown in the vehicle's diagnostic menu.
- Identify and obtain a legitimate copy of the latest compatible map edition (reportedly 2012).
- Collect relevant Subaru Legacy BL/BP service manuals and wiring/connector documentation.
