# Phase 1: KIWI Routing Graph (`STDKIR.KWI` & `ALLDATA.KWI` Linkages)

This document details the verified routing graph structures stored inside `STDKIR.KWI` (`1,711,553,706` bytes, `2` extents) and how they link 1-to-1 with street segments in `ALLDATA.KWI` Frame 0. All analysis and pathfinding were verified zero-copy against `data/SubaROM/subaru-navi.iso` via [tools/kiwi-inspect](../tools/kiwi-inspect/).

## `STDKIR.KWI` Master Container & Directory

- **Header (`+0x00..+0xAF`):**
  - `+0x00` (`uint16 BE`): `hdrWords = 0x0041` (`130` bytes)
  - `+0x04` (`uint32 BE`): `totalDirEntries = 0x00003AC8` (`15,048` entries)
  - `+0x40..+0x7F`: `4 × 16`-byte routing level descriptors (`+0x04 uint16 BE` counts: Level `0 = 12,878`, Level `1 = 159`, Level `2 = 387`, Level `3 = 1,623`; `1 + 159 + 387 + 1,623 + 12,878 = 15,048`).
- **Directory Table (`+0xB0`, `24`-byte stride):**
  - `+0x00` (`uint16 BE`): `Flags` (`0x0001` backbone, `0x0000` local, etc.)
  - `+0x02` (`uint32 BE` + `uint16 BE`): 6-byte KIWI `(packedAddr, len32)` pointer (same formula as `ALLDATA.KWI`)
  - `+0x08..+0x13` (`4 × 3`-byte signed BE): `MaxLat24`, `MinLat24`, `MinLon24`, `MaxLon24` (`(signed24 << 8) / 7,372,800.0`)
  - `+0x14` (`uint32 BE`): `RegionID`

### Verified Zürich Routing Blocks

| Directory Index | Coverage | Offset (`STDKIR.KWI`) | Size | Block ID | Nodes | Links | One-Way Links | Prohibited Turns |
| ---: | --- | --- | ---: | --- | ---: | ---: | ---: | ---: |
| `52` | Zürich / Ostschweiz backbone | `0x001CFFA0` | `47,168` B | `0x0033` | `1,055` | `1,284` | `1,086` | `178` |
| `14163` | Zürich West / Limmattal | `0x625F8860` | `65,888` B | `0x02E2` | `895` | `1,349` | `355` | `382` |
| `14164` | Zürich City / East / Kloten | `0x626089C0` | `79,712` B | `0x02E3` | `1,176` | `1,815` | `936` | `445` |

## Routing Block Structure (RPMF)

Each routing block starts with `uint16 BE hdrWords` (`0x0037` = `110` bytes), `uint16 BE BlockID` (`+0x02`), `15 × 6`-byte subframe descriptors `(uint32 BE offsetWords, uint16 BE sizeWords)` at `+0x08..+0x61`, and a `12`-byte 24-bit bounding box at `+0x62..+0x6D`.

### Subframe 0 (`SF0`) — Junction / Node Table
- `18`-byte header (`0x0009` words): `+0x02` `NodeCount`, `+0x04` `LinkCount`, `+0x0A` `BoundaryNodeCount`, `+0x10` entry size (`6` bytes).
- Each `6`-byte node entry encodes:
  - `+0x00` (`FlagsB0`): `0x02` = boundary node (`8`-byte adjacency records instead of `6`-byte), `0x04` = conditional turn data (`b5 × 4` B), `0x08`/`0x10` = adjacent-level node ID word, `0x40` = cross-parcel descriptor.
  - `+0x01` (`DegFlagsB1`): outgoing edge degree `= ((b1 >> 5) & 7) + 1`.
  - `+0x02..+0x03` (`uint16 BE AdjOffWords`): word offset of this node's records inside `SF1`.
  - `+0x04` (`ProhibTurnCount`): number of `2`-byte prohibited turn pairs following the edges in `SF1`.
  - `+0x05` (`CondTurnCount`): number of conditional turn entries.

### Subframe 1 (`SF1`) — Directed Adjacency & Turn Restrictions
- Outgoing edges (`deg` records per node):
  - **Internal node (`FlagsB0 & 0x02 == 0`, `6` B):** `uint16 TargetNode`, `uint16 LinkIdx` (index into `SF2`), `uint16 CostAndDir` (`DirBit = (w2 >> 13) & 1`, tangent bearing byte `= w2 & 0xFF`).
  - **Boundary node (`FlagsB0 & 0x02 != 0`, `8` B):** same `6` B plus `uint16 TargetBlockID` (`self` or neighbor `BlockID`).
- **Turn restrictions:** `ProhibTurnCount × 2`-byte records `(fromEdge << 4 | toEdge, 0xFF)` explicitly banning `(incomingEdge -> outgoingEdge)` maneuvers through that junction.

### Subframe 2 (`SF2`) — Link Attribute Table
- `6`-byte header followed by `14`-byte link entries:
  - `+0x00` (`uint32 BE`): **`AllDataLinkID`** — matches `ALLDATA.KWI` Frame 0 `Meta14[8:12]` 1-to-1!
  - `+0x04` (`uint16 BE`): `SubLinkCount`
  - `+0x06` (`uint16 BE`): `RoadClass` (`0x0C00` Autobahn, `0x6800`/`0x6C00` trunk/ramp, `0x2800` primary, `0x0800` arterial)
  - `+0x08` (`uint16 BE`): `DirFlags` — **verified one-way bitmask**: `bit 14 (0x4000)` allows forward (`DirBit == 0`), `bit 15 (0x8000)` allows reverse (`DirBit == 1`), so an edge is passable iff `(DirFlags & (1 << (14 + DirBit))) != 0`.
  - `+0x0A` (`uint16 BE`): `LengthMeters` (verified against Euclidean WGS84 distances across `SF7` coordinates).

### Subframe 7 (`SF7`) — Tile-Packed Node Coordinates
- `18`-byte header defining `(dLat24, dLon24)`, tile origin table (`6` B per tile), and `NodeCount × 4`-byte packed coordinates:
  - `tileIdx = v >> 24`, `localX = (v >> 12) & 0xFFF`, `localY = v & 0xFFF`
  - `Lat = tile.Lat + (localY / 4096.0) * dLat`, `Lon = tile.Lon + (localX / 4096.0) * dLon`

### Ancillary Subframes (`SF3`, `SF5`, `SF8`, `SF9`, `SF14`)
Preserved verbatim in `RoutingBlock.RawSubframes`, enabling **100% bit-exact (`bytes.Equal`) decode → encode round-trip** across all three Zürich verification blocks (`Idx 52`, `Idx 14163`, `Idx 14164`).

## `ALLDATA.KWI` Frame 0 Routing Linkage (`Meta14` & `ConnTrailer`)

- Inside each Frame 0 road record's `Meta14` (`+0x06..+0x13`):
  - `+0x00..+0x01`: `PtrTableWords`
  - `+0x06..+0x07`: `RoadClassFlags` (`0x0D90`/`0x0DD0` Autobahn, `0x2C90` primary, `0x3890` secondary, `0x5880` collector, `0x7880`/`0x8800` local)
  - `+0x08..+0x0B`: **`GlobalLinkID`** (`uint32 BE`, identical to `STDKIR.KWI` `SF2.AllDataLinkID`)
  - `+0x0C..+0x0D`: `MidNodeCount` (`NodeCount - 2`)
- Inside `ConnTrailer`:
  - First `NodeCount × 8` bytes flag dead-ends when bytes `1..3 == 0xFF 0xFF 0xFF`.
  - The trailing `PtrTableWords × 2` pointer table carries explicit `02 8E <uint16 BE LengthMeters>` distance tags on trunk/highway links.

## Verified Pathfinding Output (Zürich HB → Kloten)

Running the edge-state Dijkstra router across stitched `STDKIR.KWI` blocks (`5` blocks, `4,661` nodes) with `ALLDATA.KWI` street-name resolution (`go run . route ..\..\data\SubaROM\subaru-navi.iso 47.3779 8.5402 47.4500 8.5620 ..\..\data\extracted\maps\zurich_route`):
- **Distance & time:** `13.05 km` (`37` segments), `16.1 min` estimated
- **Linkages & restrictions:** `24` exact `AllDataLinkID` matches + `12` geometric fallback matches; `116` prohibited turns avoided
- **Path highlights:** `KANONENGASSE` → `MILITÄRSTRASSE` → `HOHLSTRASSE` → `HARDBRÜCKE` (`E41`) → `ESCHER-WYSS-PLATZ` → `WIPKINGERBRÜCKE` → `HÖNGGERSTRASSE` → `LIMMATTALSTRASSE` → `WEHNTALERSTRASSE` → `ZÜRICH-AFFOLTERN` → `Nordring` motorway (`zurich_route.png` / `.svg`).

## Reproducible Commands

Run from `tools/kiwi-inspect/`:

```powershell
go test -count=1 -v ./...
go run . kir ..\..\data\SubaROM\subaru-navi.iso
go run . route ..\..\data\SubaROM\subaru-navi.iso 47.3779 8.5402 47.4500 8.5620 ..\..\data\extracted\maps\zurich_route
```
