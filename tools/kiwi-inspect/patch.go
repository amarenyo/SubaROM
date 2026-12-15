package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

// NeighborBackRef identifies a neighbor parcel's +0x70 slot that points back to the patched parcel.
type NeighborBackRef struct {
	NeighborByteOffset int64 `json:"neighbor_byte_offset"`
	SlotIndex          int   `json:"slot_index"`
	PtrByteOffset      int64 `json:"ptr_byte_offset"`
}

// ParcelPatchSlot describes an existing Level 0 parcel location inside ALLDATA.KWI and all references to update.
type ParcelPatchSlot struct {
	OriginLat          float64            `json:"origin_lat"`
	OriginLon          float64            `json:"origin_lon"`
	DirByteOffset      int64              `json:"dir_byte_offset"`
	AllDirOffsets      []int64            `json:"all_dir_offsets"`
	OldPtr             PackedParcelPtr    `json:"old_ptr"`
	OldByteOffset      int64              `json:"old_byte_offset"`
	OldByteLength      int64              `json:"old_byte_length"`
	Neighbors          [8]PackedParcelPtr `json:"neighbors"`
	NeighborRefs       []NeighborBackRef  `json:"neighbor_refs"`
	IsSuperParcelSplit bool               `json:"is_super_parcel_split,omitempty"`
	SuperSpanLat       int                `json:"super_span_lat,omitempty"`
	SuperSpanLon       int                `json:"super_span_lon,omitempty"`
}

// PatchPlanEntry summarizes how a compiled OSM parcel maps into an existing ALLDATA.KWI Level 0 slot.
type PatchPlanEntry struct {
	CellLat       int     `json:"cell_lat"`
	CellLon       int     `json:"cell_lon"`
	OriginLat     float64 `json:"origin_lat"`
	OriginLon     float64 `json:"origin_lon"`
	NewByteSize   int     `json:"new_byte_size"`
	FoundExisting bool    `json:"found_existing"`
	DirByteOffset int64   `json:"dir_byte_offset,omitempty"`
	OldByteOffset int64   `json:"old_byte_offset,omitempty"`
	OldByteLength int64   `json:"old_byte_length,omitempty"`
	NeighborRefs  int     `json:"neighbor_refs_to_update"`
	Note          string  `json:"note"`
}

// ParcelPatchInput supplies replacement bytes for a specific Level 0 parcel cell.
type ParcelPatchInput struct {
	OriginLat float64
	OriginLon float64
	Data      []byte
}

// PatchedParcelResult reports the written pointer and updated references for one patched parcel.
type PatchedParcelResult struct {
	OriginLat         float64
	OriginLon         float64
	NewByteOffset     int64
	NewByteLength     int64
	NewPtr            PackedParcelPtr
	UpdatedDirOffsets []int64
	UpdatedBackRefCnt int
}

// PatchReport summarizes all edits applied to a writable ALLDATA.KWI copy.
type PatchReport struct {
	TargetPath   string
	OriginalSize int64
	NewSize      int64
	Patched      []PatchedParcelResult
}

type discoveredParcelHdr struct {
	Ptr       PackedParcelPtr
	ByteOff   int64
	ByteLen   int64
	Lat       float64
	Lon       float64
	SpanLat   int
	SpanLon   int
	Neighbors [8]PackedParcelPtr
}

func parseParcelCellSpan(hdr []byte) (spanLat, spanLon int) {
	spanLat, spanLon = 1, 1
	if len(hdr) >= 0x0E && ((hdr[0x0C]&0xE0) == 0xA0 || (hdr[0x0C] == 0xA0 && hdr[0x0D] != 0)) {
		sl := int((hdr[0x0D]>>4)&0x0F) + 1
		so := int(hdr[0x0D]&0x0F) + 1
		if sl >= 1 && sl <= 16 && so >= 1 && so <= 16 {
			return sl, so
		}
	}
	return 1, 1
}

// LocateLevel0ParcelSlot scans the standard ALLDATA.KWI Level 0 directory for (targetLat, targetLon).
func LocateLevel0ParcelSlot(r io.ReaderAt, fileSize int64, targetLat, targetLon float64) (*ParcelPatchSlot, error) {
	slots, errs := locateLevel0SlotsBatch(r, fileSize, Level0DirStartSec, Level0DirSectors, [][2]float64{{targetLat, targetLon}})
	if len(errs) > 0 && errs[0] != nil {
		return nil, errs[0]
	}
	return slots[0], nil
}

func locateLevel0SlotInRange(r io.ReaderAt, fileSize int64, dirStartSec, dirSectors int, targetLat, targetLon float64) (*ParcelPatchSlot, error) {
	slots, errs := locateLevel0SlotsBatch(r, fileSize, dirStartSec, dirSectors, [][2]float64{{targetLat, targetLon}})
	if len(errs) > 0 && errs[0] != nil {
		return nil, errs[0]
	}
	return slots[0], nil
}

// locateLevel0SlotsBatch reads the Level 0 directory once, expands seeds via 8-neighbor BFS,
// and resolves exact 6-byte directory offsets even across intra-sector sub-table transitions.
func locateLevel0SlotsBatch(
	r io.ReaderAt,
	fileSize int64,
	dirStartSec, dirSectors int,
	targets [][2]float64,
) ([]*ParcelPatchSlot, []error) {
	nTargets := len(targets)
	slots := make([]*ParcelPatchSlot, nTargets)
	errs := make([]error, nTargets)
	if nTargets == 0 {
		return slots, errs
	}

	dirBase := int64(dirStartSec) * udfSectorSize
	dirSize := int64(dirSectors) * udfSectorSize
	if dirBase >= fileSize {
		err := fmt.Errorf("Level 0 directory offset 0x%X beyond EOF 0x%X", dirBase, fileSize)
		for i := range errs {
			errs[i] = err
		}
		return slots, errs
	}
	if dirBase+dirSize > fileSize {
		dirSize = fileSize - dirBase
	}
	dirBuf := make([]byte, dirSize)
	nRead, err := r.ReadAt(dirBuf, dirBase)
	if err != nil && err != io.EOF {
		rerr := fmt.Errorf("read Level 0 directory: %w", err)
		for i := range errs {
			errs[i] = rerr
		}
		return slots, errs
	}
	dirBuf = dirBuf[:nRead]

	// Compute target bounding center and search radius.
	minLat, maxLat := targets[0][0], targets[0][0]
	minLon, maxLon := targets[0][1], targets[0][1]
	for _, t := range targets[1:] {
		if t[0] < minLat {
			minLat = t[0]
		}
		if t[0] > maxLat {
			maxLat = t[0]
		}
		if t[1] < minLon {
			minLon = t[1]
		}
		if t[1] > maxLon {
			maxLon = t[1]
		}
	}
	centerLat := (minLat + maxLat) / 2.0
	centerLon := (minLon + maxLon) / 2.0
	radius := math.Hypot(maxLat-minLat, maxLon-minLon)/2.0 + 0.15
	if radius < 0.20 {
		radius = 0.20
	}

	minDataSec := int64(dirStartSec + dirSectors)
	discovered := discoverLevel0ParcelsNear(r, fileSize, dirBuf, minDataSec, centerLat, centerLon, radius)

	for ti, tgt := range targets {
		tLat, tLon := tgt[0], tgt[1]
		var best *discoveredParcelHdr
		bestDist := math.Inf(1)
		for _, dp := range discovered {
			d := math.Hypot(dp.Lat-tLat, dp.Lon-tLon)
			if d <= 0.004 && d < bestDist {
				bestDist = d
				best = dp
			}
		}

		var superMatch *discoveredParcelHdr
		if best == nil {
			bestSpanArea := 1 << 30
			for _, dp := range discovered {
				if dp.SpanLat <= 1 && dp.SpanLon <= 1 {
					continue
				}
				endLat := dp.Lat + float64(dp.SpanLat)*Level0DLat
				endLon := dp.Lon + float64(dp.SpanLon)*Level0DLon
				if tLat >= dp.Lat-0.002 && tLat < endLat-0.002 && tLon >= dp.Lon-0.002 && tLon < endLon-0.002 {
					area := dp.SpanLat * dp.SpanLon
					if area < bestSpanArea {
						bestSpanArea = area
						superMatch = dp
					}
				}
			}
		}

		if best == nil && superMatch == nil {
			errs[ti] = fmt.Errorf("no existing Level 0 parcel found near (%.5f, %.5f)", tLat, tLon)
			continue
		}

		if best != nil {
			dirOffs := findExactDirPtrOffsets(dirBuf, dirBase, best.Ptr)
			if len(dirOffs) == 0 {
				errs[ti] = fmt.Errorf("parcel 0x%08X (len32=0x%04X) at (%.5f, %.5f) not found in raw Level 0 directory", best.Ptr.PackedAddr, best.Ptr.Len32, best.Lat, best.Lon)
				continue
			}

			slot := &ParcelPatchSlot{
				OriginLat:     best.Lat,
				OriginLon:     best.Lon,
				DirByteOffset: dirOffs[0],
				AllDirOffsets: dirOffs,
				OldPtr:        best.Ptr,
				OldByteOffset: best.ByteOff,
				OldByteLength: best.ByteLen,
				Neighbors:     best.Neighbors,
			}

			var nbHdr [0xA0]byte
			for i := 0; i < 8; i++ {
				nb := best.Neighbors[i]
				if nb.PackedAddr == 0xFFFFFFFF || nb.Len32 == 0 {
					continue
				}
				nbOff, nbLen := DecodePackedAddr(nb.PackedAddr, nb.Len32)
				if nbOff < 0 || nbOff+0xA0 > fileSize || nbLen < 0xA0 {
					continue
				}
				if _, err := r.ReadAt(nbHdr[:], nbOff); err != nil && err != io.EOF {
					continue
				}
				for s := 0; s < 8; s++ {
					so := 0x70 + s*6
					bp := binary.BigEndian.Uint32(nbHdr[so : so+4])
					bl := binary.BigEndian.Uint16(nbHdr[so+4 : so+6])
					if bp == best.Ptr.PackedAddr && bl == best.Ptr.Len32 {
						slot.NeighborRefs = append(slot.NeighborRefs, NeighborBackRef{
							NeighborByteOffset: nbOff,
							SlotIndex:          s,
							PtrByteOffset:      nbOff + int64(so),
						})
					}
				}
			}
			slots[ti] = slot
			continue
		}

		// Split one 1x1 cell out of a covering multi-cell alpine super-parcel.
		dirOffs := findExactDirPtrOffsets(dirBuf, dirBase, superMatch.Ptr)
		expectedCells := superMatch.SpanLat * superMatch.SpanLon
		if len(dirOffs) != expectedCells {
			errs[ti] = fmt.Errorf("super-parcel 0x%08X (%dx%d) expected %d dir entries, found %d",
				superMatch.Ptr.PackedAddr, superMatch.SpanLat, superMatch.SpanLon, expectedCells, len(dirOffs))
			continue
		}
		dRow := int(math.Round((tLat - superMatch.Lat) / Level0DLat))
		dCol := int(math.Round((tLon - superMatch.Lon) / Level0DLon))
		if dRow < 0 || dRow >= superMatch.SpanLat || dCol < 0 || dCol >= superMatch.SpanLon {
			errs[ti] = fmt.Errorf("target (%.5f, %.5f) out of super-parcel bounds", tLat, tLon)
			continue
		}
		cellDirOff := dirOffs[dRow*superMatch.SpanLon+dCol]
		var rowStride int64 = 0xC0
		if superMatch.SpanLat > 1 && superMatch.SpanLon < len(dirOffs) {
			inferred := dirOffs[superMatch.SpanLon] - dirOffs[0]
			if inferred > 0 && inferred <= 0x1000 {
				rowStride = inferred
			}
		}

		// Adjacent neighbor slots in Level 0 grid around cellDirOff (rows increase northward).
		nbRel := [8][2]int64{
			{+1, 0},  // 0: N
			{+1, +1}, // 1: NE
			{0, +1},  // 2: E
			{-1, +1}, // 3: SE
			{-1, 0},  // 4: S
			{-1, -1}, // 5: SW
			{0, -1},  // 6: W
			{+1, -1}, // 7: NW
		}
		var nbs [8]PackedParcelPtr
		var nbRefs []NeighborBackRef
		var nbHdr [0xA0]byte
		seenBackRef := make(map[int64]bool)

		for i := 0; i < 8; i++ {
			nbs[i] = PackedParcelPtr{PackedAddr: 0xFFFFFFFF, Len32: 0}
			absOff := cellDirOff + nbRel[i][0]*rowStride + nbRel[i][1]*6
			relOff := absOff - dirBase
			if relOff < 0 || relOff+6 > int64(len(dirBuf)) {
				continue
			}
			np := PackedParcelPtr{
				PackedAddr: binary.BigEndian.Uint32(dirBuf[relOff : relOff+4]),
				Len32:      binary.BigEndian.Uint16(dirBuf[relOff+4 : relOff+6]),
			}
			if np.PackedAddr == 0xFFFFFFFF || np.Len32 == 0 {
				continue
			}
			nbs[i] = np
			if np == superMatch.Ptr {
				continue // shared super-parcel keeps its own +0x70 table for the remaining cells
			}
			nbOff, nbLen := DecodePackedAddr(np.PackedAddr, np.Len32)
			if nbOff < 0 || nbOff+0xA0 > fileSize || nbLen < 0xA0 {
				continue
			}
			if _, err := r.ReadAt(nbHdr[:], nbOff); err != nil && err != io.EOF {
				continue
			}
			opp := (i + 4) % 8
			so := 0x70 + opp*6
			bp := binary.BigEndian.Uint32(nbHdr[so : so+4])
			bl := binary.BigEndian.Uint16(nbHdr[so+4 : so+6])
			if bp == superMatch.Ptr.PackedAddr && bl == superMatch.Ptr.Len32 {
				ptrOff := nbOff + int64(so)
				if !seenBackRef[ptrOff] {
					seenBackRef[ptrOff] = true
					nbRefs = append(nbRefs, NeighborBackRef{
						NeighborByteOffset: nbOff,
						SlotIndex:          opp,
						PtrByteOffset:      ptrOff,
					})
				}
			}
		}

		slots[ti] = &ParcelPatchSlot{
			OriginLat:          tLat,
			OriginLon:          tLon,
			DirByteOffset:      cellDirOff,
			AllDirOffsets:      []int64{cellDirOff},
			OldPtr:             superMatch.Ptr,
			OldByteOffset:      superMatch.ByteOff,
			OldByteLength:      superMatch.ByteLen,
			Neighbors:          nbs,
			NeighborRefs:       nbRefs,
			IsSuperParcelSplit: true,
			SuperSpanLat:       superMatch.SpanLat,
			SuperSpanLon:       superMatch.SpanLon,
		}
	}

	return slots, errs
}

func discoverLevel0ParcelsNear(
	r io.ReaderAt,
	fileSize int64,
	dirBuf []byte,
	minDataSec int64,
	centerLat, centerLon, radiusDeg float64,
) []*discoveredParcelHdr {
	seenPtr := make(map[uint32]PackedParcelPtr, 65536)
	for secOff := 0; secOff+udfSectorSize <= len(dirBuf); secOff += udfSectorSize {
		sec := dirBuf[secOff : secOff+udfSectorSize]
		startAlign := detectDirAlignMinSec(r, fileSize, sec, minDataSec)
		if startAlign < 0 {
			continue
		}
		for i := startAlign; i+6 <= len(sec); i += 6 {
			packed := binary.BigEndian.Uint32(sec[i : i+4])
			len32 := binary.BigEndian.Uint16(sec[i+4 : i+6])
			if packed == 0xFFFFFFFF || len32 == 0 || len32 > 0x4000 || (packed&0xC0) != 0 {
				continue
			}
			if int64(packed>>8) < minDataSec {
				continue
			}
			if _, exists := seenPtr[packed]; !exists {
				seenPtr[packed] = PackedParcelPtr{PackedAddr: packed, Len32: len32}
			}
		}
	}

	readParcelHdr := func(ptr PackedParcelPtr) (*discoveredParcelHdr, bool) {
		byteOff, byteLen := DecodePackedAddr(ptr.PackedAddr, ptr.Len32)
		if byteOff < 0 || byteOff+0xA0 > fileSize || byteLen < 0xA0 {
			return nil, false
		}
		var hdr [0xA0]byte
		if _, err := r.ReadAt(hdr[:], byteOff); err != nil && err != io.EOF {
			return nil, false
		}
		hw := binary.BigEndian.Uint16(hdr[0:2])
		if hw < 0x40 || hw > 0x80 {
			return nil, false
		}
		lat := DecodeKiwiCoord(binary.BigEndian.Uint32(hdr[2:6]))
		lon := DecodeKiwiCoord(binary.BigEndian.Uint32(hdr[6:10]))
		if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			return nil, false
		}
		spanLat, spanLon := parseParcelCellSpan(hdr[:])
		dp := &discoveredParcelHdr{
			Ptr:     ptr,
			ByteOff: byteOff,
			ByteLen: byteLen,
			Lat:     lat,
			Lon:     lon,
			SpanLat: spanLat,
			SpanLon: spanLon,
		}
		for i := 0; i < 8; i++ {
			off := 0x70 + i*6
			dp.Neighbors[i] = PackedParcelPtr{
				PackedAddr: binary.BigEndian.Uint32(hdr[off : off+4]),
				Len32:      binary.BigEndian.Uint16(hdr[off+4 : off+6]),
			}
		}
		return dp, true
	}

	var seeds []*discoveredParcelHdr
	for _, ptr := range seenPtr {
		dp, ok := readParcelHdr(ptr)
		if !ok {
			continue
		}
		if math.Hypot(dp.Lat-centerLat, dp.Lon-centerLon) <= radiusDeg {
			seeds = append(seeds, dp)
		}
	}
	sort.Slice(seeds, func(i, j int) bool {
		return math.Hypot(seeds[i].Lat-centerLat, seeds[i].Lon-centerLon) <
			math.Hypot(seeds[j].Lat-centerLat, seeds[j].Lon-centerLon)
	})

	// Lightweight BFS over 8-neighbor +0x70 headers recovers parcels living inside mid-sector sub-tables.
	visited := make(map[uint32]bool, 512)
	var out []*discoveredParcelHdr
	var queue []*discoveredParcelHdr
	for _, s := range seeds {
		if visited[s.Ptr.PackedAddr] {
			continue
		}
		visited[s.Ptr.PackedAddr] = true
		out = append(out, s)
		queue = append(queue, s)
	}
	const maxBFS = 512
	for len(queue) > 0 && len(out) < maxBFS {
		cur := queue[0]
		queue = queue[1:]
		for _, nb := range cur.Neighbors {
			if nb.PackedAddr == 0xFFFFFFFF || nb.Len32 == 0 || visited[nb.PackedAddr] {
				continue
			}
			visited[nb.PackedAddr] = true
			dp, ok := readParcelHdr(nb)
			if !ok {
				continue
			}
			if math.Hypot(dp.Lat-centerLat, dp.Lon-centerLon) <= radiusDeg+0.05 {
				out = append(out, dp)
				queue = append(queue, dp)
				if len(out) >= maxBFS {
					break
				}
			}
		}
	}
	return out
}

func findExactDirPtrOffsets(dirBuf []byte, dirBase int64, ptr PackedParcelPtr) []int64 {
	var needle [6]byte
	binary.BigEndian.PutUint32(needle[0:4], ptr.PackedAddr)
	binary.BigEndian.PutUint16(needle[4:6], ptr.Len32)

	var offs []int64
	pos := 0
	for pos+6 <= len(dirBuf) {
		rel := bytes.Index(dirBuf[pos:], needle[:])
		if rel < 0 {
			break
		}
		abs := pos + rel
		if abs%2 == 0 {
			offs = append(offs, dirBase+int64(abs))
		}
		pos = abs + 2
	}
	return offs
}

func detectDirAlignMinSec(r io.ReaderAt, fileSize int64, dirBuf []byte, minDataSec int64) int {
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
			if l > 0x4000 || (p&0xC0) != 0 || int64(p>>8) < minDataSec {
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

// PlanAllDataPatch computes read-only ALLDATA.KWI Level 0 patch targets for compiled OSM parcels in one pass.
func PlanAllDataPatch(r io.ReaderAt, fileSize int64, compiled []*CompiledParcel) ([]PatchPlanEntry, error) {
	targets := make([][2]float64, len(compiled))
	for i, cp := range compiled {
		targets[i] = [2]float64{cp.OriginLat, cp.OriginLon}
	}
	slots, errs := locateLevel0SlotsBatch(r, fileSize, Level0DirStartSec, Level0DirSectors, targets)

	entries := make([]PatchPlanEntry, len(compiled))
	for i, cp := range compiled {
		if errs[i] != nil || slots[i] == nil {
			msg := "not found"
			if errs[i] != nil {
				msg = errs[i].Error()
			}
			entries[i] = PatchPlanEntry{
				CellLat:       cp.Cell.LatCell,
				CellLon:       cp.Cell.LonCell,
				OriginLat:     cp.OriginLat,
				OriginLon:     cp.OriginLon,
				NewByteSize:   len(cp.Data),
				FoundExisting: false,
				Note:          msg,
			}
			continue
		}
		slot := slots[i]
			note := fmt.Sprintf("Replace L0 slot (%d dir ptrs, %d neighbor back-refs)", len(slot.AllDirOffsets), len(slot.NeighborRefs))
			if slot.IsSuperParcelSplit {
				note = fmt.Sprintf("Split L0 slot from %dx%d super-parcel (%d neighbor back-refs)", slot.SuperSpanLat, slot.SuperSpanLon, len(slot.NeighborRefs))
			}
			entries[i] = PatchPlanEntry{
				CellLat:       cp.Cell.LatCell,
				CellLon:       cp.Cell.LonCell,
				OriginLat:     slot.OriginLat,
				OriginLon:     slot.OriginLon,
				NewByteSize:   len(cp.Data),
				FoundExisting: true,
				DirByteOffset: slot.DirByteOffset,
				OldByteOffset: slot.OldByteOffset,
				OldByteLength: slot.OldByteLength,
				NeighborRefs:  len(slot.NeighborRefs),
				Note:          note,
			}
	}
	return entries, nil
}

// PatchAllDataFile safely appends replacement Level 0 parcels to an extracted ALLDATA.KWI copy and updates directory + neighbor links.
func PatchAllDataFile(alldataCopyPath string, patches []ParcelPatchInput) (*PatchReport, error) {
	return patchAllDataFileWithDir(alldataCopyPath, patches, Level0DirStartSec, Level0DirSectors)
}

func patchAllDataFileWithDir(alldataCopyPath string, patches []ParcelPatchInput, dirStartSec, dirSectors int) (*PatchReport, error) {
	if strings.HasSuffix(strings.ToLower(alldataCopyPath), ".iso") {
		return nil, fmt.Errorf("refusing to modify read-only .iso image directly; extract ALLDATA.KWI first")
	}
	f, err := os.OpenFile(alldataCopyPath, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	origSize := st.Size()
	curSize := origSize

	report := &PatchReport{
		TargetPath:   alldataCopyPath,
		OriginalSize: origSize,
	}

	for _, patch := range patches {
		if len(patch.Data) < 0xA0 {
			return nil, fmt.Errorf("replacement parcel too small (%d bytes)", len(patch.Data))
		}
		slot, err := locateLevel0SlotInRange(f, curSize, dirStartSec, dirSectors, patch.OriginLat, patch.OriginLon)
		if err != nil {
			return nil, fmt.Errorf("locate target slot (%.5f, %.5f): %w", patch.OriginLat, patch.OriginLon, err)
		}

		// Align append offset to 32-byte KIWI sub-block boundary.
		if rem := curSize % 32; rem != 0 {
			pad := make([]byte, 32-rem)
			if _, err := f.WriteAt(pad, curSize); err != nil {
				return nil, err
			}
			curSize += int64(len(pad))
		}

		// Pad replacement parcel bytes to 32-byte alignment and inherit 8-neighbor pointers if unset.
		newData := make([]byte, len(patch.Data))
		copy(newData, patch.Data)
		if rem := len(newData) % 32; rem != 0 {
			newData = append(newData, make([]byte, 32-rem)...)
		}
		if len(newData) >= 0xA0 {
			for i := 0; i < 8; i++ {
				off := 0x70 + i*6
				curAddr := binary.BigEndian.Uint32(newData[off : off+4])
				curLen := binary.BigEndian.Uint16(newData[off+4 : off+6])
				if (curAddr == 0xFFFFFFFF || curLen == 0) && slot.Neighbors[i].PackedAddr != 0xFFFFFFFF && slot.Neighbors[i].Len32 > 0 {
					binary.BigEndian.PutUint32(newData[off:off+4], slot.Neighbors[i].PackedAddr)
					binary.BigEndian.PutUint16(newData[off+4:off+6], slot.Neighbors[i].Len32)
				}
			}
		}

		newPtr, err := EncodePackedAddr(curSize, int64(len(newData)))
		if err != nil {
			return nil, err
		}
		if _, err := f.WriteAt(newData, curSize); err != nil {
			return nil, err
		}
		newOff := curSize
		curSize += int64(len(newData))

		var ptrBuf [6]byte
		binary.BigEndian.PutUint32(ptrBuf[0:4], newPtr.PackedAddr)
		binary.BigEndian.PutUint16(ptrBuf[4:6], newPtr.Len32)

		for _, dOff := range slot.AllDirOffsets {
			if _, err := f.WriteAt(ptrBuf[:], dOff); err != nil {
				return nil, err
			}
		}
		for _, nbRef := range slot.NeighborRefs {
			if _, err := f.WriteAt(ptrBuf[:], nbRef.PtrByteOffset); err != nil {
				return nil, err
			}
		}

		report.Patched = append(report.Patched, PatchedParcelResult{
			OriginLat:         slot.OriginLat,
			OriginLon:         slot.OriginLon,
			NewByteOffset:     newOff,
			NewByteLength:     int64(len(newData)),
			NewPtr:            newPtr,
			UpdatedDirOffsets: slot.AllDirOffsets,
			UpdatedBackRefCnt: len(slot.NeighborRefs),
		})
	}

	report.NewSize = curSize
	return report, nil
}

// VerifyPatchedAllData validates a patched ALLDATA.KWI file: directory resolution, parcel parsing, neighbor back-links, and optional 3x3 render.
func VerifyPatchedAllData(r io.ReaderAt, fileSize int64, patched []PatchedParcelResult, verifyRenderBase string) (neighborChecked int, stitchedCount int, err error) {
	return verifyPatchedAllDataWithDir(r, fileSize, patched, Level0DirStartSec, Level0DirSectors, verifyRenderBase)
}

func verifyPatchedAllDataWithDir(
	r io.ReaderAt,
	fileSize int64,
	patched []PatchedParcelResult,
	dirStartSec, dirSectors int,
	verifyRenderBase string,
) (neighborChecked int, stitchedCount int, err error) {
	var seeds []*KiwiParcel
	for _, pr := range patched {
		slot, err := locateLevel0SlotInRange(r, fileSize, dirStartSec, dirSectors, pr.OriginLat, pr.OriginLon)
		if err != nil {
			return 0, 0, fmt.Errorf("verify dir lookup at (%.5f, %.5f): %w", pr.OriginLat, pr.OriginLon, err)
		}
		if slot.OldPtr != pr.NewPtr {
			return 0, 0, fmt.Errorf("dir lookup returned old ptr 0x%08X/%d, want new 0x%08X/%d",
				slot.OldPtr.PackedAddr, slot.OldPtr.Len32, pr.NewPtr.PackedAddr, pr.NewPtr.Len32)
		}
		parsed, err := ParseParcel(r, pr.NewPtr.PackedAddr, pr.NewPtr.Len32)
		if err != nil {
			return 0, 0, fmt.Errorf("parse patched parcel at 0x%X: %w", pr.NewByteOffset, err)
		}
		seeds = append(seeds, parsed)

		backRefsFound := 0
		seenNB := make(map[uint32]bool)
		for _, nb := range parsed.Neighbors {
			if nb.PackedAddr == 0xFFFFFFFF || nb.Len32 == 0 || seenNB[nb.PackedAddr] {
				continue
			}
			seenNB[nb.PackedAddr] = true
			np, err := ParseParcel(r, nb.PackedAddr, nb.Len32)
			if err != nil {
				return 0, 0, fmt.Errorf("parse inherited neighbor 0x%08X: %w", nb.PackedAddr, err)
			}
			neighborChecked++
			nbSpanLat, nbSpanLon := parseParcelCellSpan(np.RawHeader)
			if nbSpanLat > 1 || nbSpanLon > 1 {
				continue // untouched multi-cell super-parcel keeps its own boundary pointers
			}
			for _, back := range np.Neighbors {
				if back == pr.NewPtr {
					backRefsFound++
				}
			}
		}
		if pr.UpdatedBackRefCnt > 0 && backRefsFound < pr.UpdatedBackRefCnt {
			return 0, 0, fmt.Errorf("expected at least %d verified neighbor back-refs to 0x%08X, found %d",
				pr.UpdatedBackRefCnt, pr.NewPtr.PackedAddr, backRefsFound)
		}
	}

	if verifyRenderBase != "" && len(seeds) > 0 {
		centerLat := seeds[0].Lat + Level0DLat/2.0
		centerLon := seeds[0].Lon + Level0DLon/2.0
		stitched := ExpandNeighborsBFS(r, seeds, centerLat, centerLon, 0.055, 16)
		stitchedCount = len(stitched)
		if _, err := RenderMap(stitched, 1200, 1000, verifyRenderBase+".png", verifyRenderBase+".svg"); err != nil {
			return neighborChecked, stitchedCount, fmt.Errorf("render verified 3x3 map: %w", err)
		}
	}
	return neighborChecked, stitchedCount, nil
}

