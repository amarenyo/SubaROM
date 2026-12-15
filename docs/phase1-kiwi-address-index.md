# Phase 1: KIWI Address Search Index (`IDX/SADSR107.IDX`)

This document details the DENSO `DFSR` address database structure inside `IDX/SADSR107.IDX` (`35,323,236` bytes — Switzerland/Liechtenstein, `SZCD = 0x02000004`) and its linkage to `ALLDATA.KWI` and `STDKIR.KWI`. All parsing, bit-exact round-trip encoding, geocoding, and end-to-end address routing were performed zero-copy against `data/SubaROM/subaru-navi.iso` via [tools/kiwi-inspect](../tools/kiwi-inspect/).

## Switzerland (`107`) `IDX/` File Suite

| File | Size | Header / Role |
| --- | ---: | --- |
| `SADSR107.IDX` | `35,323,236` B | `DFSR` / `SRMX` / `SRHA` / `SRT1`: Streets, Cities, Street-per-City, House Number Address Ranges |
| `POISR107.IDX` | `42,575,910` B | `DFSR` / `SRMX`: Points of Interest (POI) |
| `ITSSR107.IDX` | `19,165,156` B | `DFSR` / `SRBT`: Extended intersection / cross-street index |
| `TELSR107.IDX` | `966,004` B | `DSRC` / `SRTN`: Telephone number lookup |
| `FWYSR107.IDX` | `166,426` B | `DFSR` / `SRFW`: Freeway / motorway entrances & exits |
| `ARSNC107.IDX` | `114,972` B | `DFSM` / `SRME`: Area / municipality synonym hierarchy |
| `PSTSR107.IDX` | `33,012` B | `DSRC` / `SRZD`: Swiss postal codes (`PLZ`) |

## `SADSR107.IDX` Hierarchies & Dynamic Self-Pointers

- **Outer Header (`+0x00..+0x0F`):** Magic `"DFSR"`, `uint32 BE tableCount = 2` (`0` = `SRMX` `STREET ADDRESS`, `1` = `SRHA` `CITY`), `uint32 BE firstTableWords = 0xD4` (so `SRHA` starts at `0x10 + 0xD4*2 = 0x1B8`).
- Each sub-table header embeds `5` self-file word pointers (`P1`–`P5`, or `2` pointers `P3`–`P4` in `SRT1`) formatted as `uint32 BE wordOff`, `uint16 BE 0x0008`, `"IDX/SADSR107.IDX"`:
  - **Table 0 — `SRMX` (`STREET ADDRESS`, `106,941` entries):** `P2 = 0x500`, `P3 = 0x3F0`, `P4 = 0x0AAAD2`, `P5 = 0x145BB60` (`ADDRESS RANGE`)
  - **Table 1 — `SRHA` (`CITY`, `8,004` records):** `P2 = 0x523922`, `P3 = 0x523852` (`DCTFREAL`), `P4 = 0x52F052..0x588F7A` (`368,424` B), `P5 = 0x588F7A` (`STREET ADDRESS/CITY`)
  - **Child `STREET ADDRESS/CITY` (`SRMX` @ `0x588F7A`, `322,854` entries):** `P2 = 0x5892CA`, `P3 = 0x58920A` (`DCTFREAL`), `P4 = 0x7A3010`, `P5 = 0x145BB60`
  - **Child `ADDRESS RANGE` (`SRT1` @ `0x145BB60`, `442,625` entries):** `P3 = 0x145BCD4` (`DCTFREAL`), `P4 = 0x145BDB4`

## Verified `DCTFREAL` Record Formats

### 1. `CITY P4` (`0x52F052..0x588F7A`)
- `uint8 BFRL` (`PrevWords`), `uint8 NFRL` (`CurWords`, record byte size `= NFRL × 2`)
- `4 B` tag (`"ARCD"`), `uint32 BE AreaCode` (e.g. `0x1E4A7F52` for `ZÜRICH`, `0x1E4A7F5A` for `ZÜRICH, ZÜRICH`), `uint8 FGFZ` (`0x80`)
- `KYCH`: `uint8 keyLen` + ASCII search key (e.g. `"ZURICH"`)
- `uint8 STFG` (`0x1F`), `uint8 NXKD_NXFN` (`0x41`), **`uint32 BE NXST`** (word offset into `STREET ADDRESS/CITY P2` trie)
- `NAME`: `uint8 nameLen` + ISO 8859-1 display name (`nameLen == 0` when identical to `KYCH`)
- `RLXY`: `uint8 flag` (`0x60`) + `3`-byte signed `Lat24` + `3`-byte signed `Lon24` (`(signed24 << 8) / 7,372,800.0`, e.g. Zürich `47.3728° N, 8.5396° E`), plus optional `0x00` pad byte.

### 2. Per-City Trie Root (`SC P2 + city.NXST × 2`)
- `+0x00` (`uint32 BE FNST`): word offset into `SC P4` (`0x7A3010 + FNST × 2`) where this city's street list begins
- `+0x04` (`uint32 BE FNCT`): street record count for this city (e.g. `2,439` in `ZÜRICH`, `0x00643415` -> `0x0142983A`)
- `+0x08` (`uint32 BE FNLT`): leaf count

### 3. `STREET ADDRESS/CITY P4` (`0x7A3010`+)
- `uint8 BFRL`, `uint8 NFRL` (`CurWords × 2` bytes), `uint8 FGFZ`, `2 B` `STFG`, `uint32 BE StreetID`, `uint8 NXKD_NXFN`
- **`uint32 BE ARWordOff`** (`0x145BDB4 + ARWordOff × 2`) + **`uint32 BE ARCount`** (number of consecutive `ADDRESS RANGE P4` records)
- `KYCH` (`uint8 len` + ASCII key) + `NAME` (`uint8 len` + ISO 8859-1 display name) + optional padding.

### 4. `ADDRESS RANGE P4` (`0x145BDB4`+)
- `uint8 BFRL`, `uint8 NFRL`, `uint8 FGSA` (range/side flags), `ARCD` (`uint8 count` + `count × uint32 BE AreaCode`)
- `RLXY`: `3`-byte `Lat24` + `3`-byte `Lon24` (note: grid-quantized to `0x80` = `16"` / ~`500 m` coarse cells; exact street geometry resides in `ALLDATA.KWI`)
- **`uint32 BE LKID`**: matches `ALLDATA.KWI` Frame 0 `GlobalLinkID` and `STDKIR.KWI` `SF2.AllDataLinkID`
- `uint8 STFG` (`0x06`), `ZIPN` (`uint8 len` + ASCII postal code if present), and `STAD` (`uint32 BE HouseA`, `uint32 BE HouseB`; `0xFFFFFFFF` when unnumbered).

## Verified Round-Trip, Geocoding & End-to-End Navigation

- **Bit-exact round-trip (`go run . search ..\..\data\SubaROM\subaru-navi.iso --roundtrip`):**
  - `CITY P4`: `8,004` records (`368,384` bytes exact) → **PASS**
  - `STREET P4` (`ZÜRICH`): `2,439` records (`90,070` bytes exact) → **PASS**
  - `ADDRESS RANGE P4` (`BAHNHOFSTRASSE`): `33` records (`924` bytes exact) → **PASS**
- **Sample Geocoding (`search`):**
  - `("Zürich", "Bahnhofstrasse", 42)` → `house_exact`, `HouseRange=[42..46]`, `LKID=0x006BBD56`
  - `("Bern", "Spitalgasse", 10)` → `house_nearest`, `HouseRange=[9..9]`, `LKID=0x001EDEE0`
- **End-to-End Address Navigation (`go run . nav ..\..\data\SubaROM\subaru-navi.iso "Zürich;Bahnhofstrasse;42" "Kloten;Flughafenstrasse;1" ..\..\data\extracted\maps\zurich_nav`):**
  - Geocodes both endpoints from `IDX/SADSR107.IDX`, computes a `17.23 km` (`64`-segment, `20.6 min`) route across `5` `STDKIR.KWI` blocks (`4,661` nodes, `123` prohibited turns avoided), resolves `40` exact `AllDataLinkID` + `23` geometric street names from `ALLDATA.KWI`, and renders `zurich_nav.png` / `.svg`.

## Reproducible Commands

Run from `tools/kiwi-inspect/`:

```powershell
go test -count=1 -v ./...
go run . search ..\..\data\SubaROM\subaru-navi.iso --roundtrip
go run . search ..\..\data\SubaROM\subaru-navi.iso "Zürich" "Bahnhofstrasse" 42
go run . nav ..\..\data\SubaROM\subaru-navi.iso "Zürich;Bahnhofstrasse;42" "Kloten;Flughafenstrasse;1" ..\..\data\extracted\maps\zurich_nav
```
