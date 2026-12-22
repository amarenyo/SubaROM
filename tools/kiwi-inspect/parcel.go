package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"sort"
)

const (
	// KiwiCoordScale converts raw 31-bit KIWI coordinate units (1/2048 arc-second) to decimal degrees.
	KiwiCoordScale = 3600.0 * 2048.0

	// Level directory sector ranges inside ALLDATA.KWI.
	Level0DirStartSec = 0x077B
	Level0DirSectors  = 0x2000 - 0x077B
	Level1DirStartSec = 0x027B
	Level1DirSectors  = 0x077B - 0x027B
)

// PackedParcelPtr is a 6-byte pointer `(packedAddr, len32)` inside a KIWI directory or neighbor list.
type PackedParcelPtr struct {
	PackedAddr uint32
	Len32      uint16
}

// FrameDesc describes one of up to 5 data frames inside a Parcel Data Management Frame (PDMF).
type FrameDesc struct {
	Index       int
	OffsetWords uint32
	SizeWords   uint16
}

// RoadPoint is one vertex in parcel-local coordinates (`0..65535`, X=East, Y=North).
type RoadPoint struct {
	X int
	Y int
}

// RoadNode stores one topology node inside a Frame 0 road record along with its shape flags and deltas.
type RoadNode struct {
	ShapeFlags uint16 // rawShapeWord & 0xFC00
	X          uint16
	Y          uint16
	Deltas     [][2]int8
}

// RoadPolyline is one decoded road link from Frame 0 (Road Data Frame) with full lossless metadata.
type RoadPolyline struct {
	LayerSlot       int
	PrefixMarker    uint16 // optional word >= 0xC000 preceding recWords (e.g. 0xE000)
	RecWords        uint16
	Attr            uint16
	NodeFlags       uint16 // rawNodeWord & 0xF000
	NodeCount       int
	NodeSecWords    uint16
	Meta14          [14]byte
	OpaqueSubheader bool
	NameSubWords    uint16
	PostSubWords    uint16
	Nodes           []RoadNode
	ConnTrailer     []byte
	NameSub         []byte
	PostSub         []byte
	NameWordOffsets []uint16
	StreetName      string
	Municipalities  []string
	Points          []RoadPoint
}

// RoadRoutingMeta holds decoded Frame 0 routing linkage and road attributes from Meta14 and ConnTrailer.
type RoadRoutingMeta struct {
	PtrTableWords   uint16
	RoadClassFlags  uint16
	GlobalLinkID    uint32
	MidNodeCount    uint16
	DeadEndStart    bool
	DeadEndEnd      bool
	HasLengthMeters bool
	LengthMeters    uint16
}

// RoutingMeta extracts Frame 0 routing metadata (global STDKIR LinkID, road class flags, dead-ends, length tag).
func (rd RoadPolyline) RoutingMeta() RoadRoutingMeta {
	m := RoadRoutingMeta{
		PtrTableWords:  binary.BigEndian.Uint16(rd.Meta14[0:2]),
		RoadClassFlags: binary.BigEndian.Uint16(rd.Meta14[6:8]),
		GlobalLinkID:   binary.BigEndian.Uint32(rd.Meta14[8:12]),
		MidNodeCount:   binary.BigEndian.Uint16(rd.Meta14[12:14]),
	}
	if rd.NodeCount > 0 && len(rd.ConnTrailer) >= rd.NodeCount*8 {
		c := rd.ConnTrailer
		if c[1] == 0xFF && c[2] == 0xFF && c[3] == 0xFF {
			m.DeadEndStart = true
		}
		lastOff := (rd.NodeCount - 1) * 8
		if c[lastOff+1] == 0xFF && c[lastOff+2] == 0xFF && c[lastOff+3] == 0xFF {
			m.DeadEndEnd = true
		}
	}
	ptrBytes := int(m.PtrTableWords) * 2
	if ptrBytes >= 8 && ptrBytes <= len(rd.ConnTrailer) {
		ptrTbl := rd.ConnTrailer[len(rd.ConnTrailer)-ptrBytes:]
		limit := len(ptrTbl) - int(m.MidNodeCount)*2
		for i := 2; i+4 <= limit; i += 2 {
			if ptrTbl[i] == 0x02 && ptrTbl[i+1] == 0x8E {
				m.HasLengthMeters = true
				m.LengthMeters = binary.BigEndian.Uint16(ptrTbl[i+2 : i+4])
				break
			}
		}
	}
	return m
}

// RoadLayerSlot describes one active road layer in the Frame 0 header.
type RoadLayerSlot struct {
	// Opaque records retain their ordinal among decoded roads.
	Opaque   map[int][]byte
	Index    int
	OffWords uint16
	RecCount uint16
	IsExt    bool
	Roads    []RoadPolyline
	RawExt   []byte
}

// RoadFrame holds the full decoded Frame 0 (Road Data Frame).
type RoadFrame struct {
	HdrWords uint16
	HdrMeta  [6]byte
	HdrExtra []byte
	Slots    []RoadLayerSlot
	Roads    []RoadPolyline
	Trailing []byte
}

// KiwiParcel holds the parsed PDMF header, coordinates, frames, road polylines, polygons, and labels of a parcel.
type KiwiParcel struct {
	Ptr         PackedParcelPtr
	ByteOffset  int64
	ByteLength  int64
	HdrWords    uint16
	RawHeader   []byte
	Lat         float64
	Lon         float64
	Frames      [5]FrameDesc
	Neighbors   [8]PackedParcelPtr
	RoadFrame   *RoadFrame
	Background  *BackgroundFrame
	Names       *NameFrame
	ExtFrames   [2][]byte // Raw Frame 3 & Frame 4 bytes
	TailPadding []byte
	Roads       []RoadPolyline
	NameStrings []string
	MinX, MaxX  int
	MinY, MaxY  int
}

// ParcelHit represents a parcel located near a target WGS84 coordinate.
type ParcelHit struct {
	Ptr        PackedParcelPtr
	ByteOffset int64
	ByteLength int64
	Lat        float64
	Lon        float64
	DistDeg    float64
}

// DecodePackedAddr converts a 6-byte KIWI `(packedAddr, len32)` pointer into byte offset and length.
func DecodePackedAddr(packed uint32, len32 uint16) (byteOff int64, byteLen int64) {
	sector := int64(packed >> 8)
	subBlock32 := int64(packed & 0x3F)
	return sector*udfSectorSize + subBlock32*32, int64(len32) * 32
}

// EncodePackedAddr converts a 32-byte-aligned byte offset and length into a 6-byte KIWI pointer.
func EncodePackedAddr(byteOff, byteLen int64) (PackedParcelPtr, error) {
	if byteOff < 0 || byteOff%32 != 0 {
		return PackedParcelPtr{}, fmt.Errorf("byte offset 0x%X is not 32-byte aligned", byteOff)
	}
	if byteLen <= 0 || byteLen%32 != 0 || byteLen/32 > 0xFFFF {
		return PackedParcelPtr{}, fmt.Errorf("byte length %d invalid for 16-bit Len32", byteLen)
	}
	sector := byteOff / udfSectorSize
	subBlock := (byteOff % udfSectorSize) / 32
	if sector > 0xFFFFFF {
		return PackedParcelPtr{}, fmt.Errorf("sector 0x%X overflows 24-bit packed sector field", sector)
	}
	return PackedParcelPtr{
		PackedAddr: uint32((sector << 8) | subBlock),
		Len32:      uint16(byteLen / 32),
	}, nil
}

// DecodeKiwiCoord converts a raw big-endian KIWI lat/lon word into signed decimal degrees.
func DecodeKiwiCoord(raw uint32) float64 {
	sign := 1.0
	if (raw & 0x80000000) != 0 {
		sign = -1.0
	}
	return sign * float64(raw&0x7FFFFFFF) / KiwiCoordScale
}

// EncodeKiwiCoord converts signed WGS84 decimal degrees into a raw big-endian KIWI lat/lon word.
func EncodeKiwiCoord(deg float64) uint32 {
	var signBit uint32
	if deg < 0 {
		signBit = 0x80000000
		deg = -deg
	}
	mag := uint32(math.Round(deg * KiwiCoordScale))
	return signBit | (mag & 0x7FFFFFFF)
}

// FindParcelsNear scans a level directory sector-by-sector for parcels near (targetLat, targetLon).
func FindParcelsNear(r io.ReaderAt, fileSize int64, dirStartSec, dirSectors int, targetLat, targetLon, maxRadiusDeg float64) (hits []ParcelHit, uniqueCount int, err error) {
	dirSize := dirSectors * udfSectorSize
	dirBuf := make([]byte, dirSize)
	nRead, err := r.ReadAt(dirBuf, int64(dirStartSec)*udfSectorSize)
	if err != nil && err != io.EOF {
		return nil, 0, fmt.Errorf("read level directory: %w", err)
	}
	dirBuf = dirBuf[:nRead]

	seen := make(map[uint32]PackedParcelPtr, 65536)
	for secOff := 0; secOff+udfSectorSize <= len(dirBuf); secOff += udfSectorSize {
		sec := dirBuf[secOff : secOff+udfSectorSize]
		startAlign := detectDirAlign(r, fileSize, sec)
		if startAlign < 0 {
			continue
		}
		for i := startAlign; i+6 <= len(sec); i += 6 {
			packed := binary.BigEndian.Uint32(sec[i : i+4])
			len32 := binary.BigEndian.Uint16(sec[i+4 : i+6])
			if packed == 0xFFFFFFFF || len32 == 0 || len32 > 0x4000 || (packed&0xC0) != 0 {
				continue
			}
			if int64(packed>>8) < 0x1800 {
				continue
			}
			if _, exists := seen[packed]; !exists {
				seen[packed] = PackedParcelPtr{PackedAddr: packed, Len32: len32}
			}
		}
	}
	uniqueCount = len(seen)

	var hdr [12]byte
	for _, ptr := range seen {
		byteOff, byteLen := DecodePackedAddr(ptr.PackedAddr, ptr.Len32)
		if byteOff < 0 || byteOff+12 > fileSize || byteLen < 0xA0 {
			continue
		}
		if _, err := r.ReadAt(hdr[:], byteOff); err != nil && err != io.EOF {
			continue
		}
		hw := binary.BigEndian.Uint16(hdr[0:2])
		if hw < 0x40 || hw > 0x80 {
			continue
		}
		lat := DecodeKiwiCoord(binary.BigEndian.Uint32(hdr[2:6]))
		lon := DecodeKiwiCoord(binary.BigEndian.Uint32(hdr[6:10]))
		dLat := lat - targetLat
		dLon := lon - targetLon
		dist := math.Hypot(dLat, dLon)
		if dist <= maxRadiusDeg {
			hits = append(hits, ParcelHit{
				Ptr:        ptr,
				ByteOffset: byteOff,
				ByteLength: byteLen,
				Lat:        lat,
				Lon:        lon,
				DistDeg:    dist,
			})
		}
	}

	sort.Slice(hits, func(i, j int) bool { return hits[i].DistDeg < hits[j].DistDeg })
	return hits, uniqueCount, nil
}

// ExpandNeighborsBFS walks the 8-neighbor graph from seed parcels within radiusDeg of (centerLat, centerLon).
func ExpandNeighborsBFS(r io.ReaderAt, seeds []*KiwiParcel, centerLat, centerLon, radiusDeg float64, maxParcels int) []*KiwiParcel {
	visited := make(map[uint32]bool, maxParcels)
	var out []*KiwiParcel
	var queue []*KiwiParcel

	for _, s := range seeds {
		if s == nil || visited[s.Ptr.PackedAddr] {
			continue
		}
		visited[s.Ptr.PackedAddr] = true
		out = append(out, s)
		queue = append(queue, s)
	}

	for len(queue) > 0 && len(out) < maxParcels {
		cur := queue[0]
		queue = queue[1:]
		for _, nb := range cur.Neighbors {
			if nb.PackedAddr == 0xFFFFFFFF || nb.Len32 == 0 || visited[nb.PackedAddr] {
				continue
			}
			visited[nb.PackedAddr] = true
			np, err := ParseParcel(r, nb.PackedAddr, nb.Len32)
			if err != nil {
				continue
			}
			if math.Hypot(np.Lat-centerLat, np.Lon-centerLon) <= radiusDeg {
				out = append(out, np)
				queue = append(queue, np)
				if len(out) >= maxParcels {
					break
				}
			}
		}
	}
	return out
}

func detectDirAlign(r io.ReaderAt, fileSize int64, dirBuf []byte) int {
	bestAlign := -1
	bestScore := 0
	var hdr [12]byte
	for _, align := range []int{0, 2, 4} {
		score := 0
		checked := 0
		for i := align; i+6 <= len(dirBuf) && checked < 25; i += 6 {
			p := binary.BigEndian.Uint32(dirBuf[i : i+4])
			l := binary.BigEndian.Uint16(dirBuf[i+4 : i+6])
			if p == 0xFFFFFFFF || l == 0 {
				continue
			}
			if l > 0x4000 || (p&0xC0) != 0 || int64(p>>8) < 0x1800 {
				continue
			}
			checked++
			off, blen := DecodePackedAddr(p, l)
			if off < 0 || off+12 > fileSize || blen < 0xA0 {
				continue
			}
			if _, err := r.ReadAt(hdr[:], off); err != nil {
				continue
			}
			hdrW := binary.BigEndian.Uint16(hdr[0:2])
			lat := DecodeKiwiCoord(binary.BigEndian.Uint32(hdr[2:6]))
			lon := DecodeKiwiCoord(binary.BigEndian.Uint32(hdr[6:10]))
			if hdrW >= 0x40 && hdrW <= 0x80 && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			bestAlign = align
		}
	}
	return bestAlign
}

// ParseParcel reads and decodes one KIWI parcel (PDMF header, Frame 0 RDF, Frame 1 BDF, Frame 2 NDF).
func ParseParcel(r io.ReaderAt, packed uint32, len32 uint16) (*KiwiParcel, error) {
	buf, byteOff, byteLen, err := ReadParcelRaw(r, packed, len32)
	if err != nil {
		return nil, err
	}
	return ParseParcelBytes(buf, PackedParcelPtr{PackedAddr: packed, Len32: len32}, byteOff, byteLen)
}

// ReadParcelRaw reads the raw bytes of a parcel from r.
func ReadParcelRaw(r io.ReaderAt, packed uint32, len32 uint16) ([]byte, int64, int64, error) {
	byteOff, byteLen := DecodePackedAddr(packed, len32)
	if byteLen < 0x90 || byteLen > 16*1024*1024 {
		return nil, 0, 0, fmt.Errorf("invalid parcel length %d at 0x%X", byteLen, byteOff)
	}
	buf := make([]byte, byteLen)
	n, err := r.ReadAt(buf, byteOff)
	if err != nil && err != io.EOF {
		return nil, 0, 0, err
	}
	if int64(n) < byteLen {
		buf = buf[:n]
	}
	return buf, byteOff, byteLen, nil
}

// ParseParcelBytes parses an in-memory parcel buffer across all PDMF frames.
func ParseParcelBytes(buf []byte, ptr PackedParcelPtr, byteOff, byteLen int64) (*KiwiParcel, error) {
	if len(buf) < 0x46 {
		return nil, fmt.Errorf("parcel buffer too small (%d bytes)", len(buf))
	}
	hdrWords := binary.BigEndian.Uint16(buf[0:2])
	hdrBytes := int(hdrWords) * 2
	if hdrBytes < 0x46 || hdrBytes > len(buf) {
		hdrBytes = minInt(len(buf), 0xA0)
	}

	p := &KiwiParcel{
		Ptr:        ptr,
		ByteOffset: byteOff,
		ByteLength: byteLen,
		HdrWords:   hdrWords,
		RawHeader:  append([]byte(nil), buf[:hdrBytes]...),
		Lat:        DecodeKiwiCoord(binary.BigEndian.Uint32(buf[2:6])),
		Lon:        DecodeKiwiCoord(binary.BigEndian.Uint32(buf[6:10])),
		MinX:       1 << 30,
		MinY:       1 << 30,
	}

	maxFrameEnd := hdrBytes
	for i := 0; i < 5; i++ {
		off := 0x28 + i*6
		if off+6 > len(buf) {
			break
		}
		fd := FrameDesc{
			Index:       i,
			OffsetWords: binary.BigEndian.Uint32(buf[off : off+4]),
			SizeWords:   binary.BigEndian.Uint16(buf[off+4 : off+6]),
		}
		p.Frames[i] = fd
		if fd.OffsetWords != 0xFFFFFFFF && fd.SizeWords > 0 {
			end := int(fd.OffsetWords)*2 + int(fd.SizeWords)*2
			if end <= len(buf) && end > maxFrameEnd {
				maxFrameEnd = end
			}
		}
	}
	if maxFrameEnd < len(buf) {
		p.TailPadding = append([]byte(nil), buf[maxFrameEnd:]...)
	}

	for i := 0; i < 8; i++ {
		off := 0x70 + i*6
		if off+6 > len(buf) {
			break
		}
		p.Neighbors[i] = PackedParcelPtr{
			PackedAddr: binary.BigEndian.Uint32(buf[off : off+4]),
			Len32:      binary.BigEndian.Uint16(buf[off+4 : off+6]),
		}
	}

	// Frame 2: Name Data Frame (parsed before resolving Frame 0 street names)
	if f2, ok := sliceFrame(buf, p.Frames[2]); ok {
		if nf, err := ParseNameFrame(f2); err == nil {
			p.Names = nf
			p.NameStrings = collectNameStrings(nf)
		} else {
			p.NameStrings = extractPrintableTokens(f2, 3, 60)
		}
	}

	// Frame 0: Road Data Frame
	if f0, ok := sliceFrame(buf, p.Frames[0]); ok {
		if rf, err := ParseRoadFrameFull(f0); err == nil {
			p.RoadFrame = rf
			if p.Names != nil {
				resolveRoadNames(rf, p.Names)
			}
			p.Roads = rf.Roads
		}
	}

	// Frame 1: Background Data Frame (BDF)
	if f1, ok := sliceFrame(buf, p.Frames[1]); ok {
		if bf, err := ParseBackgroundFrame(f1); err == nil {
			p.Background = bf
		}
	}

	// Frames 3 & 4: DENSO extension frames (raw preserved for lossless round-trip)
	for i := 3; i <= 4; i++ {
		if fx, ok := sliceFrame(buf, p.Frames[i]); ok {
			p.ExtFrames[i-3] = append([]byte(nil), fx...)
		}
	}

	// Compute local coordinate bounding box across roads and BDF geometry.
	hasPts := false
	updateBBox := func(pt RoadPoint) {
		hasPts = true
		if pt.X < p.MinX {
			p.MinX = pt.X
		}
		if pt.X > p.MaxX {
			p.MaxX = pt.X
		}
		if pt.Y < p.MinY {
			p.MinY = pt.Y
		}
		if pt.Y > p.MaxY {
			p.MaxY = pt.Y
		}
	}
	for _, rd := range p.Roads {
		for _, pt := range rd.Points {
			updateBBox(pt)
		}
	}
	if !hasPts && p.Background != nil {
		for _, feat := range p.Background.Features {
			for _, pt := range feat.Points {
				updateBBox(pt)
			}
		}
	}
	if !hasPts {
		p.MinX, p.MinY = 0, 0
	}

	return p, nil
}

func collectNameStrings(nf *NameFrame) []string {
	var out []string
	for _, slot := range nf.Slots {
		for _, rec := range slot.Records {
			if rec.Text != "" {
				out = append(out, rec.Text)
			}
		}
	}
	return out
}

func resolveRoadNames(rf *RoadFrame, nf *NameFrame) {
	resolveRec := func(rd *RoadPolyline) {
		if len(rd.NameSub) < 6 {
			return
		}
		seenMuni := make(map[string]struct{})
		for off := 4; off+2 <= len(rd.NameSub); off += 2 {
			w := binary.BigEndian.Uint16(rd.NameSub[off : off+2])
			nr, ok := nf.ByWordOffset[w]
			if !ok || nr.Slot != 13 {
				continue
			}
			rd.NameWordOffsets = append(rd.NameWordOffsets, w)
			switch nr.Kind {
			case "street":
				if rd.StreetName == "" && nr.Text != "" {
					rd.StreetName = nr.Text
				}
			case "municipality":
				if nr.Text != "" {
					if _, dup := seenMuni[nr.Text]; !dup {
						seenMuni[nr.Text] = struct{}{}
						rd.Municipalities = append(rd.Municipalities, nr.Text)
					}
				}
			default:
				if rd.StreetName == "" && nr.Text != "" {
					rd.StreetName = nr.Text
				}
			}
		}
	}

	for si := range rf.Slots {
		for ri := range rf.Slots[si].Roads {
			resolveRec(&rf.Slots[si].Roads[ri])
		}
	}
	rf.Roads = rf.Roads[:0]
	for si := range rf.Slots {
		rf.Roads = append(rf.Roads, rf.Slots[si].Roads...)
	}
}

func sliceFrame(buf []byte, fd FrameDesc) ([]byte, bool) {
	if fd.OffsetWords == 0xFFFFFFFF || fd.SizeWords == 0 {
		return nil, false
	}
	start := int(fd.OffsetWords) * 2
	end := start + int(fd.SizeWords)*2
	if start < 0 || end > len(buf) || start >= end {
		return nil, false
	}
	return buf[start:end], true
}

// ParseRoadFrame decodes road polylines across all active road layers inside a KIWI Road Data Frame.
func ParseRoadFrame(frame []byte) ([]RoadPolyline, error) {
	rf, err := ParseRoadFrameFull(frame)
	if err != nil {
		return nil, err
	}
	return rf.Roads, nil
}

// ParseRoadFrameFull decodes Frame 0 losslessly, preserving layer slots, flags, trailers, and extension slots.
func ParseRoadFrameFull(frame []byte) (*RoadFrame, error) {
	if len(frame) < 16 {
		return nil, fmt.Errorf("road frame too small (%d bytes)", len(frame))
	}
	hdrWords := binary.BigEndian.Uint16(frame[0:2])
	hdrBytes := int(hdrWords) * 2
	if hdrBytes < 12 || hdrBytes > len(frame) {
		return nil, fmt.Errorf("invalid road frame header size %d", hdrBytes)
	}

	numSlots := (hdrBytes - 8) / 4
	slotTableEnd := 8 + numSlots*4
	var hdrExtra []byte
	if slotTableEnd < hdrBytes {
		hdrExtra = append([]byte(nil), frame[slotTableEnd:hdrBytes]...)
	}

	rf := &RoadFrame{
		HdrWords: hdrWords,
		HdrExtra: hdrExtra,
		Slots:    make([]RoadLayerSlot, numSlots),
	}
	copy(rf.HdrMeta[:], frame[2:8])

	// First pass: collect active slot offsets sorted so extension slots know their exact span.
	type activeSpan struct {
		slotIdx int
		start   int
	}
	var active []activeSpan
	for s := 0; s < numSlots; s++ {
		p := 8 + s*4
		offW := binary.BigEndian.Uint16(frame[p : p+2])
		rc := binary.BigEndian.Uint16(frame[p+2 : p+4])
		rf.Slots[s] = RoadLayerSlot{
			Index:    s,
			OffWords: offW,
			RecCount: rc,
		}
		if offW != 0xFFFF && rc > 0 {
			pos := int(offW) * 2
			if pos >= hdrBytes && pos < len(frame) {
				active = append(active, activeSpan{slotIdx: s, start: pos})
			}
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].start < active[j].start })

	nextStartFor := make(map[int]int, len(active))
	for i, sp := range active {
		if i+1 < len(active) {
			nextStartFor[sp.slotIdx] = active[i+1].start
		} else {
			nextStartFor[sp.slotIdx] = len(frame)
		}
	}

	maxEnd := hdrBytes
	for _, sp := range active {
		s := sp.slotIdx
		pos := sp.start
		slotEnd := nextStartFor[s]
		rc := int(rf.Slots[s].RecCount)

		// Non-road extension slots (e.g. Slot 18 starting with 0x0F67 or slot >= 16) are preserved verbatim.
		if s >= 16 || (pos+2 <= len(frame) && binary.BigEndian.Uint16(frame[pos:pos+2]) == 0x0F67) {
			rf.Slots[s].IsExt = true
			rf.Slots[s].RawExt = append([]byte(nil), frame[pos:slotEnd]...)
			if slotEnd > maxEnd {
				maxEnd = slotEnd
			}
			continue
		}

		for r := 0; r < rc && pos+4 <= slotEnd; r++ {
			w := binary.BigEndian.Uint16(frame[pos : pos+2])
			var prefix uint16
			posRec := pos
			if w >= 0xC000 {
				prefix = w
				posRec += 2
			}
			if posRec+4 > slotEnd {
				break
			}
			recWords := binary.BigEndian.Uint16(frame[posRec : posRec+2])
			if recWords < 14 {
				break
			}
			nextPos := posRec + int(recWords)*2
			if nextPos > slotEnd {
				break
			}

			rec := frame[posRec+2 : nextPos]
			if poly, ok := decodeRoadRecord(s, prefix, recWords, rec); ok {
				rf.Slots[s].Roads = append(rf.Slots[s].Roads, poly)
				rf.Roads = append(rf.Roads, poly)
			} else {
				if rf.Slots[s].Opaque == nil {
					rf.Slots[s].Opaque = make(map[int][]byte)
				}
				rf.Slots[s].Opaque[r] = append([]byte(nil), frame[pos:nextPos]...)
			}
			pos = nextPos
		}
		if pos > maxEnd {
			maxEnd = pos
		}
	}

	if maxEnd < len(frame) {
		rf.Trailing = append([]byte(nil), frame[maxEnd:]...)
	}
	return rf, nil
}

func decodeRoadRecord(layerSlot int, prefixMarker, recWords uint16, rec []byte) (RoadPolyline, bool) {
	if len(rec) < 0x18+6 {
		return RoadPolyline{}, false
	}
	attr := binary.BigEndian.Uint16(rec[0:2])
	rawNodeWord := binary.BigEndian.Uint16(rec[2:4])
	nodeFlags := rawNodeWord & 0xF000
	nodeCount := int(rawNodeWord & 0x0FFF)
	if nodeCount <= 0 || nodeCount > 512 {
		return RoadPolyline{}, false
	}
	nodeSecWords := binary.BigEndian.Uint16(rec[4:6])
	var meta14 [14]byte
	copy(meta14[:], rec[6:0x14])
	nameSubWords := binary.BigEndian.Uint16(rec[0x14:0x16])
	postSubWords := binary.BigEndian.Uint16(rec[0x16:0x18])

	pos := 0x18
	nodes := make([]RoadNode, 0, nodeCount)
	pts := make([]RoadPoint, 0, nodeCount*2)
	for n := 0; n < nodeCount; n++ {
		if pos+6 > len(rec) {
			return RoadPolyline{}, false
		}
		rawShapeWord := binary.BigEndian.Uint16(rec[pos : pos+2])
		shapeFlags := rawShapeWord & 0xFC00
		shapeCount := int(rawShapeWord & 0x03FF)
		x := binary.BigEndian.Uint16(rec[pos+2 : pos+4])
		y := binary.BigEndian.Uint16(rec[pos+4 : pos+6])
		pos += 6
		if pos+shapeCount*2 > len(rec) {
			return RoadPolyline{}, false
		}

		deltas := make([][2]int8, shapeCount)
		pts = append(pts, RoadPoint{X: int(x), Y: int(y)})
		curX, curY := int(x), int(y)
		for s := 0; s < shapeCount; s++ {
			dx := int8(rec[pos])
			dy := int8(rec[pos+1])
			pos += 2
			deltas[s] = [2]int8{dx, dy}
			curX += int(dx)
			curY += int(dy)
			pts = append(pts, RoadPoint{X: curX, Y: curY})
		}
		nodes = append(nodes, RoadNode{
			ShapeFlags: shapeFlags,
			X:          x,
			Y:          y,
			Deltas:     deltas,
		})
	}

	if len(pts) < 2 {
		return RoadPolyline{}, false
	}

	var connTrailer, nameSub, postSub []byte
	subTotalBytes := (int(nameSubWords) + int(postSubWords)) * 2
	subStart := len(rec) - subTotalBytes
	nameBytes := int(nameSubWords) * 2
	if subTotalBytes > 0 && subStart >= pos && subStart+nameBytes <= len(rec) {
		if pos < subStart {
			connTrailer = append([]byte(nil), rec[pos:subStart]...)
		}
		if nameBytes > 0 {
			nameSub = append([]byte(nil), rec[subStart:subStart+nameBytes]...)
		}
		if subStart+nameBytes < len(rec) {
			postSub = append([]byte(nil), rec[subStart+nameBytes:]...)
		}
	} else if pos < len(rec) {
		connTrailer = append([]byte(nil), rec[pos:]...)
	}

	return RoadPolyline{
		LayerSlot:       layerSlot,
		PrefixMarker:    prefixMarker,
		RecWords:        recWords,
		Attr:            attr,
		NodeFlags:       nodeFlags,
		NodeCount:       nodeCount,
		NodeSecWords:    nodeSecWords,
		Meta14:          meta14,
		OpaqueSubheader: subStart < pos,
		NameSubWords:    nameSubWords,
		PostSubWords:    postSubWords,
		Nodes:           nodes,
		ConnTrailer:     connTrailer,
		NameSub:         nameSub,
		PostSub:         postSub,
		Points:          pts,
	}, true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
