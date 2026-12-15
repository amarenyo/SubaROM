# Phase 1: KIWI Map & Search Index Data (`ALLDATA.KWI`, `INDEXDAT.KWI`, `IDX/`)

This document summarizes the verified navigation map database format, country table, map scale hierarchy, parcel directory structure, and regional search index mapping inside `subaru-navi.iso`.

All analysis was performed read-only and zero-copy directly against `data/SubaROM/subaru-navi.iso` via [tools/kiwi-inspect](../tools/kiwi-inspect/) (no 2.74 GB/1.71 GB map file extraction required).

## Zero-Copy UDF 1.02 Access

- **Volume ID:** `464210-4771` (`2048`-byte logical blocks, single read-only partition)
- **Indexed Contents:** `200` files in `1` subdirectory (`IDX/`), `8,375,937,676` payload bytes total
- **Multi-extent root containers:** `ALLDATA.KWI` (`2,744,621,057` bytes, `3` extents) and `STDKIR.KWI` (`1,711,553,706` bytes, `2` extents)

## `ALLDATA.KWI` Master Database (`KIWI01-22-00`)

### Sector 0 (`0x0000`) — Volume Header
- **Spec string (`+0x0C`):** `AFEU:2.47,AGEU:2.47`
- **Format version (`+0xA0`):** `FORMAT VERSION KIWI01-22-00`
- **Data version (`+0xE0`):** `DATA VERSION 04/12/13/01`
- **Format title (`+0x120`):** `EU A-Format 2.47`
- **Internal version (`+0x1A8`):** `V 02.02.12`
- **Languages (`+0x5B`):** `usenggerfrespaitadutswedanpornorfin` (12 languages: US English, UK English, German, French, Spanish, Italian, Dutch, Swedish, Danish, Portuguese, Norwegian, Finnish)
- **Grid/bounding values (`+0x1C8..+0x1D5`):** `0x0D2F`, `0x8D2F`, `0x1FEF`, `0x0EF1`
- **Sector size (`+0x1DA`):** `2048` bytes

### Sector 1 (`0x0800`) — External KWI References
References companion database files on the disc:
`STDKIR.KWI`, `INDEXDAT.KWI`, `STDVCE.KWI`, `HWMAP.KWI`, `DICVCE56.KWI`, `KGRPDAT.KWI`, `PCT2MAN.KWI`.

### Sector 2 (`0x1000`) — Country Table (`21` Entries)
Entries use a `55`-byte (`0x37`) stride starting at `0x1037` (country ID, 3-char ISO3 code, driving side flags `01 00` = right-hand traffic vs. `00 01` = left-hand traffic, and default language):

| ID | Hex | ISO3 | Default Lang | Driving Side |
| ---: | --- | --- | --- | --- |
| 1 | `0x01` | `ita` | `ita` | RHT (right) |
| 2 | `0x02` | `fra` | `fre` | RHT (right) |
| 3 | `0x03` | `deu` | `ger` | RHT (right) |
| 4 | `0x04` | `bel` | `fre` | RHT (right) |
| 5 | `0x05` | `nld` | `dut` | RHT (right) |
| 6 | `0x06` | `lux` | `fre` | RHT (right) |
| 7 | `0x07` | `che` | `ger` | RHT (right) |
| 8 | `0x08` | `aut` | `ger` | RHT (right) |
| 9 | `0x09` | `vat` | `ita` | RHT (right) |
| 10 | `0x0A` | `mco` | `fre` | RHT (right) |
| 11 | `0x0B` | `lie` | `ger` | RHT (right) |
| 12 | `0x0C` | `smr` | `fre` | RHT (right) |
| 13 | `0x0D` | `esp` | `spa` | RHT (right) |
| 14 | `0x0E` | `swe` | `swe` | RHT (right) |
| 15 | `0x0F` | `gbr` | `eng` | LHT (left) |
| 19 | `0x13` | `dnk` | `dan` | RHT (right) |
| 20 | `0x14` | `and` | `spa` | RHT (right) |
| 21 | `0x15` | `irl` | `eng` | LHT (left) |
| 22 | `0x16` | `nor` | `nor` | RHT (right) |
| 23 | `0x17` | `fin` | `fin` | RHT (right) |
| 24 | `0x18` | `prt` | `por` | RHT (right) |

### Sector 3 (`0x1800`) — Map Scale & Level Hierarchy (`6` Entries)
Six level descriptors (`0xAA`-byte spacing) define the zoom/scale ranges and link (from `0x1C1C` onward) to level/sub-layer block-set sector pointers:

| Level | Header Offset | Scale / Unit Values (`uint32 BE`) | Notes |
| ---: | --- | --- | --- |
| 0 | `0x181E` | `40000` .. `80000` | Overview / coarse mesh |
| 1 | `0x18C8` | `10000` .. `20000` | 4× finer zoom |
| 2 | `0x1972` | `2500` .. `5000` | 4× finer zoom |
| 3 | `0x1A1C` | `625` .. `1250` | Detailed street level |
| 4 | `0x1AC7` | `40000` .. `80000` | Auxiliary / regional layer |
| 5 | `0x1B71` | `5000` .. `10000` (`20000` follows) | Auxiliary / sub-layer |

### Sector 4+ (`0x2000`+) — Parcel Directory & Geometry Decoding

#### Packed 6-Byte Parcel Pointers
Parcel pointers (in both level directories and per-parcel neighbor lists) use a 6-byte big-endian record `(uint32 packedAddr, uint16 len32)`:

$$\text{byteOffset} = (\text{packedAddr} \gg 8) \times 2048 + (\text{packedAddr} \ \& \ \text{0x3F}) \times 32, \qquad \text{byteLength} = \text{len32} \times 32$$

- Level directories span continuous 6-byte streams across sectors `0x020D`–`0x1FFF` (with Level 0 starting at `0x077B`, yielding `134,586` unique non-empty parcels across Europe).
- Level 0 parcels form a regular **`1/48°` lat × `1/32°` lon** (`0.020833° × 0.03125°`) mesh with local coordinates `X, Y ∈ [0..4096]` (`X` = East, `Y` = North).

#### Parcel Data Management Frame (PDMF) Header
- `+0x00` (`uint16 BE`): PDMF header size in 16-bit words (`0x004E`–`0x0053`)
- `+0x02` (`uint32 BE`): Origin latitude (`bit 31` = South, scale `1 / (3600 × 2048)° = 1 / 7,372,800°`)
- `+0x06` (`uint32 BE`): Origin longitude (`bit 31` = West, scale `1 / 7,372,800°`)
- `+0x28` (`5 × 6` bytes): Frame table `(uint32 BE offsetWords, uint16 BE sizeWords)`:
  - Frame `0`: **Road Data Frame (RDF)**
  - Frame `1`: **Background Data Frame (BDF)** (landuse/water polygons; pending decode)
  - Frame `2`: **Name Data Frame (NDF)** (ISO 8859-1 road/city/highway labels)
  - Frames `3`–`4`: DENSO extension frames (`0F 67 88 00 ...`)
- `+0x70` (`8 × 6` bytes): Adjacent parcel pointers (`N, NE, E, SE, S, SW, W, NW`)

#### Frame 0 — Road Data Frame (RDF)
- Header starts with `uint16 BE hdrWords` (typically `0x0030` = `96` bytes), `6` metadata bytes (`+0x02..+0x07`), and `4`-byte road-layer slots `(uint16 BE layerOffsetWords, uint16 BE recordCount)` from `+0x08` (non-road extension slots starting with `0x0F67`, e.g. Slot `18`, follow at higher slot indices).
- Hierarchical road slot mapping verified on Zürich Level 0: Slots `3`–`4` = local/residential streets, Slots `7`–`8` = collector roads, Slots `9`–`10` = primary/trunk arteries (`SEESTRASSE`, `ALTE LANDSTRASSE`), Slot `12` = motorways (`A3`, `E41`, `A1`).
- Each road record begins with an optional `2`-byte prefix marker (`>= 0xC000`, e.g. `0xE000` on record `0` of each slot) followed by `uint16 BE recWords` (record length in `16`-bit words).
- Inside the record body (`24`-byte header at `+0x00..+0x17`):
  - `+0x00` (`uint16 BE`): `Attr` (e.g. `0x880D`)
  - `+0x02` (`uint16 BE`): `NodeFlags` (`& 0xF000`, e.g. `0x4000`) | `NodeCount` (`& 0x0FFF`)
  - `+0x04` (`uint16 BE`): `NodeSecWords` (exact word length of node geometry section)
  - `+0x06..+0x13` (`14` bytes): Road class / link metadata
  - `+0x14` (`uint16 BE`): `NameSubWords` (word length of name-reference sub-block in trailer)
  - `+0x16` (`uint16 BE`): `PostSubWords` (word length of final trailer sub-block after `NameSub`)
- Node section (`+0x18`, length `NodeSecWords × 2` bytes):
  - Each node stores `rawShapeWord` (`ShapeFlags = & 0xFC00`, `ShapeCount = & 0x03FF`), `uint16 BE X`, `uint16 BE Y`, followed by `ShapeCount` cumulative signed delta pairs `(int8 dx, int8 dy)`. Masking `ShapeCount` with `0x03FF` resolves `100%` of records (`1,319 / 1,319` across Kilchberg, Zürich HB, and Zürichberg).
- Trailer after nodes (`ConnTrailer` + `NameSub` + `PostSub`):
  - `NameSub` starts at `len(rec) - (NameSubWords + PostSubWords) × 2` with `uint16 BE NameSubWords`, `uint16 BE NameFlags`, and `uint16 BE` **word offsets** directly referencing Frame 2 (`NDF`) Slot `13` records (resolving street names and municipalities, e.g. `BAHNHOFSTRASSE (ZÜRICH)`).

#### Frame 1 — Background Data Frame (BDF)
- Header starts with `uint16 BE hdrWords` (`0x0041` = `130` bytes) and `32` feature-layer slots `(uint16 BE offWords, uint16 BE sizeWords)` from `+0x02`.
- Each active slot begins with `uint16 BE grpCount`, followed by `grpCount × 4`-byte group headers `(uint16 BE dataOffWords, uint16 BE flagsAndCount)` where `bit 15` (`0x8000`) = polygon area, `bit 14` (`0x4000`) = open polyline, and `& 0x0FFF` = record count.
- Each BDF record contains `recWords`, `ptWord` (`PtFlags = & 0xF000`, `DeltaCount = & 0x0FFF`), `FeatureCode`, `SubHeader`, `StartX`, `StartY`, and `DeltaCount` signed `(int8 dx, int8 dy)` deltas:
  - **Standard records (`(ptWord & 0xE000) != 0`)**: `recWords == 6 + DeltaCount`, `shift = 0`.
  - **Scaled/admin records (`(ptWord & 0xE000) == 0`)**: `recWords == 7 + DeltaCount`, coordinate shift `SubHeader & 0xFF` (e.g. `0x0806` -> `dx << 6, dy << 6`), plus trailing `uint16 BE CountryID` (e.g. `0x0007` = `che`).
- Verified feature codes: `0x0121`–`0x0123` (Slots `7`–`8`, water lakes/rivers/streams), `0x0141` (Slot `2`, forest/woods), `0x0522`/`0x0480`/`0x0464` (Slot `5`, parks/open space), `0x0242` (Slot `9`, railways), `0x0131` (Slot `20`, urban areas).

#### Frame 2 — Name Data Frame (NDF)
- Header starts with `uint16 BE hdrWords` (`0x0021` = `66` bytes) and `16` label slots `(uint16 BE offWords, uint16 BE recCount)` from `+0x02`.
- Every record starts with `uint16 BE recWords` and is addressed by Frame 0 using its frame-relative **`WordOffset = byteOffset / 2`**:
  - **Slot `7`** (area/district labels): local `(X, Y)` + `0x8000` + `strWords` + ISO 8859-1 string (e.g. `ZÜRICHBERG`, `KÄFERBERG`).
  - **Slot `10`** (highway route shields): local `(X, Y)` + shield code length + shield code `\t` route number (e.g. `1011\tA3`, `1012\tE41`, `A1`, `A51`).
  - **Slot `13`** (street & municipality strings): `10`-byte metadata + `strWords` + NUL-padded ISO 8859-1 string prefixed with `1=` (road name) or `A=` (municipality hierarchy).

#### Bit-Exact Round-Trip Encoding & Map Rendering
- Verified **100% bit-exact (`bytes.Equal`)** decode → encode round-trip on Frame 0, Frame 1, Frame 2, and full parcels across real Zürich Level 0 parcels (`0x083EC12E` Kilchberg/Lake `38,112` B, `0x08F54C12` Zürich HB `98,016` B, `0x08F5D720` Zürichberg `26,144` B), plus synthetic OSM-style parcel generation via `BuildSyntheticParcel`.
- Rendered `26` contiguous Level 0 parcels around **Zürich (`47.360, 8.545`, radius `0.075°`)** (`10,921` roads with `10,150` named links, `256` BDF polygons/lines, `139` placed SVG labels, `53,238` vertices) to `data/extracted/maps/zurich_l0.png` and `.svg`.

## `INDEXDAT.KWI` & Regional `IDX/` Search Slices (`100`–`115`)

- **`INDEXDAT.KWI`** (`169,568` bytes): Header `DCTR2.47_EU`, vendor `DENSO CORPORATION`, label `US INDEX SEARCH`, linking search categories (`ZONE SELECT`, `SEARCH ZONE`, `STREET ADDRESS`, etc.) to the `IDX/*.IDX` files (`DFSR`/`DFSA`/`DFSM` tables).
- Joining **`IDX/ZONESEL.IDX`** (`3,512` bytes) with **`IDX/ZONEZSRC.IDX`** (`6,384` bytes) yields the complete mapping from Search Zone Code (`SZCD`) to all `16` regional index files (`100`–`115`):

| `SZCD` | Code | Region ID | `SADSR` File Size | English Zone Name | German Zone Name |
| --- | --- | --- | ---: | --- | --- |
| `0x02000001` | `A` | `106` | `32,984,910` B | Austria, Liechtenstein | Österreich, Liechtenstein |
| `0x02000003` | `B` | `103` | `49,228,234` B | Belgium | Belgien |
| **`0x02000004`** | **`CH`** | **`107`** | **`35,323,236` B** | **Switzerland, Liechtenstein** | **Schweiz, Liechtenstein** |
| `0x02000005` | `D` | `101` | `266,403,218` B | Germany | Deutschland |
| `0x02000006` | `DK` | `109` | `29,719,430` B | Denmark | Dänemark |
| `0x02000007` | `E` | `111` | `91,912,316` B | Spain, Andorra | Spanien, Andorra |
| `0x02000008` | `F` | `102` | `429,530,588` B | France, Monaco, Andorra | Frankreich, Monaco, Andorra |
| `0x0200000A` | `UK` | `100` | `173,520,794` B | United Kingdom | Großbritannien |
| `0x0200000B` | `I` | `108` | `278,376,608` B | Italy, San Marino, Vatican City | Italien, San Marino, Vatikan |
| `0x0200000C` | `L` | `105` | `2,396,994` B | Luxembourg | Luxemburg |
| `0x0200000E` | `NL` | `104` | `65,950,376` B | The Netherlands | Niederlande |
| `0x0200000F` | `P` | `112` | `19,092,090` B | Portugal | Portogallo |
| `0x02000011` | `S` | `110` | `34,607,162` B | Sweden | Schweden |
| `0x02000013` | `FIN` | `113` | `16,917,476` B | Finland | Finnland |
| `0x02000014` | `IRL` | `114` | `4,203,790` B | Ireland | Irland |
| `0x02000015` | `-` | `115` | `17,078,234` B | Norway | Norwegen |

Direct inspection of `IDX/SADSR107.IDX` (`CH`) confirmed ISO 8859-1 Swiss German, French, and Romansh street names (e.g., `SÄNTISSTRASSE`, `ROMANSHORNERSTRASSE`, `RÜTISTRASSE`, `PESTALOZZISTRASSE`, `RUE DE LA BLANCHERIE`, `CHESA BLANCA`).

## Reproducible Commands

Run from `tools/kiwi-inspect/`:

```powershell
go test -count=1 -v ./...
go run . udf ..\..\data\SubaROM\subaru-navi.iso
go run . alldata ..\..\data\SubaROM\subaru-navi.iso
go run . parcels ..\..\data\SubaROM\subaru-navi.iso
go run . index ..\..\data\SubaROM\subaru-navi.iso
go run . find ..\..\data\SubaROM\subaru-navi.iso 47.3769 8.5417
go run . render ..\..\data\SubaROM\subaru-navi.iso 47.360 8.545 ..\..\data\extracted\maps\zurich_l0 0.075
go run . roundtrip ..\..\data\SubaROM\subaru-navi.iso
go run . kir ..\..\data\SubaROM\subaru-navi.iso
go run . route ..\..\data\SubaROM\subaru-navi.iso 47.3779 8.5402 47.4500 8.5620 ..\..\data\extracted\maps\zurich_route
go run . search ..\..\data\SubaROM\subaru-navi.iso --roundtrip
go run . nav ..\..\data\SubaROM\subaru-navi.iso "Zürich;Bahnhofstrasse;42" "Kloten;Flughafenstrasse;1" ..\..\data\extracted\maps\zurich_nav
```

For full `STDKIR.KWI` routing graph decoding, one-way/turn-restriction handling, and pathfinding, see [Phase 1 KIWI routing graph](phase1-kiwi-routing.md); for `IDX/SADSR107.IDX` address geocoding, see [Phase 1 KIWI address index](phase1-kiwi-address-index.md).
