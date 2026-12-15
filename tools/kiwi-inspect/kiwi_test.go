package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecodeDString(t *testing.T) {
	latin := []byte{8, 'A', 'L', 'L', 'D', 'A', 'T', 'A', '.', 'K', 'W', 'I', 0}
	if got := decodeDString(latin); got != "ALLDATA.KWI" {
		t.Fatalf("unexpected Latin-1 D-string: %q", got)
	}
	utf16be := []byte{16, 0, 'I', 0, 'D', 0, 'X', 0, 0}
	if got := decodeDString(utf16be); got != "IDX" {
		t.Fatalf("unexpected UTF-16BE D-string: %q", got)
	}
}

func TestParseAllDataHeaderSynthetic(t *testing.T) {
	buf := make([]byte, 4*udfSectorSize)
	copy(buf[0x0C:], "AFEU:2.47,AGEU:2.47")
	copy(buf[0x5B:], "usengger")
	copy(buf[0xA0:], "FORMAT VERSION KIWI01-22-00")
	copy(buf[0xE0:], "DATA VERSION 04/12/13/01")
	copy(buf[0x120:], "EU A-Format 2.47")
	copy(buf[0x1A8:], "V 02.02.12")
	binary.BigEndian.PutUint16(buf[0x1DA:0x1DC], 2048)

	// Sector 1 external KWI
	copy(buf[0x820:], "STDKIR.KWI")

	// Sector 2 country table: 55-byte stride starting at 0x37 (`p+19..p+22` = DefaultLang)
	binary.BigEndian.PutUint16(buf[0x1000:0x1002], 0x02A7)
	p := 0x1037
	buf[p] = 7
	copy(buf[p+1:p+4], "che")
	buf[p+4] = 1
	buf[p+5] = 0
	copy(buf[p+19:p+22], "ger")

	// Sector 3 level 0 at 0x1E (within Sec 3)
	lv := 0x181E
	buf[lv] = 0x02
	buf[lv+2] = 0x30
	binary.BigEndian.PutUint32(buf[lv+3:lv+7], 40000)
	binary.BigEndian.PutUint32(buf[lv+7:lv+11], 80000)

	info, err := ParseAllDataHeader(&byteReaderAt{buf}, int64(len(buf)))
	if err != nil {
		t.Fatalf("ParseAllDataHeader failed: %v", err)
	}
	if info.FormatVersion != "FORMAT VERSION KIWI01-22-00" || info.SectorSize != 2048 {
		t.Fatalf("unexpected header: %+v", info)
	}
	if len(info.Countries) != 1 || info.Countries[0].ISO3 != "che" || info.Countries[0].DefaultLang != "ger" {
		t.Fatalf("unexpected countries: %+v", info.Countries)
	}
	if len(info.Levels) != 1 || info.Levels[0].MinScale != 40000 || info.Levels[0].MaxScale != 80000 {
		t.Fatalf("unexpected levels: %+v", info.Levels)
	}
}

func TestParseIndexAndZonesSynthetic(t *testing.T) {
	buf := make([]byte, 256)
	copy(buf[0x00:], "DCTR2.47_EU")
	copy(buf[0x14:], "DENSO CORPORATION")
	copy(buf[0x78:], "US INDEX")

	info, err := ParseIndexDat(&byteReaderAt{buf}, int64(len(buf)))
	if err != nil {
		t.Fatalf("ParseIndexDat failed: %v", err)
	}
	if info.HeaderID != "DCTR2.47_EU" || info.Vendor != "DENSO CORPORATION" || info.IndexLabel != "US INDEX" {
		t.Fatalf("unexpected indexdat info: %+v", info)
	}

	zsb := make([]byte, 0x300)
	binary.BigEndian.PutUint32(zsb[0x220:0x224], 0x02000004)
	zsb[0x226] = 0x07
	copy(zsb[0x230:], "Switzerland, Liechtenstein\x00Schweiz, Liechtenstein\x00")
	for i := 0; i < 12; i++ {
		zsb[0x270+i] = 0x06
	}
	zsb[0x27C] = 2
	copy(zsb[0x27D:], "CH")

	zzb := make([]byte, 0x80)
	binary.BigEndian.PutUint32(zzb[0x20:0x24], 0x02000004)
	copy(zzb[0x2A:], "IDX/SADSR107.IDX")

	maps := BuildZoneMappings(zsb, zzb, nil)
	if len(maps) != 1 || maps[0].RegionID != "107" || maps[0].ShortCode != "CH" {
		t.Fatalf("unexpected zone mappings: %+v", maps)
	}
}

func TestPackedAddrAndCoords(t *testing.T) {
	off, sz := DecodePackedAddr(0x07610C2D, 0x0009)
	if off != 0x07610C*2048+0x2D*32 || sz != 9*32 {
		t.Fatalf("unexpected DecodePackedAddr: off=0x%X sz=%d", off, sz)
	}
	lat := DecodeKiwiCoord(0x12C96000)
	lon := DecodeKiwiCoord(0x83BC4000)
	if math.Abs(lat-42.75) > 1e-6 || math.Abs(lon-(-8.50)) > 1e-6 {
		t.Fatalf("unexpected coords: lat=%.6f lon=%.6f", lat, lon)
	}
}

func TestParseRoadFrameAndRenderSynthetic(t *testing.T) {
	// Road frame with header (0x30 words = 0x60 bytes) and one layer slot at +0x10 pointing to 0x60
	frame := make([]byte, 0x100)
	binary.BigEndian.PutUint16(frame[0:2], 0x0030)
	for p := 8; p < 0x60; p += 4 {
		binary.BigEndian.PutUint16(frame[p:p+2], 0xFFFF)
	}
	binary.BigEndian.PutUint16(frame[0x10:0x12], 0x0030)
	binary.BigEndian.PutUint16(frame[0x12:0x14], 1)

	// Record at 0x60: 0xE000 marker + recWords=21 (42 bytes)
	binary.BigEndian.PutUint16(frame[0x60:0x62], 0xE000)
	binary.BigEndian.PutUint16(frame[0x62:0x64], 21)
	rec := frame[0x64:]
	binary.BigEndian.PutUint16(rec[0:2], 0x880D)
	binary.BigEndian.PutUint16(rec[2:4], 2) // 2 nodes
	// Node 0 at +0x18: shapeCount=1, X=1000, Y=2000, delta=(+50, -30)
	binary.BigEndian.PutUint16(rec[0x18:0x1A], 1)
	binary.BigEndian.PutUint16(rec[0x1A:0x1C], 1000)
	binary.BigEndian.PutUint16(rec[0x1C:0x1E], 2000)
	rec[0x1E] = 50
	rec[0x1F] = 0xE2 // int8(-30)
	// Node 1 at +0x20: shapeCount=0, X=1200, Y=1900
	binary.BigEndian.PutUint16(rec[0x20:0x22], 0)
	binary.BigEndian.PutUint16(rec[0x22:0x24], 1200)
	binary.BigEndian.PutUint16(rec[0x24:0x26], 1900)

	roads, err := ParseRoadFrame(frame)
	if err != nil {
		t.Fatalf("ParseRoadFrame failed: %v", err)
	}
	if len(roads) != 1 || len(roads[0].Points) != 3 {
		t.Fatalf("unexpected roads: %+v", roads)
	}
	if roads[0].Points[1].X != 1050 || roads[0].Points[1].Y != 1970 {
		t.Fatalf("unexpected delta point: %+v", roads[0].Points[1])
	}

	tmp := t.TempDir()
	p := &KiwiParcel{
		Lat:   47.375,
		Lon:   8.500,
		Roads: roads,
		MaxX:  1200,
		MaxY:  2000,
	}
	pngOut := filepath.Join(tmp, "test.png")
	svgOut := filepath.Join(tmp, "test.svg")
	stats, err := RenderMap([]*KiwiParcel{p}, 400, 300, pngOut, svgOut)
	if err != nil {
		t.Fatalf("RenderMap failed: %v", err)
	}
	if stats.Roads != 1 || stats.Vertices != 3 {
		t.Fatalf("unexpected render stats: %+v", stats)
	}
	if st, err := os.Stat(pngOut); err != nil || st.Size() == 0 {
		t.Fatalf("expected non-empty PNG: %v", err)
	}
	if st, err := os.Stat(svgOut); err != nil || st.Size() == 0 {
		t.Fatalf("expected non-empty SVG: %v", err)
	}
}

func TestParseRoadFrameFlagsAndNames(t *testing.T) {
	// Build a minimal Frame 2 (NDF) with one street in Slot 13 and one municipality.
	nf := &NameFrame{
		HdrWords: 0x0021,
		Slots:    make([]NDFSlot, 16),
	}
	for i := range nf.Slots {
		nf.Slots[i] = NDFSlot{Index: i, OffWords: 0xFFFF}
	}
	streetRec := &NDFRecord{Slot: 13, Kind: "street", Text: "BAHNHOFSTRASSE"}
	muniRec := &NDFRecord{Slot: 13, Kind: "municipality", Text: "ZÜRICH"}
	nf.Slots[13].Records = []*NDFRecord{streetRec, muniRec}
	f2Bytes, err := EncodeNameFrame(nf)
	if err != nil {
		t.Fatalf("EncodeNameFrame failed: %v", err)
	}
	parsedNF, err := ParseNameFrame(f2Bytes)
	if err != nil {
		t.Fatalf("ParseNameFrame failed: %v", err)
	}
	if got := parsedNF.ByWordOffset[streetRec.WordOffset]; got == nil || got.Text != "BAHNHOFSTRASSE" || got.Kind != "street" {
		t.Fatalf("unexpected NDF street entry: %+v", got)
	}

	// Build Frame 0 (RDF) testing nodeCount flag 0x4000 and shapeCount flags 0x0400/0x0800/0x4000 + NameSub linking.
	nameSub := make([]byte, 8)
	binary.BigEndian.PutUint16(nameSub[0:2], 4)
	binary.BigEndian.PutUint16(nameSub[2:4], 0xE000)
	binary.BigEndian.PutUint16(nameSub[4:6], streetRec.WordOffset)
	binary.BigEndian.PutUint16(nameSub[6:8], muniRec.WordOffset)

	rf := &RoadFrame{
		HdrWords: 0x0030,
		Slots:    make([]RoadLayerSlot, 22),
	}
	for i := range rf.Slots {
		rf.Slots[i] = RoadLayerSlot{Index: i, OffWords: 0xFFFF}
	}
	rf.Slots[10].Roads = []RoadPolyline{
		{
			LayerSlot:    10,
			PrefixMarker: 0xE000,
			Attr:         0x880D,
			NodeFlags:    0x4000, // previously broke unmasked nodeCount check
			Nodes: []RoadNode{
				{ShapeFlags: 0x4800, X: 500, Y: 600, Deltas: [][2]int8{{10, -20}}},
				{ShapeFlags: 0x0400, X: 550, Y: 580},
			},
			NameSubWords: 4,
			NameSub:      nameSub,
		},
	}
	f0Bytes, err := EncodeRoadFrame(rf)
	if err != nil {
		t.Fatalf("EncodeRoadFrame failed: %v", err)
	}

	parcelBytes, err := EncodeParcel(&KiwiParcel{
		HdrWords:  0x0050,
		Lat:       47.375,
		Lon:       8.53125,
		RoadFrame: rf,
		Names:     parsedNF,
	})
	if err != nil {
		t.Fatalf("EncodeParcel failed: %v", err)
	}

	parsed, err := ParseParcelBytes(parcelBytes, PackedParcelPtr{}, 0, int64(len(parcelBytes)))
	if err != nil {
		t.Fatalf("ParseParcelBytes failed: %v", err)
	}
	if len(parsed.Roads) != 1 {
		t.Fatalf("expected 1 road, got %d (f0 len=%d)", len(parsed.Roads), len(f0Bytes))
	}
	rd := parsed.Roads[0]
	if rd.NodeFlags != 0x4000 || rd.NodeCount != 2 || len(rd.Points) != 3 {
		t.Fatalf("unexpected road flags/nodes: %+v", rd)
	}
	if rd.StreetName != "BAHNHOFSTRASSE" || len(rd.Municipalities) != 1 || rd.Municipalities[0] != "ZÜRICH" {
		t.Fatalf("unexpected resolved names: street=%q munis=%v", rd.StreetName, rd.Municipalities)
	}
}

func TestParseBackgroundFrameStandardAndScaled(t *testing.T) {
	bf := &BackgroundFrame{
		HdrWords: 0x0041,
		Slots:    make([]BDFSlot, 32),
	}
	for i := range bf.Slots {
		bf.Slots[i] = BDFSlot{Index: i, OffWords: 0xFFFF}
	}
	// Slot 7: standard water polygon (0xE000 | 3 deltas) + open stream polyline (0x4000)
	bf.Slots[7].Groups = []BDFGroup{
		{
			FlagsAndCount: 0x8001,
			IsPolygon:     true,
			Features: []BDFFeature{
				{
					Slot:        7,
					IsPolygon:   true,
					PtFlags:     0xE000,
					FeatureCode: 0x0122,
					SubHeader:   0x0001,
					StartX:      100,
					StartY:      100,
					Deltas:      [][2]int8{{50, 0}, {0, 50}, {-50, 0}},
				},
			},
		},
		{
			FlagsAndCount: 0x4001,
			IsPolyline:    true,
			Features: []BDFFeature{
				{
					Slot:        7,
					IsPolyline:  true,
					PtFlags:     0xE000,
					FeatureCode: 0x0123,
					SubHeader:   0x0001,
					StartX:      200,
					StartY:      200,
					Deltas:      [][2]int8{{30, 40}},
				},
			},
		},
	}
	// Slot 20: scaled urban polygon (PtFlags=0x0000, SubHeader=0x0806 => shift=6, CountryID=7)
	bf.Slots[20].Groups = []BDFGroup{
		{
			FlagsAndCount: 0x8001,
			IsPolygon:     true,
			Features: []BDFFeature{
				{
					Slot:         20,
					IsPolygon:    true,
					PtFlags:      0x0000,
					FeatureCode:  0x0131,
					SubHeader:    0x0806,
					Shift:        6,
					HasCountryID: true,
					CountryID:    7,
					StartX:       0,
					StartY:       0,
					Deltas:       [][2]int8{{64, 0}, {0, 64}, {-64, 0}},
				},
			},
		},
	}

	encoded, err := EncodeBackgroundFrame(bf)
	if err != nil {
		t.Fatalf("EncodeBackgroundFrame failed: %v", err)
	}
	decoded, err := ParseBackgroundFrame(encoded)
	if err != nil {
		t.Fatalf("ParseBackgroundFrame failed: %v", err)
	}
	if len(decoded.Features) != 3 {
		t.Fatalf("expected 3 BDF features, got %d", len(decoded.Features))
	}
	urban := decoded.Features[2]
	if urban.Category() != "urban" || !urban.HasCountryID || urban.CountryID != 7 || urban.Shift != 6 {
		t.Fatalf("unexpected scaled urban feature: %+v", urban)
	}
	if urban.Points[1].X != 4096 || urban.Points[2].Y != 4096 {
		t.Fatalf("unexpected shifted coordinates: %+v", urban.Points)
	}

	reencoded, err := EncodeBackgroundFrame(decoded)
	if err != nil {
		t.Fatalf("re-EncodeBackgroundFrame failed: %v", err)
	}
	if !bytes.Equal(encoded, reencoded) {
		t.Fatalf("BDF round-trip mismatch: %s", firstDiff(encoded, reencoded))
	}
}

func TestSyntheticParcelBuildAndRoundTrip(t *testing.T) {
	raw, err := BuildSyntheticParcel(
		47.375, 8.53125,
		[]SyntheticRoad{
			{
				LayerSlot:    12,
				StreetName:   "A3",
				Municipality: "ZÜRICH",
				Points:       []RoadPoint{{100, 100}, {180, 140}, {600, 500}},
			},
			{
				LayerSlot:    4,
				StreetName:   "SEESTRASSE",
				Municipality: "KILCHBERG",
				Points:       []RoadPoint{{300, 300}, {340, 320}, {380, 360}},
			},
		},
		[]SyntheticPolygon{
			{
				Slot:        7,
				IsPolygon:   true,
				FeatureCode: 0x0122,
				SubHeader:   1,
				Points:      []RoadPoint{{0, 0}, {100, 0}, {100, 100}, {0, 100}},
			},
			{
				Slot:        2,
				IsPolygon:   true,
				FeatureCode: 0x0141,
				SubHeader:   1,
				Points:      []RoadPoint{{500, 500}, {560, 500}, {560, 560}, {500, 560}},
			},
		},
		[]SyntheticLabel{
			{Slot: 10, X: 350, Y: 320, ShieldCode: "1011", Text: "A3"},
			{Slot: 7, X: 530, Y: 530, Text: "ZÜRICHBERG"},
		},
	)
	if err != nil {
		t.Fatalf("BuildSyntheticParcel failed: %v", err)
	}
	if len(raw)%32 != 0 {
		t.Fatalf("expected parcel padded to 32 bytes, got %d", len(raw))
	}

	p, err := ParseParcelBytes(raw, PackedParcelPtr{}, 0, int64(len(raw)))
	if err != nil {
		t.Fatalf("ParseParcelBytes failed: %v", err)
	}
	if len(p.Roads) != 2 {
		t.Fatalf("expected 2 roads, got %d", len(p.Roads))
	}
	if p.Roads[0].StreetName != "SEESTRASSE" && p.Roads[1].StreetName != "A3" {
		t.Fatalf("unexpected road names: %q, %q", p.Roads[0].StreetName, p.Roads[1].StreetName)
	}
	if p.Background == nil || len(p.Background.Features) != 2 {
		t.Fatalf("expected 2 BDF polygons, got %+v", p.Background)
	}

	reencoded, err := EncodeParcel(p)
	if err != nil {
		t.Fatalf("EncodeParcel round-trip failed: %v", err)
	}
	if !bytes.Equal(raw, reencoded) {
		t.Fatalf("synthetic parcel round-trip mismatch: %s", firstDiff(raw, reencoded))
	}
}

func TestRenderMapWithBackgroundAndLabels(t *testing.T) {
	raw, err := BuildSyntheticParcel(
		47.375, 8.53125,
		[]SyntheticRoad{
			{
				LayerSlot:  12,
				StreetName: "LIMMATQUAI",
				Points:     []RoadPoint{{200, 200}, {3500, 3500}},
			},
		},
		[]SyntheticPolygon{
			{
				Slot:        7,
				IsPolygon:   true,
				FeatureCode: 0x0122,
				SubHeader:   1,
				Points:      []RoadPoint{{0, 0}, {100, 0}, {100, 100}, {0, 100}},
			},
			{
				Slot:        2,
				IsPolygon:   true,
				FeatureCode: 0x0141,
				SubHeader:   1,
				Points:      []RoadPoint{{1000, 1000}, {1100, 1000}, {1100, 1100}, {1000, 1100}},
			},
		},
		[]SyntheticLabel{
			{Slot: 10, X: 2000, Y: 2000, ShieldCode: "1011", Text: "A3"},
			{Slot: 7, X: 1050, Y: 1050, Text: "ZÜRICHBERG"},
		},
	)
	if err != nil {
		t.Fatalf("BuildSyntheticParcel failed: %v", err)
	}
	p, err := ParseParcelBytes(raw, PackedParcelPtr{}, 0, int64(len(raw)))
	if err != nil {
		t.Fatalf("ParseParcelBytes failed: %v", err)
	}

	tmp := t.TempDir()
	pngOut := filepath.Join(tmp, "map.png")
	svgOut := filepath.Join(tmp, "map.svg")
	stats, err := RenderMap([]*KiwiParcel{p}, 500, 400, pngOut, svgOut)
	if err != nil {
		t.Fatalf("RenderMap failed: %v", err)
	}
	if stats.Polygons != 2 || stats.NamedRoads != 1 || stats.Labels < 2 {
		t.Fatalf("unexpected render stats: %+v", stats)
	}
	svgBytes, err := os.ReadFile(svgOut)
	if err != nil {
		t.Fatalf("read SVG failed: %v", err)
	}
	svgStr := string(svgBytes)
	if !strings.Contains(svgStr, "<polygon") || !strings.Contains(svgStr, "LIMMATQUAI") || !strings.Contains(svgStr, "ZÜRICHBERG") {
		t.Fatalf("SVG missing expected background/labels")
	}
	if st, err := os.Stat(pngOut); err != nil || st.Size() == 0 {
		t.Fatalf("expected non-empty PNG: %v", err)
	}
}

func TestAllDataRoadRoutingMeta(t *testing.T) {
	var rd RoadPolyline
	rd.NodeCount = 4
	binary.BigEndian.PutUint16(rd.Meta14[0:2], 9)
	binary.BigEndian.PutUint16(rd.Meta14[6:8], 0x0DD0)
	binary.BigEndian.PutUint32(rd.Meta14[8:12], 0x00357E43)
	binary.BigEndian.PutUint16(rd.Meta14[12:14], 2)

	conn := make([]byte, 4*8+9*2)
	// Node 0 dead-end marker at bytes 1..3
	conn[1], conn[2], conn[3] = 0xFF, 0xFF, 0xFF
	// ptrTable at +32 (18 bytes): 38 28 40 23 38 59 02 8E 04 0A 00 03 38 32 38 3A 38 3D
	ptrTbl := conn[32:]
	binary.BigEndian.PutUint16(ptrTbl[6:8], 0x028E)
	binary.BigEndian.PutUint16(ptrTbl[8:10], 1034)
	rd.ConnTrailer = conn

	rm := rd.RoutingMeta()
	if rm.GlobalLinkID != 0x00357E43 || rm.RoadClassFlags != 0x0DD0 || rm.MidNodeCount != 2 {
		t.Fatalf("unexpected Meta14 decode: %+v", rm)
	}
	if !rm.DeadEndStart || rm.DeadEndEnd {
		t.Fatalf("unexpected dead-end flags: %+v", rm)
	}
	if !rm.HasLengthMeters || rm.LengthMeters != 1034 {
		t.Fatalf("expected length 1034m, got %+v", rm)
	}
}

func TestRoutingBlockParseAndRoundTrip(t *testing.T) {
	rb := &RoutingBlock{
		BlockID:           0x02E3,
		HdrWords:          0x0037,
		BoundaryNodeCount: 1,
		SF7HdrWord0:       9,
		SF7RawDLat24:      0x000960,
		SF7RawDLon24:      0x000E10,
		Tiles: []KIRTileOrigin{
			{RawLat24: 0x14C3A0, RawLon24: 0x03BC40},
			{RawLat24: 0x14CD00, RawLon24: 0x03BC40},
		},
		Links: []KIRLink{
			{AllDataLinkID: 0x00739F6E, SubLinkCount: 4, RoadClass: 0x0800, DirFlags: 0xD813, LengthMeters: 382},
			{AllDataLinkID: 0x0075FAA3, SubLinkCount: 6, RoadClass: 0x2800, DirFlags: 0x4000, LengthMeters: 1020},
		},
		Nodes: []KIRNode{
			{
				FlagsB0:      0x00,
				DegFlagsB1:   0x00,
				RawCoordWord: (0 << 24) | (512 << 12) | 512,
				Edges: []KIREdge{
					{TargetNode: 1, LinkIdx: 0, CostAndDir: 0x2010},
				},
			},
			{
				FlagsB0:      0x02,
				DegFlagsB1:   0x20,
				RawCoordWord: (0 << 24) | (1024 << 12) | 1024,
				Edges: []KIREdge{
					{TargetNode: 0, LinkIdx: 0, CostAndDir: 0x0090, IsBoundary: true, TargetBlockID: 0x02E3},
					{TargetNode: 2, LinkIdx: 1, CostAndDir: 0x0020, IsBoundary: true, TargetBlockID: 0x02E3},
				},
				ProhibTurns: []ProhibTurn{{FromEdge: 0, ToEdge: 1, RawByte0: 0x01, RawByte1: 0xFF}},
			},
			{
				FlagsB0:      0x00,
				DegFlagsB1:   0x00,
				RawCoordWord: (1 << 24) | (2048 << 12) | 2048,
				Edges: []KIREdge{
					{TargetNode: 1, LinkIdx: 1, CostAndDir: 0x20A0},
				},
			},
		},
	}

	raw, err := EncodeRoutingBlock(rb)
	if err != nil {
		t.Fatalf("EncodeRoutingBlock failed: %v", err)
	}
	parsed, err := ParseRoutingBlock(raw)
	if err != nil {
		t.Fatalf("ParseRoutingBlock failed: %v", err)
	}
	if parsed.BlockID != 0x02E3 || len(parsed.Nodes) != 3 || len(parsed.Links) != 2 {
		t.Fatalf("unexpected parsed counts: id=0x%X nodes=%d links=%d", parsed.BlockID, len(parsed.Nodes), len(parsed.Links))
	}
	if !parsed.Links[1].IsOneway() || !parsed.Links[1].IsPassable(0) || parsed.Links[1].IsPassable(1) {
		t.Fatalf("unexpected one-way flags on Link 1: 0x%04X", parsed.Links[1].DirFlags)
	}
	if len(parsed.Nodes[1].ProhibTurns) != 1 || parsed.Nodes[1].ProhibTurns[0].FromEdge != 0 || parsed.Nodes[1].ProhibTurns[0].ToEdge != 1 {
		t.Fatalf("unexpected prohib turns: %+v", parsed.Nodes[1].ProhibTurns)
	}
	if parsed.Nodes[2].Lat <= parsed.Nodes[0].Lat {
		t.Fatalf("expected Tile 1 node north of Tile 0 node: %.5f vs %.5f", parsed.Nodes[2].Lat, parsed.Nodes[0].Lat)
	}

	reencoded, err := EncodeRoutingBlock(parsed)
	if err != nil {
		t.Fatalf("re-EncodeRoutingBlock failed: %v", err)
	}
	if !bytes.Equal(raw, reencoded) {
		t.Fatalf("STDKIR round-trip mismatch: %s", firstDiff(raw, reencoded))
	}
}

func TestComputeRouteOnewayAndTurnRestrictions(t *testing.T) {
	blk := &RoutingBlock{
		BlockID: 1,
		Links: []KIRLink{
			// 0: 0->3 direct shortcut allowed ONLY forward (DirBit=0); edge from 0->3 uses DirBit=1 (banned!)
			{AllDataLinkID: 100, RoadClass: 0x0800, DirFlags: 0x4000, LengthMeters: 200},
			// 1: 0 <-> 1 bidirectional 300m
			{AllDataLinkID: 101, RoadClass: 0x0800, DirFlags: 0xD813, LengthMeters: 300},
			// 2: 1 <-> 3 bidirectional 300m (turn from link 1 into link 2 banned at node 1)
			{AllDataLinkID: 102, RoadClass: 0x0800, DirFlags: 0xD813, LengthMeters: 300},
			// 3: 1 <-> 2 bidirectional 250m
			{AllDataLinkID: 103, RoadClass: 0x0800, DirFlags: 0xD813, LengthMeters: 250},
			// 4: 2 <-> 3 bidirectional 250m
			{AllDataLinkID: 104, RoadClass: 0x0800, DirFlags: 0xD813, LengthMeters: 250},
		},
		Nodes: []KIRNode{
			{
				Index: 0, Lat: 47.370, Lon: 8.540,
				Edges: []KIREdge{
					{TargetNode: 1, LinkIdx: 1, DirBit: 0},
					{TargetNode: 3, LinkIdx: 0, DirBit: 1}, // against one-way DirFlags=0x4000!
				},
			},
			{
				Index: 1, Lat: 47.375, Lon: 8.540,
				Edges: []KIREdge{
					{TargetNode: 0, LinkIdx: 1, DirBit: 1}, // slot 0 (reverse of 0->1)
					{TargetNode: 3, LinkIdx: 2, DirBit: 0}, // slot 1 (banned from slot 0)
					{TargetNode: 2, LinkIdx: 3, DirBit: 0}, // slot 2 (detour)
				},
				ProhibTurns: []ProhibTurn{{FromEdge: 0, ToEdge: 1}},
			},
			{
				Index: 2, Lat: 47.375, Lon: 8.545,
				Edges: []KIREdge{
					{TargetNode: 1, LinkIdx: 3, DirBit: 1},
					{TargetNode: 3, LinkIdx: 4, DirBit: 0},
				},
			},
			{
				Index: 3, Lat: 47.380, Lon: 8.545,
				Edges: []KIREdge{
					{TargetNode: 2, LinkIdx: 4, DirBit: 1},
				},
			},
		},
	}

	g := BuildRoutingGraph([]*RoutingBlock{blk})
	res, err := ComputeRoute(g, 47.370, 8.540, 47.380, 8.545, "shortest")
	if err != nil {
		t.Fatalf("ComputeRoute failed: %v", err)
	}
	if len(res.Steps) != 3 || math.Abs(res.TotalMeters-800.0) > 1e-6 {
		t.Fatalf("expected 3-hop 800m detour (0->1->2->3), got %d hops %.1fm: %+v", len(res.Steps), res.TotalMeters, res.Steps)
	}
	if res.Steps[0].To.NodeIdx != 1 || res.Steps[1].To.NodeIdx != 2 || res.Steps[2].To.NodeIdx != 3 {
		t.Fatalf("unexpected route path: %+v", res.Steps)
	}
	if res.BlockedTurnsSeen == 0 {
		t.Fatalf("expected blocked turn to be encountered and avoided")
	}
}

func TestNormalizeSearchKey(t *testing.T) {
	cases := map[string]string{
		"Zürich":       "ZURICH",
		"Bühlrebenweg": "BUHLREBENWEG",
		"Genève":       "GENEVE",
		"Straße":       "STRASSE",
	}
	for in, want := range cases {
		if got := NormalizeSearchKey(in); got != want {
			t.Fatalf("NormalizeSearchKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAddressRecordsEncodeAndRoundTrip(t *testing.T) {
	city := CityRecord{
		PrevWords:       0x13,
		Tag4:            [4]byte{'A', 'R', 'C', 'D'},
		AreaCode:        0x1E4A7F52,
		FGFZ:            0x80,
		KeyName:         "ZURICH",
		DisplayName:     "ZÜRICH",
		HasExplicitName: true,
		STFG:            0x1F,
		NXKDFN:          0x41,
		SCTrieWordOff:   0x00108D8F,
		RLXYFlag:        0x60,
		RawLat24:        0x14D1EA,
		RawLon24:        0x03C0B1,
	}
	cb := EncodeCityRecord(city)
	decCity, err := DecodeCityRecord(0, cb)
	if err != nil {
		t.Fatalf("DecodeCityRecord failed: %v", err)
	}
	if !bytes.Equal(cb, EncodeCityRecord(decCity)) || decCity.DisplayName != "ZÜRICH" || decCity.SCTrieWordOff != 0x00108D8F {
		t.Fatalf("city round-trip mismatch: %+v", decCity)
	}

	st := StreetRecord{
		PrevWords:       0x0B,
		FGFZ:            0x80,
		STFG:            [2]byte{0x7F, 0x00},
		StreetID:        0x00010ED0,
		NXKDFN:          0x51,
		ARWordOff:       0x0006E5A4,
		ARCount:         33,
		KeyName:         "AUMUHLESTRASSE",
		DisplayName:     "AUMÜHLESTRASSE",
		HasExplicitName: true,
	}
	sb := EncodeStreetRecord(st)
	decSt, err := DecodeStreetRecord(sb)
	if err != nil {
		t.Fatalf("DecodeStreetRecord failed: %v", err)
	}
	if !bytes.Equal(sb, EncodeStreetRecord(decSt)) || decSt.DisplayName != "AUMÜHLESTRASSE" || decSt.ARCount != 33 {
		t.Fatalf("street round-trip mismatch: %+v", decSt)
	}

	ar := AddressRangeRecord{
		PrevWords: 0x0E,
		FGSA:      0x41,
		AreaCodes: []uint32{0x1E4A7F5A},
		RawLat24:  0x14D080,
		RawLon24:  0x03C180,
		LinkID:    0x006BBF11,
		STFG:      0x06,
		ZipCode:   "8001",
		HouseA:    3,
		HouseB:    1,
	}
	arb := EncodeAddressRangeRecord(ar)
	decAR, err := DecodeAddressRangeRecord(arb)
	if err != nil {
		t.Fatalf("DecodeAddressRangeRecord failed: %v", err)
	}
	if !bytes.Equal(arb, EncodeAddressRangeRecord(decAR)) || decAR.ZipCode != "8001" || !decAR.HasHouseNums {
		t.Fatalf("address range round-trip mismatch: %+v", decAR)
	}
	lo, hi := decAR.RangeSpan()
	if lo != 1 || hi != 3 {
		t.Fatalf("expected range [1..3], got [%d..%d]", lo, hi)
	}
}

func TestAddressIndexGeocodeSynthetic(t *testing.T) {
	buf := make([]byte, 0xB00)
	copy(buf[0:4], "DFSR")
	binary.BigEndian.PutUint32(buf[4:8], 2)
	binary.BigEndian.PutUint32(buf[8:12], 0xD4) // table1Off = 0x10 + 0xD4*2 = 0x1B8

	putPtrs := func(off int, ptrs []uint32) {
		p := off + 4
		for _, w := range ptrs {
			binary.BigEndian.PutUint32(buf[p:p+4], w)
			binary.BigEndian.PutUint16(buf[p+4:p+6], 8)
			copy(buf[p+6:p+22], "IDX/SADSR107.IDX")
			p += 22
		}
	}
	putPtrs(0x1C0, []uint32{0x300 / 2, 0x320 / 2, 0x340 / 2, 0x400 / 2, 0x500 / 2})
	putPtrs(0x510, []uint32{0x580 / 2, 0x600 / 2, 0x640 / 2, 0x700 / 2, 0x800 / 2})
	putPtrs(0x810, []uint32{0x860 / 2, 0x900 / 2})

	// CITY P4 at 0x400
	cityBytes := EncodeCityRecord(CityRecord{
		Tag4:            [4]byte{'A', 'R', 'C', 'D'},
		AreaCode:        0x1E4A7F52,
		FGFZ:            0x80,
		KeyName:         "ZURICH",
		DisplayName:     "ZÜRICH",
		HasExplicitName: true,
		STFG:            0x1F,
		NXKDFN:          0x41,
		SCTrieWordOff:   0,
		RLXYFlag:        0x60,
		RawLat24:        0x14D1EA,
		RawLon24:        0x03C0B1,
	})
	copy(buf[0x400:], cityBytes)

	// SC P2 trie root at 0x600 -> FNST=0, FNCT=1
	binary.BigEndian.PutUint32(buf[0x600:0x604], 0)
	binary.BigEndian.PutUint32(buf[0x604:0x608], 1)

	// SC P4 at 0x700
	stBytes := EncodeStreetRecord(StreetRecord{
		FGFZ:      0x80,
		STFG:      [2]byte{0x7F, 0x00},
		StreetID:  1,
		NXKDFN:    0x51,
		ARWordOff: 0,
		ARCount:   2,
		KeyName:   "BAHNHOFSTRASSE",
	})
	copy(buf[0x700:], stBytes)

	// AR P4 at 0x900 (2 house ranges)
	ar0 := EncodeAddressRangeRecord(AddressRangeRecord{
		FGSA: 0x41, AreaCodes: []uint32{0x1E4A7F52}, RawLat24: 0x14D080, RawLon24: 0x03C180,
		LinkID: 0x006BBF11, STFG: 0x06, ZipCode: "8001", HouseA: 1, HouseB: 19,
	})
	ar1 := EncodeAddressRangeRecord(AddressRangeRecord{
		FGSA: 0x41, AreaCodes: []uint32{0x1E4A7F52}, RawLat24: 0x14D120, RawLon24: 0x03C190,
		LinkID: 0x006BBF22, STFG: 0x06, ZipCode: "8001", HouseA: 55, HouseB: 21,
	})
	copy(buf[0x900:], ar0)
	copy(buf[0x900+len(ar0):], ar1)

	ai, err := OpenAddressIndex(&byteReaderAt{buf}, int64(len(buf)))
	if err != nil {
		t.Fatalf("OpenAddressIndex failed: %v", err)
	}
	res, err := ai.Geocode("Zürich", "Bahnhofstrasse", 42)
	if err != nil {
		t.Fatalf("Geocode failed: %v", err)
	}
	if len(res) != 1 || res[0].MatchType != "house_exact" || res[0].LinkID != 0x006BBF22 || res[0].Range.ZipCode != "8001" {
		t.Fatalf("unexpected geocode result: %+v", res)
	}
}

type byteReaderAt struct {
	b []byte
}

func (r *byteReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(r.b)) {
		return 0, nil
	}
	n := copy(p, r.b[off:])
	return n, nil
}

// pbEncode helper functions for constructing a valid synthetic .osm.pbf stream in tests.
func pbVarint(u uint64) []byte {
	var tmp [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(tmp[:], u)
	return tmp[:n]
}

func pbZigZag(v int64) uint64 {
	return uint64((v << 1) ^ (v >> 63))
}

func pbTagBytes(field uint64, payload []byte) []byte {
	out := pbVarint((field << 3) | 2)
	out = append(out, pbVarint(uint64(len(payload)))...)
	out = append(out, payload...)
	return out
}

func pbTagVarint(field uint64, v uint64) []byte {
	out := pbVarint((field << 3) | 0)
	out = append(out, pbVarint(v)...)
	return out
}

func pbPackedVarints(vals []uint64) []byte {
	var out []byte
	for _, v := range vals {
		out = append(out, pbVarint(v)...)
	}
	return out
}

func TestParseOSMXMLAndPBF(t *testing.T) {
	const osmXML = `<?xml version="1.0" encoding="UTF-8"?>
<osm version="0.6">
  <node id="101" lat="47.3760" lon="8.5400">
    <tag k="addr:street" v="Bahnhofstrasse"/>
    <tag k="addr:housenumber" v="42"/>
  </node>
  <node id="102" lat="47.3780" lon="8.5400"/>
  <node id="103" lat="47.3780" lon="8.5420"/>
  <way id="201">
    <nd ref="101"/>
    <nd ref="102"/>
    <tag k="highway" v="residential"/>
    <tag k="name" v="Bahnhofstrasse"/>
  </way>
  <way id="202">
    <nd ref="102"/>
    <nd ref="103"/>
    <tag k="highway" v="tertiary"/>
    <tag k="name" v="Uraniastrasse"/>
  </way>
  <relation id="301">
    <member type="way" ref="201" role="from"/>
    <member type="node" ref="102" role="via"/>
    <member type="way" ref="202" role="to"/>
    <tag k="type" v="restriction"/>
    <tag k="restriction" v="no_right_turn"/>
  </relation>
</osm>`

	xmlDS, err := ParseOSMXML(strings.NewReader(osmXML))
	if err != nil {
		t.Fatalf("ParseOSMXML failed: %v", err)
	}

	// Build equivalent PBF binary stream (StringTable + DenseNodes + 2 Ways + 1 Relation).
	strs := []string{
		"",               // 0
		"addr:street",    // 1
		"Bahnhofstrasse", // 2
		"addr:housenumber", // 3
		"42",             // 4
		"highway",        // 5
		"residential",    // 6
		"name",           // 7
		"tertiary",       // 8
		"Uraniastrasse",  // 9
		"type",           // 10
		"restriction",    // 11
		"no_right_turn",  // 12
		"from",           // 13
		"via",            // 14
		"to",             // 15
	}
	var stBuf []byte
	for _, s := range strs {
		stBuf = append(stBuf, pbTagBytes(1, []byte(s))...)
	}

	// DenseNodes: 101 (47.376, 8.540), 102 (47.378, 8.540), 103 (47.378, 8.542) with granularity 100 (1e-7 deg steps).
	dnIDs := pbPackedVarints([]uint64{pbZigZag(101), pbZigZag(1), pbZigZag(1)})
	dnLats := pbPackedVarints([]uint64{pbZigZag(473760000), pbZigZag(200000), pbZigZag(0)})
	dnLons := pbPackedVarints([]uint64{pbZigZag(85400000), pbZigZag(0), pbZigZag(200000)})
	dnKVs := pbPackedVarints([]uint64{1, 2, 3, 4, 0, 0, 0})
	var dnBuf []byte
	dnBuf = append(dnBuf, pbTagBytes(1, dnIDs)...)
	dnBuf = append(dnBuf, pbTagBytes(8, dnLats)...)
	dnBuf = append(dnBuf, pbTagBytes(9, dnLons)...)
	dnBuf = append(dnBuf, pbTagBytes(10, dnKVs)...)

	// Way 201 & Way 202
	var w1Buf []byte
	w1Buf = append(w1Buf, pbTagVarint(1, 201)...)
	w1Buf = append(w1Buf, pbTagBytes(2, pbPackedVarints([]uint64{5, 7}))...)
	w1Buf = append(w1Buf, pbTagBytes(3, pbPackedVarints([]uint64{6, 2}))...)
	w1Buf = append(w1Buf, pbTagBytes(8, pbPackedVarints([]uint64{pbZigZag(101), pbZigZag(1)}))...)

	var w2Buf []byte
	w2Buf = append(w2Buf, pbTagVarint(1, 202)...)
	w2Buf = append(w2Buf, pbTagBytes(2, pbPackedVarints([]uint64{5, 7}))...)
	w2Buf = append(w2Buf, pbTagBytes(3, pbPackedVarints([]uint64{8, 9}))...)
	w2Buf = append(w2Buf, pbTagBytes(8, pbPackedVarints([]uint64{pbZigZag(102), pbZigZag(1)}))...)

	// Relation 301: from=way(1) 201, via=node(0) 102, to=way(1) 202
	var rBuf []byte
	rBuf = append(rBuf, pbTagVarint(1, 301)...)
	rBuf = append(rBuf, pbTagBytes(2, pbPackedVarints([]uint64{10, 11}))...)
	rBuf = append(rBuf, pbTagBytes(3, pbPackedVarints([]uint64{12, 12}))...) // fixed below: idx 10=type? No! vals[0]=11("restriction")
	rBuf = nil
	rBuf = append(rBuf, pbTagVarint(1, 301)...)
	// Wait: let's add "restriction" index properly: strs[11]="restriction" for both key[1] and val[0].
	// strs[10]="type", strs[11]="restriction", strs[12]="no_right_turn".
	rBuf = append(rBuf, pbTagBytes(2, pbPackedVarints([]uint64{10, 11}))...)
	rBuf = append(rBuf, pbTagBytes(3, pbPackedVarints([]uint64{11, 12}))...)
	rBuf = append(rBuf, pbTagBytes(8, pbPackedVarints([]uint64{13, 14, 15}))...)
	rBuf = append(rBuf, pbTagBytes(9, pbPackedVarints([]uint64{pbZigZag(201), pbZigZag(-99), pbZigZag(100)}))...)
	rBuf = append(rBuf, pbTagBytes(10, pbPackedVarints([]uint64{1, 0, 1}))...)

	var pgBuf []byte
	pgBuf = append(pgBuf, pbTagBytes(2, dnBuf)...)
	pgBuf = append(pgBuf, pbTagBytes(3, w1Buf)...)
	pgBuf = append(pgBuf, pbTagBytes(3, w2Buf)...)
	pgBuf = append(pgBuf, pbTagBytes(4, rBuf)...)

	var pbBlock []byte
	pbBlock = append(pbBlock, pbTagBytes(1, stBuf)...)
	pbBlock = append(pbBlock, pbTagBytes(2, pgBuf)...)
	pbBlock = append(pbBlock, pbTagVarint(17, 100)...)

	var zBuf bytes.Buffer
	zw := zlib.NewWriter(&zBuf)
	_, _ = zw.Write(pbBlock)
	_ = zw.Close()

	blob := pbTagBytes(3, zBuf.Bytes())
	var hdr []byte
	hdr = append(hdr, pbTagBytes(1, []byte("OSMData"))...)
	hdr = append(hdr, pbTagVarint(3, uint64(len(blob)))...)

	var pbfStream bytes.Buffer
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(hdr)))
	pbfStream.Write(lenBuf[:])
	pbfStream.Write(hdr)
	pbfStream.Write(blob)

	pbfDS, err := ParseOSMPBF(&pbfStream)
	if err != nil {
		t.Fatalf("ParseOSMPBF failed: %v", err)
	}

	if len(xmlDS.Nodes) != len(pbfDS.Nodes) || len(xmlDS.Ways) != len(pbfDS.Ways) || len(xmlDS.Relations) != len(pbfDS.Relations) {
		t.Fatalf("XML vs PBF count mismatch: xml=(%d,%d,%d) pbf=(%d,%d,%d)",
			len(xmlDS.Nodes), len(xmlDS.Ways), len(xmlDS.Relations),
			len(pbfDS.Nodes), len(pbfDS.Ways), len(pbfDS.Relations))
	}
	if pbfDS.Nodes[101].Tags["addr:housenumber"] != "42" || math.Abs(pbfDS.Nodes[101].Lat-47.3760) > 1e-6 {
		t.Fatalf("unexpected PBF node 101: %+v", pbfDS.Nodes[101])
	}
	if pbfDS.Relations[0].Tags["restriction"] != "no_right_turn" || pbfDS.Relations[0].Members[1].Ref != 102 {
		t.Fatalf("unexpected PBF relation: %+v", pbfDS.Relations[0])
	}
}

func TestOSMToKiwiFullPipeline(t *testing.T) {
	// Spans two Level 0 longitude cells (originLon=8.53125 vs originLon=8.56250 at lon=8.5625),
	// includes oneway, turn restriction, motorway shield A3, BDF lake+forest+railway, and house numbers.
	const sampleOSM = `<?xml version="1.0" encoding="UTF-8"?>
<osm version="0.6">
  <!-- Road network across two parcels: East-West Uraniastrasse (splits into cross-parcel) + North-South Bahnhofstrasse + loop bypass -->
  <node id="1" lat="47.3760" lon="8.5400"/>
  <node id="2" lat="47.3800" lon="8.5400"/>
  <node id="3" lat="47.3800" lon="8.5500"/>
  <node id="4" lat="47.3760" lon="8.5500"/>
  <node id="5" lat="47.3800" lon="8.5700"/>
  <node id="6" lat="47.3820" lon="8.5450" />

  <!-- House number and place nodes -->
  <node id="10" lat="47.3780" lon="8.5401">
    <tag k="addr:city" v="Zürich"/>
    <tag k="addr:street" v="Bahnhofstrasse"/>
    <tag k="addr:housenumber" v="42"/>
    <tag k="addr:postcode" v="8001"/>
  </node>
  <node id="11" lat="47.3790" lon="8.5480">
    <tag k="place" v="suburb"/>
    <tag k="name" v="Kreis 1"/>
  </node>

  <!-- Water polygon nodes -->
  <node id="20" lat="47.3770" lon="8.5520"/>
  <node id="21" lat="47.3790" lon="8.5520"/>
  <node id="22" lat="47.3790" lon="8.5680"/>
  <node id="23" lat="47.3770" lon="8.5680"/>

  <!-- Forest polygon nodes -->
  <node id="30" lat="47.3825" lon="8.5410"/>
  <node id="31" lat="47.3845" lon="8.5410"/>
  <node id="32" lat="47.3845" lon="8.5450"/>
  <node id="33" lat="47.3825" lon="8.5450"/>

  <!-- Bahnhofstrasse (bidirectional, 1->2) -->
  <way id="100">
    <nd ref="1"/>
    <nd ref="2"/>
    <tag k="highway" v="residential"/>
    <tag k="name" v="Bahnhofstrasse"/>
  </way>
  <!-- Uraniastrasse East (bidirectional, crosses parcel border lon=8.5625: 2->3->5) -->
  <way id="101">
    <nd ref="2"/>
    <nd ref="3"/>
    <nd ref="5"/>
    <tag k="highway" v="primary"/>
    <tag k="name" v="Uraniastrasse"/>
  </way>
  <!-- Limmatquai (strictly ONEWAY South->North? Here 3->4 North->South oneway=yes, plus Motorway A3) -->
  <way id="102">
    <nd ref="3"/>
    <nd ref="4"/>
    <tag k="highway" v="secondary"/>
    <tag k="name" v="Limmatquai"/>
    <tag k="oneway" v="yes"/>
  </way>
  <!-- Southern link 4->1 -->
  <way id="103">
    <nd ref="4"/>
    <nd ref="1"/>
    <tag k="highway" v="tertiary"/>
    <tag k="name" v="Bürkliplatz"/>
  </way>
  <!-- Bypass 1->6->3 so route from 1 to 3 can detour if 1->2->3 has no_right_turn -->
  <way id="104">
    <nd ref="1"/>
    <nd ref="6"/>
    <nd ref="3"/>
    <tag k="highway" v="motorway"/>
    <tag k="ref" v="A3"/>
    <tag k="name" v="Stadtautobahn"/>
  </way>

  <!-- Forbidden right turn from Bahnhofstrasse (100) via node 2 onto Uraniastrasse (101) -->
  <relation id="900">
    <member type="way" ref="100" role="from"/>
    <member type="node" ref="2" role="via"/>
    <member type="way" ref="101" role="to"/>
    <tag k="type" v="restriction"/>
    <tag k="restriction" v="no_right_turn"/>
  </relation>

  <!-- BDF features -->
  <way id="200">
    <nd ref="20"/><nd ref="21"/><nd ref="22"/><nd ref="23"/><nd ref="20"/>
    <tag k="natural" v="water"/>
  </way>
  <way id="201">
    <nd ref="30"/><nd ref="31"/><nd ref="32"/><nd ref="33"/><nd ref="30"/>
    <tag k="landuse" v="forest"/>
  </way>
  <way id="202">
    <nd ref="1"/><nd ref="4"/>
    <tag k="railway" v="rail"/>
  </way>
</osm>`

	ds, err := ParseOSMXML(strings.NewReader(sampleOSM))
	if err != nil {
		t.Fatalf("ParseOSMXML failed: %v", err)
	}
	outDir := t.TempDir()
	res, err := ConvertOSMToKiwi(ds, outDir, OSMConvertOptions{
		SourceFile:   "synthetic.osm",
		DefaultCity:  "Zürich",
		TestRoutePts: [2][2]float64{{47.3760, 8.5400}, {47.3800, 8.5500}},
		HasTestRoute: true,
	})
	if err != nil {
		t.Fatalf("ConvertOSMToKiwi failed: %v", err)
	}

	if res.Manifest.ParcelCount < 2 {
		t.Fatalf("expected at least 2 Level 0 parcels, got %d", res.Manifest.ParcelCount)
	}
	if res.Manifest.ProhibTurns < 1 || res.Manifest.OnewayLinks < 2 {
		t.Fatalf("expected prohibTurns>=1 and onewayLinks>=2, got (%d, %d)", res.Manifest.ProhibTurns, res.Manifest.OnewayLinks)
	}

	// Verify Parcel contains expected Road Meta14 GlobalLinkID, NDF name/shield, and BDF features.
	var foundBahnhof, foundA3, foundBDFWater, foundBDFForest, foundBDFRail bool
	for _, cp := range res.Parcels {
		for _, rd := range cp.Parcel.Roads {
			if rd.StreetName == "Bahnhofstrasse" && rd.RoutingMeta().GlobalLinkID >= 0x01000001 {
				foundBahnhof = true
			}
		}
		if cp.Parcel.Names != nil {
			for _, sl := range cp.Parcel.Names.Slots {
				for _, lb := range sl.Records {
					if lb.Kind == "shield" && lb.Text == "A3" {
						foundA3 = true
					}
				}
			}
		}
		if cp.Parcel.Background != nil {
			for _, feat := range cp.Parcel.Background.Features {
				switch feat.FeatureCode {
				case 0x0122:
					foundBDFWater = true
				case 0x0141:
					foundBDFForest = true
				case 0x0242:
					foundBDFRail = true
				}
			}
		}
	}
	if !foundBahnhof || !foundA3 || !foundBDFWater || !foundBDFForest || !foundBDFRail {
		t.Fatalf("missing converted features: bahnhof=%v A3=%v water=%v forest=%v rail=%v",
			foundBahnhof, foundA3, foundBDFWater, foundBDFForest, foundBDFRail)
	}

	// Verify STDKIR routing respects no_right_turn (must avoid 1->2->3 via Bahnhofstrasse and use bypass A3).
	if res.RouteResult == nil || len(res.RouteResult.Steps) == 0 {
		t.Fatalf("expected non-empty route result")
	}
	if res.RouteResult.BlockedTurnsSeen == 0 {
		t.Fatalf("expected turn restriction at node 2 to be encountered by Dijkstra")
	}
	for _, st := range res.RouteResult.Steps {
		if st.StreetName == "Bahnhofstrasse" {
			t.Fatalf("route illegally used restricted turn via Bahnhofstrasse: %+v", res.RouteResult.Steps)
		}
	}

	// Verify SADSR Geocoding resolves Bahnhofstrasse 42 -> exact GlobalLinkID in STDKIR & ALLDATA!
	geo, err := res.AddressIndex.Geocode("Zürich", "Bahnhofstrasse", 42)
	if err != nil || len(geo) == 0 {
		t.Fatalf("Geocode Bahnhofstrasse 42 failed: %v", err)
	}
	if geo[0].MatchType != "house_exact" || geo[0].LinkID == 0 {
		t.Fatalf("expected house_exact match with non-zero LinkID, got %+v", geo[0])
	}
	var matchInKIR bool
	for _, lnk := range res.RoutingBlock.Links {
		if lnk.AllDataLinkID == geo[0].LinkID {
			matchInKIR = true
			break
		}
	}
	if !matchInKIR {
		t.Fatalf("Geocoded LinkID 0x%08X not found in STDKIR links", geo[0].LinkID)
	}

	// Verify output files on disk.
	for _, rel := range []string{"manifest.json", "map.png", "map.svg", "routing/stdkir_block.bin", "address/sadsr_custom.idx"} {
		st, err := os.Stat(filepath.Join(outDir, rel))
		if err != nil || st.Size() == 0 {
			t.Fatalf("expected non-empty output file %s: err=%v", rel, err)
		}
	}
}

func TestPatchMiniAllDataParcel(t *testing.T) {
	// Construct a tiny 3-sector synthetic ALLDATA.KWI file:
	// Sector 0: minimal L0 dir, Sector 1+: Parcel A (target) and Parcel B (east neighbor with back-pointer to A).
	const (
		dirSec   = 0
		dirCnt   = 1
		parcelA  = 1 * udfSectorSize
		parcelB  = 2 * udfSectorSize
		totalSz  = 4 * udfSectorSize
	)

	cellA := CellForCoord(47.376, 8.535)
	oLatA, oLonA := cellA.Origin()
	cellB := Level0CellKey{LatCell: cellA.LatCell, LonCell: cellA.LonCell + 1}
	oLatB, oLonB := cellB.Origin()

	rawA, err := BuildSyntheticParcel(oLatA, oLonA, []SyntheticRoad{{
		LayerSlot: 4, StreetName: "Alt A", Points: []RoadPoint{{100, 100}, {500, 500}},
	}}, nil, nil)
	if err != nil {
		t.Fatalf("build rawA: %v", err)
	}
	rawB, err := BuildSyntheticParcel(oLatB, oLonB, []SyntheticRoad{{
		LayerSlot: 4, StreetName: "Nachbar B", Points: []RoadPoint{{200, 200}, {600, 600}},
	}}, nil, nil)
	if err != nil {
		t.Fatalf("build rawB: %v", err)
	}

	ptrAOrig, err := EncodePackedAddr(parcelA, int64(len(rawA)))
	if err != nil {
		t.Fatal(err)
	}
	ptrBOrig, err := EncodePackedAddr(parcelB, int64(len(rawB)))
	if err != nil {
		t.Fatal(err)
	}

	// Wire A->B (slot 2) and B->A (slot 6).
	binary.BigEndian.PutUint32(rawA[0x70+2*6:], ptrBOrig.PackedAddr)
	binary.BigEndian.PutUint16(rawA[0x70+2*6+4:], ptrBOrig.Len32)
	binary.BigEndian.PutUint32(rawB[0x70+6*6:], ptrAOrig.PackedAddr)
	binary.BigEndian.PutUint16(rawB[0x70+6*6+4:], ptrAOrig.Len32)

	buf := make([]byte, totalSz)
	// Write L0 directory at Sector 0, offset 0 (A) and offset 6 (B).
	binary.BigEndian.PutUint32(buf[0:4], ptrAOrig.PackedAddr)
	binary.BigEndian.PutUint16(buf[4:6], ptrAOrig.Len32)
	binary.BigEndian.PutUint32(buf[6:10], ptrBOrig.PackedAddr)
	binary.BigEndian.PutUint16(buf[10:12], ptrBOrig.Len32)
	copy(buf[parcelA:], rawA)
	copy(buf[parcelB:], rawB)

	miniPath := filepath.Join(t.TempDir(), "ALLDATA.KWI")
	if err := os.WriteFile(miniPath, buf, 0644); err != nil {
		t.Fatal(err)
	}

	newA, err := BuildSyntheticParcel(oLatA, oLonA, []SyntheticRoad{{
		LayerSlot: 10, StreetName: "OSM Neu A", GlobalLinkID: 0x01000099, RoadClassFlags: 0x2C90, LengthMeters: 350,
		Points: []RoadPoint{{100, 100}, {1200, 1200}},
	}}, nil, nil)
	if err != nil {
		t.Fatalf("build newA: %v", err)
	}

	rep, err := patchAllDataFileWithDir(miniPath, []ParcelPatchInput{{
		OriginLat: oLatA, OriginLon: oLonA, Data: newA,
	}}, dirSec, dirCnt)
	if err != nil {
		t.Fatalf("patchAllDataFileWithDir failed: %v", err)
	}
	if len(rep.Patched) != 1 || rep.Patched[0].UpdatedBackRefCnt != 1 {
		t.Fatalf("unexpected patch report: %+v", rep)
	}

	patchedFile, err := os.Open(miniPath)
	if err != nil {
		t.Fatal(err)
	}
	defer patchedFile.Close()

	// Verify directory entry 0 now points to appended OSM parcel and parses cleanly.
	var newPtrBuf [6]byte
	_, _ = patchedFile.ReadAt(newPtrBuf[:], 0)
	gotDirPtr := PackedParcelPtr{
		PackedAddr: binary.BigEndian.Uint32(newPtrBuf[0:4]),
		Len32:      binary.BigEndian.Uint16(newPtrBuf[4:6]),
	}
	parsedNewA, err := ParseParcel(patchedFile, gotDirPtr.PackedAddr, gotDirPtr.Len32)
	if err != nil {
		t.Fatalf("ParseParcel via updated dir failed: %v", err)
	}
	if len(parsedNewA.Roads) != 1 || parsedNewA.Roads[0].StreetName != "OSM Neu A" || parsedNewA.Roads[0].RoutingMeta().GlobalLinkID != 0x01000099 {
		t.Fatalf("patched parcel contents mismatch: %+v", parsedNewA.Roads)
	}
	if parsedNewA.Neighbors[2] != ptrBOrig {
		t.Fatalf("patched parcel did not inherit neighbor B pointer: got %+v want %+v", parsedNewA.Neighbors[2], ptrBOrig)
	}

	// Verify Neighbor B's slot 6 back-pointer now also resolves to newA!
	parsedB, err := ParseParcel(patchedFile, ptrBOrig.PackedAddr, ptrBOrig.Len32)
	if err != nil {
		t.Fatalf("ParseParcel B failed: %v", err)
	}
	if parsedB.Neighbors[6] != gotDirPtr {
		t.Fatalf("Neighbor B back-pointer not updated: got %+v want %+v", parsedB.Neighbors[6], gotDirPtr)
	}
}

func TestCompareParcels(t *testing.T) {
	oLat, oLon := 47.375, 8.53125
	origBytes, err := BuildSyntheticParcel(oLat, oLon, []SyntheticRoad{
		{LayerSlot: 10, StreetName: "Uraniastrasse", Points: []RoadPoint{{200, 1000}, {2000, 1000}}},
		{LayerSlot: 4, StreetName: "Bahnhofstrasse", Points: []RoadPoint{{500, 200}, {500, 1800}}},
		{LayerSlot: 4, StreetName: "Alte Gasse", Points: []RoadPoint{{800, 400}, {1200, 400}}},
	}, []SyntheticPolygon{
		{Slot: 8, IsPolygon: false, FeatureCode: 0x0123, Points: subdividePolylineDeltas([]RoadPoint{{1500, 100}, {1500, 3000}})},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	osmBytes, err := BuildSyntheticParcel(oLat, oLon, []SyntheticRoad{
		{LayerSlot: 10, StreetName: "Uraniastrasse", Points: []RoadPoint{{200, 1000}, {2000, 1000}}},
		{LayerSlot: 4, StreetName: "Bahnhofstrasse", Points: []RoadPoint{{500, 200}, {500, 1800}}},
		{LayerSlot: 7, StreetName: "Europaallee", Points: []RoadPoint{{100, 1200}, {600, 1200}}},
	}, []SyntheticPolygon{
		{Slot: 8, IsPolygon: false, FeatureCode: 0x0123, Points: subdividePolylineDeltas([]RoadPoint{{1500, 100}, {1500, 3000}})},
		{Slot: 2, IsPolygon: true, FeatureCode: 0x0141, Points: subdividePolygonDeltas([]RoadPoint{{3000, 3000}, {3200, 3000}, {3200, 3200}, {3000, 3200}, {3000, 3000}})},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	origP, err := ParseParcelBytes(origBytes, PackedParcelPtr{}, 0, int64(len(origBytes)))
	if err != nil {
		t.Fatal(err)
	}
	osmP, err := ParseParcelBytes(osmBytes, PackedParcelPtr{}, 0, int64(len(osmBytes)))
	if err != nil {
		t.Fatal(err)
	}

	outDir := t.TempDir()
	comp, err := CompareParcels(origP, osmP, outDir)
	if err != nil {
		t.Fatalf("CompareParcels failed: %v", err)
	}
	if comp.CommonStreets != 2 || len(comp.OnlyOrigSample) != 1 || len(comp.OnlyOSMSample) != 1 {
		t.Fatalf("unexpected street overlap metrics: %+v", comp)
	}
	for _, fn := range []string{"orig_2005.png", "osm_kiwi_reexport.png", "compare_side_by_side.png", "comparison.json"} {
		st, err := os.Stat(filepath.Join(outDir, fn))
		if err != nil || st.Size() == 0 {
			t.Fatalf("missing compare output %s: err=%v", fn, err)
		}
	}
}

func TestPatchAllDataVerifyRoundTrip(t *testing.T) {
	const (
		dirSec  = 0
		dirCnt  = 1
		parcelA = 1 * udfSectorSize
		parcelB = 2 * udfSectorSize
		totalSz = 4 * udfSectorSize
	)

	cellA := CellForCoord(46.826, 9.574)
	oLatA, oLonA := cellA.Origin()
	cellB := Level0CellKey{LatCell: cellA.LatCell, LonCell: cellA.LonCell + 1}
	oLatB, oLonB := cellB.Origin()

	rawA, err := BuildSyntheticParcel(oLatA, oLonA, []SyntheticRoad{{
		LayerSlot: 4, StreetName: "Alt A", Points: []RoadPoint{{100, 100}, {500, 500}},
	}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rawB, err := BuildSyntheticParcel(oLatB, oLonB, []SyntheticRoad{{
		LayerSlot: 4, StreetName: "Nachbar B", Points: []RoadPoint{{200, 200}, {600, 600}},
	}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ptrA, _ := EncodePackedAddr(parcelA, int64(len(rawA)))
	ptrB, _ := EncodePackedAddr(parcelB, int64(len(rawB)))

	binary.BigEndian.PutUint32(rawA[0x70+2*6:], ptrB.PackedAddr)
	binary.BigEndian.PutUint16(rawA[0x70+2*6+4:], ptrB.Len32)
	binary.BigEndian.PutUint32(rawB[0x70+6*6:], ptrA.PackedAddr)
	binary.BigEndian.PutUint16(rawB[0x70+6*6+4:], ptrA.Len32)

	buf := make([]byte, totalSz)
	binary.BigEndian.PutUint32(buf[0:4], ptrA.PackedAddr)
	binary.BigEndian.PutUint16(buf[4:6], ptrA.Len32)
	binary.BigEndian.PutUint32(buf[6:10], ptrB.PackedAddr)
	binary.BigEndian.PutUint16(buf[10:12], ptrB.Len32)
	copy(buf[parcelA:], rawA)
	copy(buf[parcelB:], rawB)

	tmpDir := t.TempDir()
	miniPath := filepath.Join(tmpDir, "ALLDATA.KWI")
	if err := os.WriteFile(miniPath, buf, 0644); err != nil {
		t.Fatal(err)
	}
	newA, err := BuildSyntheticParcel(oLatA, oLonA, []SyntheticRoad{{
		LayerSlot: 9, StreetName: "Neu A", GlobalLinkID: 0x01000010, Points: []RoadPoint{{100, 100}, {1000, 1000}},
	}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := patchAllDataFileWithDir(miniPath, []ParcelPatchInput{{OriginLat: oLatA, OriginLon: oLonA, Data: newA}}, dirSec, dirCnt)
	if err != nil {
		t.Fatalf("patch failed: %v", err)
	}

	f, err := os.Open(miniPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	renderBase := filepath.Join(tmpDir, "verified_patch")
	nbCnt, stCnt, err := verifyPatchedAllDataWithDir(f, rep.NewSize, rep.Patched, dirSec, dirCnt, renderBase)
	if err != nil {
		t.Fatalf("verifyPatchedAllDataWithDir failed: %v", err)
	}
	if nbCnt != 1 || stCnt != 2 {
		t.Fatalf("unexpected verify counts: neighbors=%d stitched=%d", nbCnt, stCnt)
	}
	if st, err := os.Stat(renderBase + ".png"); err != nil || st.Size() == 0 {
		t.Fatalf("missing verified render PNG: err=%v", err)
	}
}

func TestSuperParcelSlotSplit(t *testing.T) {
	// Synthetic 3-row x 2-col Level 0 dir in Sector 0:
	// Row 0 & Row 1 (origin (46.79167, 9.53125)): shared 2x2 super-parcel S (hdr[0x0C:0x0E] = 0xA011)
	// Row 2 col 1 (north of target row 1 col 1): 1x1 parcel N whose south neighbor slot 4 points to S.
	const (
		dirSec  = 0
		dirCnt  = 1
		offS    = 1 * udfSectorSize
		offN    = 2 * udfSectorSize
		totalSz = 3 * udfSectorSize
	)

	baseCell := CellForCoord(46.795, 9.535) // row 0 col 0 of super-parcel
	oLatS, oLonS := baseCell.Origin()
	tgtCell := Level0CellKey{LatCell: baseCell.LatCell + 1, LonCell: baseCell.LonCell + 1} // row 1 col 1
	tLat, tLon := tgtCell.Origin()
	northCell := Level0CellKey{LatCell: baseCell.LatCell + 2, LonCell: baseCell.LonCell + 1} // row 2 col 1
	nLat, nLon := northCell.Origin()

	rawS, err := BuildSyntheticParcel(oLatS, oLonS, []SyntheticRoad{{
		LayerSlot: 4, StreetName: "Alt Alp", Points: []RoadPoint{{100, 100}, {300, 300}},
	}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Mark S as a 2x2 multi-cell super-parcel (0xA0, 0x11 -> SpanLat=2, SpanLon=2).
	rawS[0x0C] = 0xA0
	rawS[0x0D] = 0x11

	rawN, err := BuildSyntheticParcel(nLat, nLon, []SyntheticRoad{{
		LayerSlot: 4, StreetName: "Nord 1x1", Points: []RoadPoint{{200, 200}, {600, 600}},
	}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	ptrS, _ := EncodePackedAddr(offS, int64(len(rawS)))
	ptrN, _ := EncodePackedAddr(offN, int64(len(rawN)))

	// Wire north parcel N's south slot (4) -> S, SW slot (5) -> S.
	binary.BigEndian.PutUint32(rawN[0x70+4*6:], ptrS.PackedAddr)
	binary.BigEndian.PutUint16(rawN[0x70+4*6+4:], ptrS.Len32)
	binary.BigEndian.PutUint32(rawN[0x70+5*6:], ptrS.PackedAddr)
	binary.BigEndian.PutUint16(rawN[0x70+5*6+4:], ptrS.Len32)

	buf := make([]byte, totalSz)
	putDir := func(row, col int, ptr PackedParcelPtr) {
		off := (row*2 + col) * 6
		binary.BigEndian.PutUint32(buf[off:off+4], ptr.PackedAddr)
		binary.BigEndian.PutUint16(buf[off+4:off+6], ptr.Len32)
	}
	putDir(0, 0, ptrS)
	putDir(0, 1, ptrS)
	putDir(1, 0, ptrS)
	putDir(1, 1, ptrS)
	putDir(2, 0, PackedParcelPtr{PackedAddr: 0xFFFFFFFF, Len32: 0})
	putDir(2, 1, ptrN)
	copy(buf[offS:], rawS)
	copy(buf[offN:], rawN)

	tmpDir := t.TempDir()
	miniPath := filepath.Join(tmpDir, "ALLDATA.KWI")
	if err := os.WriteFile(miniPath, buf, 0644); err != nil {
		t.Fatal(err)
	}

	newCell, err := BuildSyntheticParcel(tLat, tLon, []SyntheticRoad{{
		LayerSlot: 9, StreetName: "OSM Split", GlobalLinkID: 0x01000055, Points: []RoadPoint{{100, 100}, {900, 900}},
	}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Verify freshly built 1x1 parcel carries 0xE000 span flag.
	if newCell[0x0C] != 0xE0 || newCell[0x0D] != 0x00 {
		t.Fatalf("expected 0xE000 in 1x1 OSM header, got %02X%02X", newCell[0x0C], newCell[0x0D])
	}

	rep, err := patchAllDataFileWithDir(miniPath, []ParcelPatchInput{{OriginLat: tLat, OriginLon: tLon, Data: newCell}}, dirSec, dirCnt)
	if err != nil {
		t.Fatalf("patch super-parcel split failed: %v", err)
	}
	if len(rep.Patched) != 1 || rep.Patched[0].UpdatedBackRefCnt != 1 {
		t.Fatalf("unexpected split patch report: %+v", rep)
	}

	f, err := os.Open(miniPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	// Verify directory row 1 col 1 points to newCell while row 0 col 0..1 & row 1 col 0 still keep ptrS!
	checkDir := func(row, col int) PackedParcelPtr {
		var pb [6]byte
		_, _ = f.ReadAt(pb[:], int64((row*2+col)*6))
		return PackedParcelPtr{PackedAddr: binary.BigEndian.Uint32(pb[:4]), Len32: binary.BigEndian.Uint16(pb[4:6])}
	}
	if got := checkDir(1, 1); got != rep.Patched[0].NewPtr {
		t.Fatalf("target dir cell not updated: got %+v want %+v", got, rep.Patched[0].NewPtr)
	}
	if got := checkDir(0, 0); got != ptrS {
		t.Fatalf("untouched super-parcel cell (0,0) changed: got %+v want %+v", got, ptrS)
	}

	nbCnt, _, err := verifyPatchedAllDataWithDir(f, rep.NewSize, rep.Patched, dirSec, dirCnt, "")
	if err != nil || nbCnt < 2 {
		t.Fatalf("verifyPatchedAllDataWithDir failed (nbCnt=%d): %v", nbCnt, err)
	}
}


