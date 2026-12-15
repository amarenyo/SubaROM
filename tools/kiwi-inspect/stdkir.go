package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"sort"
)

// KIRLevelDesc summarizes one of the 4 routing hierarchy descriptors in STDKIR.KWI.
type KIRLevelDesc struct {
	Level      int
	EntryCount uint16
	Raw        [16]byte
}

// KIRDirEntry represents one 24-byte routing-block directory record in STDKIR.KWI.
type KIRDirEntry struct {
	Index  int
	Flags  uint16
	Ptr    PackedParcelPtr
	MaxLat float64
	MinLat float64
	MinLon float64
	MaxLon float64
	Region uint32
}

// AreaDeg2 returns the approximate bounding box area in square degrees.
func (e KIRDirEntry) AreaDeg2() float64 {
	if e.MaxLat <= e.MinLat || e.MaxLon <= e.MinLon {
		return 0
	}
	return (e.MaxLat - e.MinLat) * (e.MaxLon - e.MinLon)
}

// KIRIndex holds the STDKIR.KWI master header, 4 level descriptors, and directory table.
type KIRIndex struct {
	FileSize        int64
	HdrWords        uint16
	TotalDirEntries uint32
	Levels          [4]KIRLevelDesc
	Entries         []KIRDirEntry
}

// SubframeDesc describes one of 15 subframes inside an STDKIR Routing Block (RPMF).
type SubframeDesc struct {
	Index       int
	OffsetWords uint32
	SizeWords   uint16
}

// ProhibTurn encodes one prohibited `(fromEdgeIdx -> toEdgeIdx)` turn pair in Subframe 1.
type ProhibTurn struct {
	FromEdge int
	ToEdge   int
	RawByte0 byte
	RawByte1 byte
}

// KIREdge represents one directed outgoing graph edge in Subframe 1.
type KIREdge struct {
	TargetNode    uint16
	LinkIdx       uint16
	CostAndDir    uint16
	DirBit        uint8 // (CostAndDir >> 13) & 1: 0=forward, 1=reverse along SF2 link
	BearingByte   uint8 // CostAndDir & 0xFF
	IsBoundary    bool
	TargetBlockID uint16 // only populated when IsBoundary == true
}

// KIRNode represents one routing graph junction decoded from Subframes 0, 1, and 7.
type KIRNode struct {
	Index           int
	FlagsB0         byte
	DegFlagsB1      byte
	AdjOffWords     uint16
	ProhibTurnCount uint8
	CondTurnCount   uint8
	Edges           []KIREdge
	ProhibTurns     []ProhibTurn
	ExtraSF1        []byte
	RawCoordWord    uint32
	Lat             float64
	Lon             float64
}

// KIRLink represents one 14-byte link attribute entry in Subframe 2.
type KIRLink struct {
	Index         int
	AllDataLinkID uint32
	SubLinkCount  uint16
	RoadClass     uint16
	DirFlags      uint16
	LengthMeters  uint16
	Extra         uint16
}

// IsPassable reports whether this link is legally traversable in dirBit (0=forward, 1=reverse).
func (l KIRLink) IsPassable(dirBit uint8) bool {
	return (l.DirFlags & (1 << (14 + dirBit))) != 0
}

// IsOneway reports whether traversal is allowed in exactly one direction.
func (l KIRLink) IsOneway() bool {
	fwd := l.IsPassable(0)
	rev := l.IsPassable(1)
	return fwd != rev
}

// SpeedKmh returns a heuristic speed (km/h) derived from Subframe 2 RoadClass for fastest-route weighting.
func (l KIRLink) SpeedKmh() float64 {
	switch l.RoadClass {
	case 0x0C00: // Autobahn backbone
		return 110.0
	case 0x6800: // Highway / express trunk / ramp
		return 80.0
	case 0x2800: // Primary / regional road
		return 60.0
	case 0x0800: // Arterial / collector road
		return 45.0
	default:
		return 35.0
	}
}

// KIRTileOrigin holds a Subframe 7 tile origin in WGS84 degrees and raw 24-bit form.
type KIRTileOrigin struct {
	RawLat24 uint32
	RawLon24 uint32
	Lat      float64
	Lon      float64
}

// RoutingBlock holds a complete decoded STDKIR.KWI RPMF routing block with raw preservation of ancillary subframes.
type RoutingBlock struct {
	BlockID           uint16
	HdrWords          uint16
	RawHeader         []byte
	Subframes         [15]SubframeDesc
	SF0Hdr            [18]byte
	BoundaryNodeCount uint16
	SF0Trailing       []byte
	SF1Prefix         []byte
	SF2Hdr            [6]byte
	SF2Trailing       []byte
	SF7HdrWord0       uint16
	SF7RawDLat24      uint32
	SF7RawDLon24      uint32
	SF7DLat           float64
	SF7DLon           float64
	SF7GridDims       [2]byte
	SF7TileTableOffW  uint16
	SF7CoordsOffW     uint16
	SF7ExtraMid       []byte
	SF7Trailing       []byte
	Tiles             []KIRTileOrigin
	Nodes             []KIRNode
	Links             []KIRLink
	RawSubframes      map[int][]byte
	TailPadding       []byte
}

// DecodeKiwiCoord24 converts a 24-bit signed KIWI coordinate `(signed24 << 8) / 7372800.0` to degrees.
func DecodeKiwiCoord24(raw24 uint32) float64 {
	v := raw24 & 0xFFFFFF
	var s int32
	if (v & 0x800000) != 0 {
		s = int32(v) - 0x1000000
	} else {
		s = int32(v)
	}
	return (float64(s) * 256.0) / KiwiCoordScale
}

// EncodeKiwiCoord24 converts decimal WGS84 degrees into a 24-bit signed KIWI coordinate.
func EncodeKiwiCoord24(deg float64) uint32 {
	s := int32(math.Round(deg * KiwiCoordScale / 256.0))
	return uint32(s) & 0xFFFFFF
}

func readUint24BE(b []byte) uint32 {
	return (uint32(b[0]) << 16) | (uint32(b[1]) << 8) | uint32(b[2])
}

func writeUint24BE(b []byte, v uint32) {
	b[0] = byte((v >> 16) & 0xFF)
	b[1] = byte((v >> 8) & 0xFF)
	b[2] = byte(v & 0xFF)
}

// ParseKIRIndex reads the STDKIR.KWI header and 24-byte directory table zero-copy via ReaderAt.
func ParseKIRIndex(r io.ReaderAt, fileSize int64) (*KIRIndex, error) {
	if fileSize < 0xB0+24 {
		return nil, fmt.Errorf("STDKIR.KWI too small (%d bytes)", fileSize)
	}
	var hdr [0xB0]byte
	if _, err := r.ReadAt(hdr[:], 0); err != nil && err != io.EOF {
		return nil, fmt.Errorf("read STDKIR header: %w", err)
	}
	hdrW := binary.BigEndian.Uint16(hdr[0:2])
	totalDir := binary.BigEndian.Uint32(hdr[4:8])
	if totalDir == 0 || int64(0xB0)+int64(totalDir)*24 > fileSize {
		return nil, fmt.Errorf("invalid STDKIR directory count %d", totalDir)
	}

	idx := &KIRIndex{
		FileSize:        fileSize,
		HdrWords:        hdrW,
		TotalDirEntries: totalDir,
		Entries:         make([]KIRDirEntry, 0, totalDir),
	}
	for lv := 0; lv < 4; lv++ {
		off := 0x40 + lv*16
		copy(idx.Levels[lv].Raw[:], hdr[off:off+16])
		idx.Levels[lv].Level = lv
		idx.Levels[lv].EntryCount = binary.BigEndian.Uint16(hdr[off+4 : off+6])
	}

	dirBytes := make([]byte, int(totalDir)*24)
	n, err := r.ReadAt(dirBytes, 0xB0)
	if err != nil && err != io.EOF {
		return nil, fmt.Errorf("read STDKIR directory: %w", err)
	}
	dirBytes = dirBytes[:n]

	for i := 0; i*24+24 <= len(dirBytes); i++ {
		rec := dirBytes[i*24 : i*24+24]
		packed := binary.BigEndian.Uint32(rec[2:6])
		len32 := binary.BigEndian.Uint16(rec[6:8])
		if packed == 0xFFFFFFFF || len32 == 0 {
			continue
		}
		e := KIRDirEntry{
			Index:  i,
			Flags:  binary.BigEndian.Uint16(rec[0:2]),
			Ptr:    PackedParcelPtr{PackedAddr: packed, Len32: len32},
			MaxLat: DecodeKiwiCoord24(readUint24BE(rec[8:11])),
			MinLat: DecodeKiwiCoord24(readUint24BE(rec[11:14])),
			MinLon: DecodeKiwiCoord24(readUint24BE(rec[14:17])),
			MaxLon: DecodeKiwiCoord24(readUint24BE(rec[17:20])),
			Region: binary.BigEndian.Uint32(rec[20:24]),
		}
		if e.MinLat >= e.MaxLat || e.MinLon >= e.MaxLon {
			continue
		}
		byteOff, byteLen := DecodePackedAddr(packed, len32)
		if byteOff <= 0 || byteOff+byteLen > fileSize {
			continue
		}
		idx.Entries = append(idx.Entries, e)
	}
	return idx, nil
}

// FindBlocksAt returns all valid routing blocks whose bounding box contains (lat, lon), sorted by ascending area.
func (idx *KIRIndex) FindBlocksAt(lat, lon float64) []KIRDirEntry {
	var hits []KIRDirEntry
	for _, e := range idx.Entries {
		if lat >= e.MinLat && lat <= e.MaxLat && lon >= e.MinLon && lon <= e.MaxLon {
			hits = append(hits, e)
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		return hits[i].AreaDeg2() < hits[j].AreaDeg2()
	})
	return hits
}

// FindBlocksIntersecting returns local routing blocks (area <= maxAreaDeg2) overlapping the given lat/lon box.
func (idx *KIRIndex) FindBlocksIntersecting(minLat, minLon, maxLat, maxLon, maxAreaDeg2 float64) []KIRDirEntry {
	var hits []KIRDirEntry
	for _, e := range idx.Entries {
		area := e.AreaDeg2()
		if area <= 0 || (maxAreaDeg2 > 0 && area > maxAreaDeg2) {
			continue
		}
		if e.MaxLat >= minLat && e.MinLat <= maxLat && e.MaxLon >= minLon && e.MinLon <= maxLon {
			hits = append(hits, e)
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		return hits[i].AreaDeg2() < hits[j].AreaDeg2()
	})
	return hits
}

// ReadKIRBlockRaw reads the raw bytes of one routing block from STDKIR.KWI.
func ReadKIRBlockRaw(r io.ReaderAt, entry KIRDirEntry) ([]byte, error) {
	return ReadKIRBlockRawPtr(r, entry.Ptr.PackedAddr, entry.Ptr.Len32)
}

// ReadKIRBlockRawPtr reads a routing block using a packed (addr, len32) pointer.
func ReadKIRBlockRawPtr(r io.ReaderAt, packed uint32, len32 uint16) ([]byte, error) {
	buf, _, _, err := ReadParcelRaw(r, packed, len32)
	return buf, err
}

// ParseRoutingBlock decodes an STDKIR.KWI RPMF routing block (Subframes 0, 1, 2, 7 + preserved subframes).
func ParseRoutingBlock(buf []byte) (*RoutingBlock, error) {
	if len(buf) < 0x6E {
		return nil, fmt.Errorf("routing block too small (%d bytes)", len(buf))
	}
	hdrW := binary.BigEndian.Uint16(buf[0:2])
	hdrBytes := int(hdrW) * 2
	if hdrBytes < 0x62 || hdrBytes > len(buf) {
		return nil, fmt.Errorf("invalid routing block header size %d", hdrBytes)
	}

	rb := &RoutingBlock{
		BlockID:      binary.BigEndian.Uint16(buf[2:4]),
		HdrWords:     hdrW,
		RawHeader:    append([]byte(nil), buf[:hdrBytes]...),
		RawSubframes: make(map[int][]byte),
	}

	maxEnd := hdrBytes
	for i := 0; i < 15; i++ {
		p := 0x08 + i*6
		if p+6 > hdrBytes {
			break
		}
		offW := binary.BigEndian.Uint32(buf[p : p+4])
		szW := binary.BigEndian.Uint16(buf[p+4 : p+6])
		rb.Subframes[i] = SubframeDesc{Index: i, OffsetWords: offW, SizeWords: szW}
		if offW == 0xFFFFFFFF || szW == 0 {
			continue
		}
		start := int(offW) * 2
		end := start + int(szW)*2
		if start < hdrBytes || end > len(buf) {
			return nil, fmt.Errorf("subframe %d out of bounds [%d..%d] (len=%d)", i, start, end, len(buf))
		}
		if end > maxEnd {
			maxEnd = end
		}
		if i != 0 && i != 1 && i != 2 && i != 7 {
			rb.RawSubframes[i] = append([]byte(nil), buf[start:end]...)
		}
	}
	if maxEnd < len(buf) {
		rb.TailPadding = append([]byte(nil), buf[maxEnd:]...)
	}

	sf0, ok0 := sliceSubframe(buf, rb.Subframes[0])
	sf1, ok1 := sliceSubframe(buf, rb.Subframes[1])
	sf2, ok2 := sliceSubframe(buf, rb.Subframes[2])
	if !ok0 || !ok1 || !ok2 {
		return nil, fmt.Errorf("routing block missing required SF0/SF1/SF2")
	}

	// 1. Parse Subframe 0 (Node Table)
	if len(sf0) < 18 {
		return nil, fmt.Errorf("SF0 too small (%d bytes)", len(sf0))
	}
	copy(rb.SF0Hdr[:], sf0[0:18])
	nodeCount := int(binary.BigEndian.Uint16(sf0[2:4]))
	rb.BoundaryNodeCount = binary.BigEndian.Uint16(sf0[10:12])
	sf0End := 18 + nodeCount*6
	if sf0End > len(sf0) {
		return nil, fmt.Errorf("SF0 truncated (%d > %d)", sf0End, len(sf0))
	}
	if sf0End < len(sf0) {
		rb.SF0Trailing = append([]byte(nil), sf0[sf0End:]...)
	}

	rb.Nodes = make([]KIRNode, nodeCount)
	for n := 0; n < nodeCount; n++ {
		ne := sf0[18+n*6 : 24+n*6]
		rb.Nodes[n] = KIRNode{
			Index:           n,
			FlagsB0:         ne[0],
			DegFlagsB1:      ne[1],
			AdjOffWords:     binary.BigEndian.Uint16(ne[2:4]),
			ProhibTurnCount: ne[4],
			CondTurnCount:   ne[5],
		}
	}

	// 2. Parse Subframe 1 (Adjacency & Turn Restrictions)
	if nodeCount > 0 {
		firstOff := int(rb.Nodes[0].AdjOffWords) * 2
		if firstOff > 0 && firstOff <= len(sf1) {
			rb.SF1Prefix = append([]byte(nil), sf1[:firstOff]...)
		}
	}
	for n := 0; n < nodeCount; n++ {
		nd := &rb.Nodes[n]
		start := int(nd.AdjOffWords) * 2
		end := len(sf1)
		if n+1 < nodeCount {
			end = int(rb.Nodes[n+1].AdjOffWords) * 2
		}
		if start < 0 || end < start || end > len(sf1) {
			return nil, fmt.Errorf("SF1 bounds invalid for node %d [%d..%d] (len=%d)", n, start, end, len(sf1))
		}
		deg := int(((nd.DegFlagsB1 >> 5) & 7) + 1)
		isBnd := (nd.FlagsB0 & 0x02) != 0
		stride := 6
		if isBnd {
			stride = 8
		}
		pos := start
		nd.Edges = make([]KIREdge, 0, deg)
		for e := 0; e < deg; e++ {
			if pos+stride > end {
				return nil, fmt.Errorf("SF1 node %d edge %d overflows node slice", n, e)
			}
			w2 := binary.BigEndian.Uint16(sf1[pos+4 : pos+6])
			edge := KIREdge{
				TargetNode:  binary.BigEndian.Uint16(sf1[pos : pos+2]),
				LinkIdx:     binary.BigEndian.Uint16(sf1[pos+2 : pos+4]),
				CostAndDir:  w2,
				DirBit:      uint8((w2 >> 13) & 1),
				BearingByte: uint8(w2 & 0xFF),
				IsBoundary:  isBnd,
			}
			if isBnd {
				edge.TargetBlockID = binary.BigEndian.Uint16(sf1[pos+6 : pos+8])
			}
			nd.Edges = append(nd.Edges, edge)
			pos += stride
		}

		pCnt := int(nd.ProhibTurnCount)
		if pos+pCnt*2 > end {
			return nil, fmt.Errorf("SF1 node %d prohib turns overflow slice", n)
		}
		nd.ProhibTurns = make([]ProhibTurn, 0, pCnt)
		for pt := 0; pt < pCnt; pt++ {
			b0 := sf1[pos]
			b1 := sf1[pos+1]
			nd.ProhibTurns = append(nd.ProhibTurns, ProhibTurn{
				FromEdge: int((b0 >> 4) & 0x0F),
				ToEdge:   int(b0 & 0x0F),
				RawByte0: b0,
				RawByte1: b1,
			})
			pos += 2
		}
		if pos < end {
			nd.ExtraSF1 = append([]byte(nil), sf1[pos:end]...)
		}
	}

	// 3. Parse Subframe 2 (Link Attribute Table)
	if len(sf2) < 6 {
		return nil, fmt.Errorf("SF2 too small (%d bytes)", len(sf2))
	}
	copy(rb.SF2Hdr[:], sf2[0:6])
	linkCount := int(binary.BigEndian.Uint16(sf2[4:6]))
	sf2End := 6 + linkCount*14
	if sf2End > len(sf2) {
		return nil, fmt.Errorf("SF2 truncated (%d > %d)", sf2End, len(sf2))
	}
	if sf2End < len(sf2) {
		rb.SF2Trailing = append([]byte(nil), sf2[sf2End:]...)
	}
	rb.Links = make([]KIRLink, linkCount)
	for i := 0; i < linkCount; i++ {
		rec := sf2[6+i*14 : 20+i*14]
		rb.Links[i] = KIRLink{
			Index:         i,
			AllDataLinkID: binary.BigEndian.Uint32(rec[0:4]),
			SubLinkCount:  binary.BigEndian.Uint16(rec[4:6]),
			RoadClass:     binary.BigEndian.Uint16(rec[6:8]),
			DirFlags:      binary.BigEndian.Uint16(rec[8:10]),
			LengthMeters:  binary.BigEndian.Uint16(rec[10:12]),
			Extra:         binary.BigEndian.Uint16(rec[12:14]),
		}
	}

	// 4. Parse Subframe 7 (Node Coordinates)
	if sf7, ok7 := sliceSubframe(buf, rb.Subframes[7]); ok7 {
		if len(sf7) < 18 {
			return nil, fmt.Errorf("SF7 too small (%d bytes)", len(sf7))
		}
		rb.SF7HdrWord0 = binary.BigEndian.Uint16(sf7[0:2])
		rb.SF7RawDLat24 = readUint24BE(sf7[2:5])
		rb.SF7RawDLon24 = readUint24BE(sf7[5:8])
		rb.SF7DLat = DecodeKiwiCoord24(rb.SF7RawDLat24)
		rb.SF7DLon = DecodeKiwiCoord24(rb.SF7RawDLon24)
		copy(rb.SF7GridDims[:], sf7[8:10])
		rb.SF7TileTableOffW = binary.BigEndian.Uint16(sf7[10:12])
		tblSzW := binary.BigEndian.Uint16(sf7[12:14])
		rb.SF7CoordsOffW = binary.BigEndian.Uint16(sf7[14:16])
		crdSzW := binary.BigEndian.Uint16(sf7[16:18])

		tblStart := int(rb.SF7TileTableOffW) * 2
		tblEnd := tblStart + int(tblSzW)*2
		if tblStart < 18 || tblEnd > len(sf7) {
			return nil, fmt.Errorf("SF7 tile table out of bounds [%d..%d]", tblStart, tblEnd)
		}
		nTiles := (tblEnd - tblStart) / 6
		rb.Tiles = make([]KIRTileOrigin, nTiles)
		for t := 0; t < nTiles; t++ {
			to := sf7[tblStart+t*6 : tblStart+t*6+6]
			rlat := readUint24BE(to[0:3])
			rlon := readUint24BE(to[3:6])
			rb.Tiles[t] = KIRTileOrigin{
				RawLat24: rlat,
				RawLon24: rlon,
				Lat:      DecodeKiwiCoord24(rlat),
				Lon:      DecodeKiwiCoord24(rlon),
			}
		}

		crdStart := int(rb.SF7CoordsOffW) * 2
		crdEnd := crdStart + int(crdSzW)*2
		if tblEnd < crdStart && crdStart <= len(sf7) {
			rb.SF7ExtraMid = append([]byte(nil), sf7[tblEnd:crdStart]...)
		}
		if crdEnd > len(sf7) {
			return nil, fmt.Errorf("SF7 coords overflow (%d > %d)", crdEnd, len(sf7))
		}
		if crdEnd < len(sf7) {
			rb.SF7Trailing = append([]byte(nil), sf7[crdEnd:]...)
		}

		for n := 0; n < nodeCount && crdStart+n*4+4 <= crdEnd; n++ {
			v := binary.BigEndian.Uint32(sf7[crdStart+n*4 : crdStart+n*4+4])
			rb.Nodes[n].RawCoordWord = v
			ti := int(v >> 24)
			localX := int((v >> 12) & 0xFFF)
			localY := int(v & 0xFFF)
			if ti < len(rb.Tiles) {
				rb.Nodes[n].Lon = rb.Tiles[ti].Lon + (float64(localX)/4096.0)*rb.SF7DLon
				rb.Nodes[n].Lat = rb.Tiles[ti].Lat + (float64(localY)/4096.0)*rb.SF7DLat
			}
		}
	}

	return rb, nil
}

func sliceSubframe(buf []byte, sd SubframeDesc) ([]byte, bool) {
	if sd.OffsetWords == 0xFFFFFFFF || sd.SizeWords == 0 {
		return nil, false
	}
	start := int(sd.OffsetWords) * 2
	end := start + int(sd.SizeWords)*2
	if start < 0 || end > len(buf) || start >= end {
		return nil, false
	}
	return buf[start:end], true
}

// EncodeRoutingBlock serializes a RoutingBlock back into bit-exact RPMF bytes.
func EncodeRoutingBlock(rb *RoutingBlock) ([]byte, error) {
	if rb == nil {
		return nil, fmt.Errorf("nil RoutingBlock")
	}
	hdrW := rb.HdrWords
	if hdrW == 0 {
		hdrW = 0x0037
	}
	hdrBytes := int(hdrW) * 2
	hdr := make([]byte, hdrBytes)
	if len(rb.RawHeader) == hdrBytes {
		copy(hdr, rb.RawHeader)
	} else {
		binary.BigEndian.PutUint16(hdr[0:2], hdrW)
		binary.BigEndian.PutUint16(hdr[2:4], rb.BlockID)
	}

	// 1. Encode SF1 first so we have exact AdjOffWords for SF0.
	sf1 := append([]byte(nil), rb.SF1Prefix...)
	adjOffWords := make([]uint16, len(rb.Nodes))
	for i, nd := range rb.Nodes {
		if len(sf1)/2 > 0xFFFF {
			return nil, fmt.Errorf("STDKIR SF1 size exceeds 16-bit word limit (%d bytes)", len(sf1))
		}
		adjOffWords[i] = uint16(len(sf1) / 2)
		isBnd := (nd.FlagsB0 & 0x02) != 0
		for _, e := range nd.Edges {
			var eb [8]byte
			binary.BigEndian.PutUint16(eb[0:2], e.TargetNode)
			binary.BigEndian.PutUint16(eb[2:4], e.LinkIdx)
			binary.BigEndian.PutUint16(eb[4:6], e.CostAndDir)
			if isBnd || e.IsBoundary {
				binary.BigEndian.PutUint16(eb[6:8], e.TargetBlockID)
				sf1 = append(sf1, eb[:]...)
			} else {
				sf1 = append(sf1, eb[:6]...)
			}
		}
		for _, pt := range nd.ProhibTurns {
			b0 := pt.RawByte0
			b1 := pt.RawByte1
			if b0 == 0 && b1 == 0 {
				b0 = byte(((pt.FromEdge & 0x0F) << 4) | (pt.ToEdge & 0x0F))
				b1 = 0xFF
			}
			sf1 = append(sf1, b0, b1)
		}
		if len(nd.ExtraSF1) > 0 {
			sf1 = append(sf1, nd.ExtraSF1...)
		}
	}

	// 2. Encode SF0
	sf0 := make([]byte, 18+len(rb.Nodes)*6+len(rb.SF0Trailing))
	copy(sf0[0:18], rb.SF0Hdr[:])
	binary.BigEndian.PutUint16(sf0[0:2], 0x0009)
	binary.BigEndian.PutUint16(sf0[2:4], uint16(len(rb.Nodes)))
	if binary.BigEndian.Uint16(sf0[16:18]) == 0 {
		binary.BigEndian.PutUint16(sf0[16:18], 6)
	}
	for i, nd := range rb.Nodes {
		p := 18 + i*6
		sf0[p] = nd.FlagsB0
		sf0[p+1] = nd.DegFlagsB1
		binary.BigEndian.PutUint16(sf0[p+2:p+4], adjOffWords[i])
		sf0[p+4] = uint8(len(nd.ProhibTurns))
		sf0[p+5] = nd.CondTurnCount
	}
	if len(rb.SF0Trailing) > 0 {
		copy(sf0[18+len(rb.Nodes)*6:], rb.SF0Trailing)
	}

	// 3. Encode SF2
	sf2 := make([]byte, 6+len(rb.Links)*14+len(rb.SF2Trailing))
	copy(sf2[0:6], rb.SF2Hdr[:])
	binary.BigEndian.PutUint16(sf2[0:2], 0x0003)
	binary.BigEndian.PutUint16(sf2[4:6], uint16(len(rb.Links)))
	for i, l := range rb.Links {
		p := 6 + i*14
		binary.BigEndian.PutUint32(sf2[p:p+4], l.AllDataLinkID)
		binary.BigEndian.PutUint16(sf2[p+4:p+6], l.SubLinkCount)
		binary.BigEndian.PutUint16(sf2[p+6:p+8], l.RoadClass)
		binary.BigEndian.PutUint16(sf2[p+8:p+10], l.DirFlags)
		binary.BigEndian.PutUint16(sf2[p+10:p+12], l.LengthMeters)
		binary.BigEndian.PutUint16(sf2[p+12:p+14], l.Extra)
	}
	if len(rb.SF2Trailing) > 0 {
		copy(sf2[6+len(rb.Links)*14:], rb.SF2Trailing)
	}

	// 4. Encode SF7 (if tiles or node coords present)
	var sf7 []byte
	if len(rb.Tiles) > 0 || rb.SF7RawDLat24 != 0 || rb.SF7RawDLon24 != 0 {
		tblOffW := rb.SF7TileTableOffW
		if tblOffW == 0 {
			tblOffW = 9
		}
		tblSzW := uint16(len(rb.Tiles) * 3)
		crdOffW := tblOffW + tblSzW + uint16(len(rb.SF7ExtraMid)/2)
		crdSzW := uint16(len(rb.Nodes) * 2)
		totalSF7 := int(crdOffW)*2 + len(rb.Nodes)*4 + len(rb.SF7Trailing)
		sf7 = make([]byte, totalSF7)
		hdrW0 := rb.SF7HdrWord0
		if hdrW0 == 0 {
			hdrW0 = 9
		}
		binary.BigEndian.PutUint16(sf7[0:2], hdrW0)
		writeUint24BE(sf7[2:5], rb.SF7RawDLat24)
		writeUint24BE(sf7[5:8], rb.SF7RawDLon24)
		copy(sf7[8:10], rb.SF7GridDims[:])
		binary.BigEndian.PutUint16(sf7[10:12], tblOffW)
		binary.BigEndian.PutUint16(sf7[12:14], tblSzW)
		binary.BigEndian.PutUint16(sf7[14:16], crdOffW)
		binary.BigEndian.PutUint16(sf7[16:18], crdSzW)

		tblStart := int(tblOffW) * 2
		for t, tile := range rb.Tiles {
			writeUint24BE(sf7[tblStart+t*6:tblStart+t*6+3], tile.RawLat24)
			writeUint24BE(sf7[tblStart+t*6+3:tblStart+t*6+6], tile.RawLon24)
		}
		if len(rb.SF7ExtraMid) > 0 {
			copy(sf7[tblStart+len(rb.Tiles)*6:], rb.SF7ExtraMid)
		}
		crdStart := int(crdOffW) * 2
		for n, nd := range rb.Nodes {
			binary.BigEndian.PutUint32(sf7[crdStart+n*4:crdStart+n*4+4], nd.RawCoordWord)
		}
		if len(rb.SF7Trailing) > 0 {
			copy(sf7[crdStart+len(rb.Nodes)*4:], rb.SF7Trailing)
		}
	}

	encodedSubframes := make(map[int][]byte, 15)
	encodedSubframes[0] = sf0
	encodedSubframes[1] = sf1
	encodedSubframes[2] = sf2
	if len(sf7) > 0 {
		encodedSubframes[7] = sf7
	}
	for k, raw := range rb.RawSubframes {
		if len(raw) > 0 {
			encodedSubframes[k] = raw
		}
	}

	out := make([]byte, hdrBytes, hdrBytes+1024)
	for i := 0; i < 15; i++ {
		p := 0x08 + i*6
		if p+6 > hdrBytes {
			break
		}
		sb := encodedSubframes[i]
		if len(sb) == 0 {
			binary.BigEndian.PutUint32(hdr[p:p+4], 0xFFFFFFFF)
			binary.BigEndian.PutUint16(hdr[p+4:p+6], 0)
			continue
		}
		offW := uint32(len(out) / 2)
		szW := uint16(len(sb) / 2)
		binary.BigEndian.PutUint32(hdr[p:p+4], offW)
		binary.BigEndian.PutUint16(hdr[p+4:p+6], szW)
		out = append(out, sb...)
	}
	copy(out[:hdrBytes], hdr)

	if len(rb.TailPadding) > 0 {
		out = append(out, rb.TailPadding...)
	} else if rem := len(out) % 32; rem != 0 {
		out = append(out, make([]byte, 32-rem)...)
	}
	return out, nil
}
