# Phase 2 — End-to-End OpenStreetMap → KIWI Converter (`osm2kiwi`)

## Overview

`tools/kiwi-inspect` now includes a pure Go standard-library OpenStreetMap compiler and verification comparator (`osm.go`, `osm_convert.go`, `patch.go`, `compare.go`) exposed via the `osm2kiwi` and `compare` CLI subcommands. It converts `.osm`, `.osm.gz`, `.xml`, and `.osm.pbf` extracts into self-verified DENSO/KIWI binary navigation artifacts:

1. **`ALLDATA.KWI` Level 0 Parcels** (`parcels/L0_<latCell>_<lonCell>.bin`): Frame 0 (RDF road hierarchy + `Meta14` `GlobalLinkID` & `RoadClassFlags` + `0x028E` `LengthMeters`), Frame 1 (BDF polygons/polylines clipped to the parcel grid), Frame 2 (NDF street/municipality strings, highway shields, area labels).
2. **`STDKIR.KWI` Routing Block** (`routing/stdkir_block.bin`): RPMF container with `SF0` nodes, `SF1` bidirectional adjacency edges + `ProhibTurns` from OSM `type=restriction` relations, `SF2` link attributes (`AllDataLinkID`, `RoadClass`, `DirFlags` one-way bitmasks, `LengthMeters`), and `SF7` 24-bit tile-packed WGS84 coordinates.
3. **`IDX/SADSR` Address Index** (`address/sadsr_custom.idx`): `DFSR` container with `CITY P4` (`ARCD`), `SC P2` / `SC P4` street trie, and `ADDRESS RANGE P4` (`hausnummer`, `postcode`, `16"`/`24-bit` coordinates, and matching 32-bit `LinkID`).
4. **Verification Render, Manifest & 1:1 Comparator** (`map.png`, `map.svg`, `manifest.json`) plus optional **read-only `ALLDATA.KWI` Level 0 Patch Plan** against `subaru-navi.iso`, **offline route check**, and **side-by-side comparison against the original 2005 DVD (`compare`)**.

All output binaries are immediately round-trip self-verified in memory (`ParseParcelBytes` ↔ `EncodeParcel`, `ParseRoutingBlock` ↔ `EncodeRoutingBlock`, and `OpenAddressIndex` ↔ `LoadCities`).

## Input Parsers (`tools/kiwi-inspect/osm.go`)

| Format | Pipeline | Dependencies |
| --- | --- | --- |
| `.osm` / `.xml` | Streaming `encoding/xml` decoder (`ParseOSMXML`) | Go stdlib |
| `.osm.gz` / `.xml.gz` | `compress/gzip` → `ParseOSMXML` | Go stdlib |
| `.osm.pbf` | Pure-Go protobuf wire decoder (`BlobHeader`, raw/zlib `Blob`, `PrimitiveBlock`, `StringTable`, `DenseNodes` delta/zigzag, `Way` delta refs, `Relation` members) (`ParseOSMPBF`) | Go stdlib (`compress/zlib`, `encoding/binary`) |

## OSM Tag → KIWI Format Mapping (`tools/kiwi-inspect/osm_convert.go`)

### Geometry Tesselation, Clipping & Dense-City Simplification
- **Level 0 grid mesh**: `1/48°` latitude × `1/32°` longitude (`0.0208333° × 0.03125°`), parcel-local coordinates `X, Y ∈ [0..4096]`.
- **Polylines**: Clipped against `[0..4096] × [0..4096]` using a **Liang-Barsky** segment clipper (`clipLatLonPolylineToCell`), splitting multi-parcel roads seamlessly at parcel borders.
- **Polygons**: Clipped using a **Sutherland-Hodgman** polygon clipper (`clipLatLonPolygonToCell`) with automatic long-edge subdivision (`subdividePolylineDeltas`, max step `120`) and vertex-merge capping (`capBDFPoints`, limit `3,800`) so BDF 12-bit counts and `int8` coordinate deltas (`[-128..127]`) never overflow; also extracts closed `outer` member ways from `type=multipolygon` relations.
- **Real-world dense city handling (`ZurichHB` finding)**: Live urban OSM data (`95,850` nodes, `16,168` ways, `696` relations) initially reached `137,160` bytes in `L0_2274_273` Frame 0, exceeding KIWI's 16-bit word-offset frame limit (`131,070` B). Filtering unnamed `highway=service` ways, `area=yes` pedestrian plazas, `access=private`/`no`, `motor_vehicle=no`, and omitting `leisure=garden`, combined with sub-meter Ramer-Douglas-Peucker simplification (`simplifyPolylineRDP` / `simplifyPolygonRingRDP`, `epsilon=1.5` roads, `epsilon=2.0` BDF) and explicit 16-bit overflow guards in `encode.go` / `stdkir.go`, brought `L0_2274_273.bin` cleanly down to `120,224` B (Frame 0 = `98,692` B) while preserving street names and junction topology.

### Frame 0 (RDF) & `STDKIR` Road Classification

| OSM `highway` tag | Frame 0 `LayerSlot` | `Meta14[6:8]` Flags | `STDKIR` `RoadClass` |
| --- | --- | --- | --- |
| `motorway`, `motorway_link` | `12` | `0x0DD0` | `0x0C00` (Autobahn) |
| `trunk`, `trunk_link` | `10` | `0x2C90` | `0x6800` (Trunk) |
| `primary`, `primary_link` | `10` | `0x2C90` | `0x2800` (Primary) |
| `secondary`, `secondary_link` | `9` | `0x3890` | `0x2800` (Regional) |
| `tertiary`, `tertiary_link` | `7` | `0x5880` | `0x0800` (Arterial) |
| `residential`, `unclassified`, `living_street`, `service`, `road` | `4` | `0x7880` | `0x0800` (Local) |

- **1:1 `GlobalLinkID`**: Drivable OSM ways are split at shared intersection nodes (`degree > 1`) into graph links assigned sequential IDs starting from `0x01000001`. The same ID is written into `ALLDATA` Frame 0 `Meta14[8:12]`, `STDKIR` `SF2.AllDataLinkID`, and `SADSR` `AddressRangeRecord.LinkID`.
- **One-way encoding**: `oneway=yes/1/true` (plus `motorway`, `motorway_link`, and `junction=roundabout` unless `oneway=no`) sets `SF2.DirFlags = 0x4000`; `oneway=-1/reverse` sets `0x8000`; bidirectional roads use `0xD813`.
- **Turn restrictions**: OSM relations with `type=restriction` and `restriction=no_*` (`from` way, `via` node, `to` way) compile into `SF1` `ProhibTurn` pairs at `via`.

### Frame 1 (BDF) & Frame 2 (NDF)

| OSM tags | KIWI target | Details |
| --- | --- | --- |
| `natural=water`, `waterway=riverbank`, `landuse=reservoir`, `waterway=dock` (closed) | Frame 1 Slot `7` | Polygon, `FeatureCode = 0x0122` |
| `waterway=river`, `waterway=stream`, `waterway=canal` | Frame 1 Slot `8` | Polyline, `FeatureCode = 0x0123` |
| `landuse=forest`, `natural=wood` (closed) | Frame 1 Slot `2` | Polygon, `FeatureCode = 0x0141` |
| `leisure=park`, `landuse=grass/meadow/recreation_ground` (closed) | Frame 1 Slot `5` | Polygon, `FeatureCode = 0x0522` |
| `railway=rail`, `light_rail`, `tram` | Frame 1 Slot `9` | Polyline, `FeatureCode = 0x0242` |
| `landuse=residential/commercial/industrial/retail` (closed) | Frame 1 Slot `20` | Polygon, `FeatureCode = 0x0131`, `CountryID = 7` |
| `type=multipolygon` (matching BDF tags above) | Frame 1 Slots `2,5,7,20` | Un-tagged closed `outer` member rings |
| Road `name`, `addr:city` | Frame 2 Slot `13` | `street` (`1=`) & `municipality` (`A=`), referenced by Frame 0 `NameSub` word offset |
| Highway `ref` | Frame 2 Slot `10` | Highway shield (`1011` for national/motorway, `1012` for `E*`) |
| `place=city/town/village/suburb/quarter/neighbourhood/hamlet` | Frame 2 Slot `7` | Area label |

### `SADSR` Address Index (`DFSR`)

Nodes and closed buildings tagged with `addr:street` (plus optional `addr:housenumber`, `addr:city`, `addr:postcode`) are grouped by `(city, street, LinkID)` into `AddressRangeRecord` entries linked to the nearest matching road segment. Named roads without explicit `addr:*` points are also indexed at the street level so `Geocode` / `nav` resolves every named road cleanly.

## `ALLDATA.KWI` Level 0 Directory Findings & Patcher (`tools/kiwi-inspect/patch.go`)

Probing the Level 0 directory (`0x077B..0x2000`) in `data/SubaROM/subaru-navi.iso` revealed an intra-sector layout detail in sectors such as `0x0E22` (`0x0711000..0x07117FF`):
- An intra-sector zeroed transition (`00...00 1802` at `+0x580..+0x5A3`) shifts valid 6-byte directory entries from `align=2` at the start of the sector to `align=4` starting at `+0x5A4`.
- A naive fixed-alignment per-sector scan misses parcels after such transitions (including downtown Zürich `ZurichHB`).
- `locateLevel0SlotsBatch` / `PlanAllDataPatch` therefore reads the directory once, recovers connected parcels via lightweight `+0x70` 8-neighbor header BFS (`discoverLevel0ParcelsNear`), and locates every 6-byte pointer offset across the raw directory buffer using exact `bytes.Index` scans (`findExactDirPtrOffsets`).

Verified `ALLDATA Patch Plan` matches against the original disc (`zurich_hb_sample.osm`, 4 Level 0 cells):

| Cell `(lat, lon)` | Origin | `ALLDATA.KWI` Dir Offset | Original Parcel Offset & Size | New OSM Size | Neighbor Back-Refs |
| --- | --- | --- | --- | --- | --- |
| `(2273, 273)` | `47.35417, 8.53125` | `ALLDATA+0x07116CA` | `+0x47A89160` (`117,536` B) | `1,152` B | `8` |
| `(2273, 274)` | `47.35417, 8.56250` | `ALLDATA+0x07116D0` | `+0x47AE02A0` (`47,360` B) | `480` B | `8` |
| `(2274, 273)` (`ZurichHB`) | `47.37500, 8.53125` | `ALLDATA+0x071178A` | `+0x47AA6240` (`98,016` B) | `1,664` B | `8` |
| `(2274, 274)` (`Zurichberg`) | `47.37500, 8.56250` | `ALLDATA+0x0711790` | `+0x47AEBC00` (`26,144` B) | `736` B | `8` |

`PatchAllDataFile` operates strictly on an extracted, writable `ALLDATA.KWI` file copy (explicitly refusing `.iso` targets): it inherits the slot's 8 neighbor pointers into `+0x70..+0x9F`, appends the 32-byte-aligned replacement parcel at EOF, and rewrites both the Level 0 directory 6-byte pointer(s) and all neighbor back-reference slots.

### Multi-Cell Alpine Super-Parcel Handling (`hdr[0x0C:0x0E]`)
- Sparse rural and alpine regions in `ALLDATA.KWI` Level 0 merge multiple `1/48° × 1/32°` cells into a single shared super-parcel (for example `4×4` blocks tagged with `hdr[0x0C:0x0E] = 0xA033`, `x/y ∈ [0..28672]`, where all `16` directory entries along row stride `0xC0` = `32 × 6` B point to the same SW origin block, whereas standard `1×1` cells use `0xE000`).
- `EncodeParcel` populates authentic `1×1` DENSO header metadata (`0xE000`, `CountryID = 7`, `[0x02, 0x00, ...]`) on newly built parcels.
- `locateLevel0SlotsBatch` (`parseParcelCellSpan`) supports **single-cell slot splitting**: locating the exact cell entry within the `SpanLat × SpanLon` directory block, inheriting its 8 grid-neighbor pointers using the `0xC0` row stride, leaving the remaining cells of the original super-parcel untouched, and rewiring only adjoining `1×1` neighbor back-references (`VerifyPatchedAllData` + `TestSuperParcelSlotSplit`).

## Usage

```powershell
cd tools\kiwi-inspect

# Compile OSM XML / .osm.gz / .osm.pbf into binary KIWI parcels, STDKIR routing block, SADSR index, and PNG/SVG map
go run . osm2kiwi path\to\extract.osm.pbf out_dir --city "Zürich" --iso ..\..\data\SubaROM\subaru-navi.iso --route "47.3779,8.5403,47.3714,8.5439"

# Re-export a compiled Level 0 .bin parcel via ParseParcelBytes and compare metrics + 1024x1024 side-by-side map against the 2005 DVD
go run . compare ..\..\data\SubaROM\subaru-navi.iso out_dir\parcels\L0_2274_273.bin compare_report

# Extract ALLDATA.KWI (or full DVD root without --only) to a writable build directory
go run . extract ..\..\data\SubaROM\subaru-navi.iso ..\..\data\build\dvd_root --only ALLDATA.KWI

# Patch one or more compiled 1x1 Level 0 parcels into the extracted ALLDATA.KWI copy and verify +0x70 stitching
go run . patch-alldata ..\..\data\build\dvd_root\ALLDATA.KWI out_dir\parcels\L0_2274_273.bin --verify-render ..\..\data\build\verified_3x3
```

## Live Zürich HB Validation: Original 2005 DVD vs. OSM → KIWI Re-Export (`tools/kiwi-inspect/compare.go`)

Live OpenStreetMap XML covering the exact `ZurichHB` Level 0 cell (`47.37500°–47.395833° N`, `8.53125°–8.56250° E`; `95,850` nodes, `16,168` ways, `696` relations fetched from `api.openstreetmap.org` across 20 tiled boxes) was compiled by `osm2kiwi` (`9` touched Level 0 parcels; `STDKIR` block `46,752` B with `1,097` nodes, `1,367` links, `640` one-ways, `34` prohibited turns; live test route `2,017.00 m` / `161.4 s` / `49` steps avoiding `9` blocked turns; `SADSR` DFSR index `59,314` B with `3` cities, `292` streets, `1,414` ranges), and `L0_2274_273.bin` was re-parsed via `ParseParcelBytes` and compared directly against the original 2005 DVD `ZurichHB` parcel (`ALLDATA+0x47AA6240`):

| Metric | Original 2005 DVD (`ZurichHB`) | Live OSM → KIWI → Re-Export (`L0_2274_273.bin`) |
| --- | --- | --- |
| Total parcel size | `98,016` B | `120,224` B |
| Frame 0 (`RDF`, roads) | `80,416` B | `98,692` B |
| Frame 1 (`BDF`, polygons/water/rail) | `980` B | `13,482` B |
| Frame 2 (`NDF`, names/labels) | `15,636` B | `7,870` B |
| Road polylines | `819` (`763` named) | `1,361` (`1,341` named) |
| Unique street names | `315` | `255` |
| Road hierarchy (`MW / Pri / Sec / Loc`) | `0 / 202 / 373 / 244` | `0 / 84 / 444 / 833` |
| BDF features (`Wat/Riv/For/Prk/Rl/Urb`) | `11` (`1 / 3 / 2 / 3 / 1 / 1`) | `602` (`13 / 33 / 5 / 123 / 418 / 10`) |
| NDF labels | `505` | `261` |
| **Street-name overlap** | **`250` common streets** | **`79.4%` of 2005 / `98.0%` of OSM** |

Observed comparison highlights (`compare_side_by_side.png` and `comparison.json`):
- **Pixel-aligned road & hydrography geometry**: Limmat, Sihl confluence at Platzspitz, Zürichberg curves, Schaffhauserplatz, Milchbuck/Winterthurerstrasse, Central, Bahnhofbrücke, and Escher-Wyss-Platz align across both `1024×1024` renders.
- **2005 → current changes & representation differences**: Newly built corridors such as `Robert-Stephenson-Weg` (Europaallee alongside Zürich HB) appear in the OSM build; Frame 1 encodes the full SBB rail yard and tram tracks (`418` railway features vs. `1` simplified rail corridor in 2005) as well as `123` urban parks (`Platzspitz`, etc.); DENSO's 2005 dataset assigned `Primary` classification (`202` polylines) to more city arterials than conservative OSM `primary` (`84`) vs. `secondary`/`tertiary` (`444`) tags.

### Verification Results
- `tools/kiwi-inspect`: `go test -count=1 -v ./...` → **21/21 PASS** (`TestParseOSMXMLAndPBF`, `TestOSMToKiwiFullPipeline`, `TestPatchMiniAllDataParcel`, `TestCompareParcels`, `TestPatchAllDataVerifyRoundTrip`, `TestSuperParcelSlotSplit`, plus all Phase 1 tests).
- Real `2,744,621,057`-byte `ALLDATA.KWI` copy test (`extract` + `patch-alldata --verify-render`): verified clean single-slot super-parcel split (`7,424` B appended at `+0xA3979820`, `3` northern `1×1` neighbor back-refs updated, `VerifyPatchedAllData` PASS across `4` parsed neighbors and `9` stitched parcels).
- `tools/kwi-inspect`: `go test -count=1 -v ./...` → **5/5 PASS**.
- Zürich sample (`data/extracted/osm/zurich_hb_sample.osm`): `4` Level 0 parcels, `13` road segments, `7` BDF features, `6` NDF labels, `11`-node / `13`-link (`3` one-way, `1` `no_right_turn`) `STDKIR` routing block (`640` B), `SADSR` address index (`1` city, `8` streets, `9` ranges, `1,918` B), `4/4` ISO patch-plan `[MATCH]`, and visually verified `map.png` showing the legal detour via `Bahnhofstrasse` → `Bürkliplatz` → `Quaibrücke` → `Limmatquai`.
- Live Zürich HB (`data/extracted/compare/zurich_hb_live.osm`): full end-to-end compilation, `DFSR` geocoding, `49`-step route avoidance (`9` blocked turns), binary re-export via `ParseParcelBytes`, and `250`-street (`98.0%` OSM) match verified via `kiwi-inspect compare`.
