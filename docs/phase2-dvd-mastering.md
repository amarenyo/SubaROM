# DVD mastering and regional integration

**Compatibility warning.** The UDF-only output fails the isolated CDFILE sector 16 check on both firmware variants. See the [disc trace](phase1-disc-trace.md) before using any media.

Run from tools/kiwi-inspect. The input is a read-only UDF image. The second
argument is an existing map copy produced by patch-alldata. The destination
is a single new directory name inside data/build. Keep both outputs separate.

```powershell
$disc = "../../data/SubaROM/subaru-navi.iso"
$map = "../../data/build/map-test/ALLDATA.KWI"
go run . build-dvd-root $disc $map dvd-root --plan
go run . build-dvd-root $disc $map dvd-root
go run . build-dvd-root $disc $map dvd-root --verify
go run . build-dvd-root $disc $map dvd-root --image
```

The builder refuses existing destinations. Treat any output of a failed run
as incomplete. Verification compares the full tree to the original except
for ALLDATA, which must match the supplied copy with an unchanged first
2048 bytes. For growing files it checks the contiguous appended Level 0
parcels via directory lookup, ParseParcel and VerifyPatchedAllData. This
does not authenticate the map or simulate the firmware.

## Layout and capacity

The observed disc contains 200 files and one subdirectory. The test map
grew from 2744621057 to 2744628512 bytes. The complete payload occupies
8376158208 bytes rounded per file to 2048-byte sectors. The mastered
8378548224-byte image leaves 121451776 bytes at a nominal 8500000000
bytes. The [successful DVD+R DL test](phase1-optical-cd.md#vehicle-test-record) used the original ISO. The layer break and exact free space were not measured.

The optional Go writer targets this disc layout only. It streams a new
dvd-root.udf without opening any ISO for writing. It copies the BEA01,
NSR02 and TEA01 sequence from sectors 19 through 21 to 16 through 18,
removing ISO 9660 recognition. The original UDF partition starts at 257.
The writer rounds the third ALLDATA extent up and places overflow in
the checked zero area [4090936,4091072). This limits overflow to 136
sectors even when the physical medium has more room. A fourth short_ad
contains the overflow byte count and partition-relative sector in
little endian. The file entry updates information length (+56), blocks
recorded (+64), allocation descriptor length (+172), CRC length (+10),
CRC (+8) and tag checksum (+4). The original volume ID is retained.
The new image is reopened and compared to the verified tree. An independent
7-Zip test recognized UDF 1.02 and read all files. Vehicle support for
the extra extent and UDF-only recognition is unverified.

## Read-only integration checks

```powershell
go run . audit-region $disc ../../data/extracted/region/osm_build
go run . poi $disc
go run . poi $disc HOTEL
go run . roundtrip $disc 0218210d 028f
go run . kir $disc
go run . search $disc --roundtrip
```

The sample OSM graph has 38 nodes, 36 links and no boundary nodes.
Selecting the smallest covering directory entry per node yields 14073
and 14074. Neither block has a boundary node within 15 m of an OSM node.
Their external edge counts are 55 and 68. Preserve the original boundary
graph and split interior links before considering a replacement. Resolve
turn restrictions and link identifiers before serializing new ranges.
Only one of three OSM city keys matched an original key or comma-qualified
variant. City aliases, street trie branches and area codes need reconciliation.
The audit does not write routing or search data.

The nominal Level 1 directory produced no nearby hits with the current
scanner. Earlier sectors yielded candidates whose zoom assignment is
unconfirmed. In the sample above, the road frame has 370 bytes. An
undecoded record used to disappear on encoding. The decoder now retains
opaque records in order and preserves unusual subsection lengths and node
section counts. Test the mapping between directory ranges and grid scale
before compiling overview geometry.

## POISR107 root name table

DFSR signatures were observed at 0, 0x611390, 0x15906AE and 0x1F04FCC.
The root SRMX pointer list contains big-endian word offsets six bytes
before each IDX/POISR107.IDX marker. Pointer four starts the name records
at 0x6C1CC. The first CITY SRHA pointer bounds them at 0x5C985E.
Bytes 0 and 1 give previous and current word lengths. A zero current
length terminates the chain and the remaining bytes form the final record.
For flag byte +7 values FF, FE, C1 and 61 the first length-prefixed
Latin-1 string begins at +26, +24, +11 and +15 respectively. The first
three variants have a second string. Other fields are preserved verbatim.
The root scan re-encodes 89110 records exactly. Matches can include aliases.
Category associations, child table references and insertion remain open.
