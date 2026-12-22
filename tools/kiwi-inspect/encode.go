package main

import (
	"encoding/binary"
	"fmt"
	"sort"
)

// SyntheticRoad describes an OSM-style road segment to encode into a KIWI parcel.
type SyntheticRoad struct {
	LayerSlot      int
	Attr           uint16
	StreetName     string
	Municipality   string
	Points         []RoadPoint
	GlobalLinkID   uint32
	RoadClassFlags uint16
	LengthMeters   uint16
}

// SyntheticPolygon describes an OSM-style background area or linear feature for Frame 1 (BDF).
type SyntheticPolygon struct {
	Slot        int
	IsPolygon   bool
	FeatureCode uint16
	SubHeader   uint16
	PtFlags     uint16
	CountryID   uint16
	HasCountry  bool
	Points      []RoadPoint
}

// SyntheticLabel describes a shield or area label for Frame 2 (NDF).
type SyntheticLabel struct {
	Slot       int // 10 for highway shield, 7 for area label
	X          int
	Y          int
	ShieldCode string
	Text       string
}

// EncodeRoadFrame serializes a decoded RoadFrame back into Frame 0 bytes.
func EncodeRoadFrame(rf *RoadFrame) ([]byte, error) {
	if rf == nil {
		return nil, fmt.Errorf("nil RoadFrame")
	}
	hdrWords := rf.HdrWords
	if hdrWords == 0 {
		hdrWords = 0x0030
	}
	hdrBytes := int(hdrWords) * 2
	numSlots := len(rf.Slots)
	if numSlots == 0 {
		numSlots = (hdrBytes - 8) / 4
	}
	if 8+numSlots*4 > hdrBytes {
		return nil, fmt.Errorf("road frame header %d bytes too small for %d slots", hdrBytes, numSlots)
	}

	out := make([]byte, hdrBytes)
	binary.BigEndian.PutUint16(out[0:2], hdrWords)
	copy(out[2:8], rf.HdrMeta[:])
	for s := 0; s < numSlots; s++ {
		p := 8 + s*4
		binary.BigEndian.PutUint16(out[p:p+2], 0xFFFF)
		binary.BigEndian.PutUint16(out[p+2:p+4], 0)
	}
	if len(rf.HdrExtra) > 0 {
		copy(out[8+numSlots*4:], rf.HdrExtra)
	}

	active := make([]RoadLayerSlot, 0, len(rf.Slots))
	for _, sl := range rf.Slots {
		if sl.IsExt {
			if len(sl.RawExt) > 0 {
				active = append(active, sl)
			}
		} else if len(sl.Roads)+len(sl.Opaque) > 0 {
			active = append(active, sl)
		}
	}
	sort.Slice(active, func(i, j int) bool {
		oi, oj := active[i].OffWords, active[j].OffWords
		if oi == 0 && oj != 0 {
			return false
		}
		if oj == 0 && oi != 0 {
			return true
		}
		if oi != oj {
			return oi < oj
		}
		return active[i].Index < active[j].Index
	})

	for _, sl := range active {
		if len(out)/2 > 0xFFFF {
			return nil, fmt.Errorf("road frame size exceeds 16-bit word limit (%d bytes)", len(out))
		}
		offW := uint16(len(out) / 2)
		var recCount uint16
		if sl.IsExt {
			out = append(out, sl.RawExt...)
			recCount = sl.RecCount
		} else {
			count := len(sl.Roads) + len(sl.Opaque)
			if count > 65535 {
				return nil, fmt.Errorf("too many road records")
			}
			recCount = uint16(count)
			j := 0
			for i := 0; i < count; i++ {
				if raw, ok := sl.Opaque[i]; ok {
					out = append(out, raw...)
					continue
				}
				if j >= len(sl.Roads) {
					return nil, fmt.Errorf("invalid opaque road ordinal")
				}
				recBytes, err := encodeRoadRecord(sl.Roads[j])
				j++
				if err != nil {
					return nil, err
				}
				out = append(out, recBytes...)
			}
		}
		p := 8 + sl.Index*4
		binary.BigEndian.PutUint16(out[p:p+2], offW)
		binary.BigEndian.PutUint16(out[p+2:p+4], recCount)
	}

	if len(rf.Trailing) > 0 {
		out = append(out, rf.Trailing...)
	}
	return out, nil
}

func encodeRoadRecord(rd RoadPolyline) ([]byte, error) {
	if len(rd.Nodes) == 0 {
		return nil, fmt.Errorf("road record has zero nodes")
	}

	var nodeBytes []byte
	for _, nd := range rd.Nodes {
		rawShapeW := (nd.ShapeFlags & 0xFC00) | uint16(len(nd.Deltas)&0x03FF)
		var nh [6]byte
		binary.BigEndian.PutUint16(nh[0:2], rawShapeW)
		binary.BigEndian.PutUint16(nh[2:4], nd.X)
		binary.BigEndian.PutUint16(nh[4:6], nd.Y)
		nodeBytes = append(nodeBytes, nh[:]...)
		for _, d := range nd.Deltas {
			nodeBytes = append(nodeBytes, byte(d[0]), byte(d[1]))
		}
	}

	nodeSecWords := uint16(len(nodeBytes) / 2)
	// Some records count additional words beyond the decoded node list.
	if rd.RecWords != 0 && rd.NodeSecWords > nodeSecWords && int(rd.NodeSecWords)*2 <= len(nodeBytes)+len(rd.ConnTrailer) {
		nodeSecWords = rd.NodeSecWords
	}
	nameSubWords := uint16(len(rd.NameSub) / 2)
	postSubWords := uint16(len(rd.PostSub) / 2)
	if rd.OpaqueSubheader {
		if len(rd.PostSub)+len(rd.NameSub) > 0 {
			return nil, fmt.Errorf("unsupported road subheader edit")
		}
		nameSubWords, postSubWords = rd.NameSubWords, rd.PostSubWords
	}

	bodyLen := 0x18 + len(nodeBytes) + len(rd.ConnTrailer) + len(rd.NameSub) + len(rd.PostSub)
	recWords := uint16((2 + bodyLen) / 2)

	var prefixLen int
	if rd.PrefixMarker >= 0xC000 {
		prefixLen = 2
	}
	out := make([]byte, prefixLen+2+bodyLen)
	pos := 0
	if prefixLen == 2 {
		binary.BigEndian.PutUint16(out[0:2], rd.PrefixMarker)
		pos = 2
	}
	binary.BigEndian.PutUint16(out[pos:pos+2], recWords)
	body := out[pos+2:]
	binary.BigEndian.PutUint16(body[0:2], rd.Attr)
	binary.BigEndian.PutUint16(body[2:4], (rd.NodeFlags&0xF000)|uint16(len(rd.Nodes)&0x0FFF))
	binary.BigEndian.PutUint16(body[4:6], nodeSecWords)
	copy(body[6:0x14], rd.Meta14[:])
	binary.BigEndian.PutUint16(body[0x14:0x16], nameSubWords)
	binary.BigEndian.PutUint16(body[0x16:0x18], postSubWords)

	bp := 0x18
	bp += copy(body[bp:], nodeBytes)
	bp += copy(body[bp:], rd.ConnTrailer)
	bp += copy(body[bp:], rd.NameSub)
	copy(body[bp:], rd.PostSub)
	return out, nil
}

// EncodeBackgroundFrame serializes a BackgroundFrame back into Frame 1 (BDF) bytes.
func EncodeBackgroundFrame(bf *BackgroundFrame) ([]byte, error) {
	if bf == nil {
		return nil, fmt.Errorf("nil BackgroundFrame")
	}
	hdrWords := bf.HdrWords
	if hdrWords == 0 {
		hdrWords = 0x0041
	}
	hdrBytes := int(hdrWords) * 2
	numSlots := len(bf.Slots)
	if numSlots == 0 {
		numSlots = (hdrBytes - 2) / 4
	}
	if 2+numSlots*4 > hdrBytes {
		return nil, fmt.Errorf("BDF header %d bytes too small for %d slots", hdrBytes, numSlots)
	}

	out := make([]byte, hdrBytes)
	binary.BigEndian.PutUint16(out[0:2], hdrWords)
	for s := 0; s < numSlots; s++ {
		p := 2 + s*4
		binary.BigEndian.PutUint16(out[p:p+2], 0xFFFF)
		binary.BigEndian.PutUint16(out[p+2:p+4], 0)
	}
	if len(bf.HdrExtra) > 0 {
		copy(out[2+numSlots*4:], bf.HdrExtra)
	}

	active := make([]BDFSlot, 0, len(bf.Slots))
	for _, sl := range bf.Slots {
		if len(sl.Groups) > 0 {
			active = append(active, sl)
		}
	}
	sort.Slice(active, func(i, j int) bool {
		oi, oj := active[i].OffWords, active[j].OffWords
		if oi == 0 && oj != 0 {
			return false
		}
		if oj == 0 && oi != 0 {
			return true
		}
		if oi != oj {
			return oi < oj
		}
		return active[i].Index < active[j].Index
	})

	for _, sl := range active {
		slotStart := len(out)
		if slotStart/2 > 0xFFFF {
			return nil, fmt.Errorf("BDF frame size exceeds 16-bit word limit (%d bytes)", slotStart)
		}
		offW := uint16(slotStart / 2)
		grpHdrLen := 2 + len(sl.Groups)*4
		out = append(out, make([]byte, grpHdrLen)...)
		binary.BigEndian.PutUint16(out[slotStart:slotStart+2], uint16(len(sl.Groups)))

		for gi, grp := range sl.Groups {
			dataOffW := uint16((len(out) - slotStart) / 2)
			flags := grp.FlagsAndCount & 0xF000
			if flags == 0 {
				if grp.IsPolygon {
					flags |= 0x8000
				}
				if grp.IsPolyline {
					flags |= 0x4000
				}
			}
			flagsAndCount := flags | uint16(len(grp.Features)&0x0FFF)
			gp := slotStart + 2 + gi*4
			binary.BigEndian.PutUint16(out[gp:gp+2], dataOffW)
			binary.BigEndian.PutUint16(out[gp+2:gp+4], flagsAndCount)

			for _, feat := range grp.Features {
				recBytes := encodeBDFFeature(feat)
				out = append(out, recBytes...)
			}
		}

		if len(sl.TailBytes) > 0 {
			out = append(out, sl.TailBytes...)
		}
		sizeW := uint16((len(out) - slotStart) / 2)
		p := 2 + sl.Index*4
		binary.BigEndian.PutUint16(out[p:p+2], offW)
		binary.BigEndian.PutUint16(out[p+2:p+4], sizeW)
	}

	if len(bf.Trailing) > 0 {
		out = append(out, bf.Trailing...)
	}
	return out, nil
}

func encodeBDFFeature(feat BDFFeature) []byte {
	bodyLen := 10 + len(feat.Deltas)*2
	if feat.HasCountryID {
		bodyLen += 2
	}
	bodyLen += len(feat.ExtraTail)
	recWords := uint16((2 + bodyLen) / 2)

	out := make([]byte, 2+bodyLen)
	binary.BigEndian.PutUint16(out[0:2], recWords)
	binary.BigEndian.PutUint16(out[2:4], (feat.PtFlags&0xF000)|uint16(len(feat.Deltas)&0x0FFF))
	binary.BigEndian.PutUint16(out[4:6], feat.FeatureCode)
	binary.BigEndian.PutUint16(out[6:8], feat.SubHeader)
	binary.BigEndian.PutUint16(out[8:10], uint16(feat.StartX))
	binary.BigEndian.PutUint16(out[10:12], uint16(feat.StartY))
	pos := 12
	for _, d := range feat.Deltas {
		out[pos] = byte(d[0])
		out[pos+1] = byte(d[1])
		pos += 2
	}
	if feat.HasCountryID {
		binary.BigEndian.PutUint16(out[pos:pos+2], feat.CountryID)
		pos += 2
	}
	if len(feat.ExtraTail) > 0 {
		copy(out[pos:], feat.ExtraTail)
	}
	return out
}

// EncodeNameFrame serializes a NameFrame back into Frame 2 (NDF) bytes.
func EncodeNameFrame(nf *NameFrame) ([]byte, error) {
	if nf == nil {
		return nil, fmt.Errorf("nil NameFrame")
	}
	hdrWords := nf.HdrWords
	if hdrWords == 0 {
		hdrWords = 0x0021
	}
	hdrBytes := int(hdrWords) * 2
	numSlots := len(nf.Slots)
	if numSlots == 0 {
		numSlots = (hdrBytes - 2) / 4
	}
	if 2+numSlots*4 > hdrBytes {
		return nil, fmt.Errorf("NDF header %d bytes too small for %d slots", hdrBytes, numSlots)
	}

	out := make([]byte, hdrBytes)
	binary.BigEndian.PutUint16(out[0:2], hdrWords)
	for s := 0; s < numSlots; s++ {
		p := 2 + s*4
		binary.BigEndian.PutUint16(out[p:p+2], 0xFFFF)
		binary.BigEndian.PutUint16(out[p+2:p+4], 0)
	}
	if len(nf.HdrExtra) > 0 {
		copy(out[2+numSlots*4:], nf.HdrExtra)
	}

	active := make([]NDFSlot, 0, len(nf.Slots))
	for _, sl := range nf.Slots {
		if len(sl.Records) > 0 {
			active = append(active, sl)
		}
	}
	sort.Slice(active, func(i, j int) bool {
		oi, oj := active[i].OffWords, active[j].OffWords
		if oi == 0 && oj != 0 {
			return false
		}
		if oj == 0 && oi != 0 {
			return true
		}
		if oi != oj {
			return oi < oj
		}
		return active[i].Index < active[j].Index
	})

	for _, sl := range active {
		if len(out)/2 > 0xFFFF {
			return nil, fmt.Errorf("NDF frame size exceeds 16-bit word limit (%d bytes)", len(out))
		}
		offW := uint16(len(out) / 2)
		for _, rec := range sl.Records {
			rec.WordOffset = uint16(len(out) / 2)
			var body []byte
			if len(rec.RawBody) > 0 {
				body = rec.RawBody
			} else {
				body = encodeStructuredNDFBody(sl.Index, rec)
			}
			recWords := uint16((2 + len(body)) / 2)
			var rwBuf [2]byte
			binary.BigEndian.PutUint16(rwBuf[:], recWords)
			out = append(out, rwBuf[:]...)
			out = append(out, body...)
		}
		p := 2 + sl.Index*4
		binary.BigEndian.PutUint16(out[p:p+2], offW)
		binary.BigEndian.PutUint16(out[p+2:p+4], uint16(len(sl.Records)))
	}

	if len(nf.Trailing) > 0 {
		out = append(out, nf.Trailing...)
	}
	return out, nil
}

func encodeStructuredNDFBody(slot int, rec *NDFRecord) []byte {
	switch slot {
	case 13:
		text := rec.Text
		switch rec.Kind {
		case "street":
			text = "1=" + text
		case "municipality":
			text = "A=" + text
		}
		raw := utf8ToLatin1(text)
		if len(raw) == 0 {
			raw = []byte{0, 0}
		} else if len(raw)%2 != 0 {
			raw = append(raw, 0)
		}
		strWords := uint16(len(raw) / 2)
		body := make([]byte, 12+len(raw))
		meta := rec.Meta10
		if meta == ([10]byte{}) {
			meta = [10]byte{0x04, 0x00, 0x00, 0x08, 0x02, 0x01, 0xFF, 0xFF, 0x00, 0x00}
		}
		copy(body[0:10], meta[:])
		binary.BigEndian.PutUint16(body[10:12], strWords)
		copy(body[12:], raw)
		return body

	case 10:
		sc := utf8ToLatin1(rec.ShieldCode)
		if len(sc) == 0 {
			sc = []byte("1011")
		}
		lbl := utf8ToLatin1(rec.Text)
		payload := make([]byte, 0, len(sc)+1+len(lbl)+1)
		payload = append(payload, sc...)
		payload = append(payload, '\t')
		payload = append(payload, lbl...)
		if len(payload)%2 != 0 {
			payload = append(payload, 0)
		}
		body := make([]byte, 12+len(payload))
		copy(body[0:6], []byte{0xE1, 0x20, 0x01, 0xFE, 0x00, 0x00})
		binary.BigEndian.PutUint16(body[6:8], uint16(rec.X))
		binary.BigEndian.PutUint16(body[8:10], uint16(rec.Y))
		binary.BigEndian.PutUint16(body[10:12], uint16(len(sc)))
		copy(body[12:], payload)
		return body

	case 7:
		raw := utf8ToLatin1(rec.Text)
		if len(raw)%2 != 0 {
			raw = append(raw, 0)
		}
		strWords := uint16(len(raw) / 2)
		body := make([]byte, 14+len(raw))
		copy(body[0:6], []byte{0xE6, 0x20, 0x01, 0x41, 0x00, 0x00})
		binary.BigEndian.PutUint16(body[6:8], uint16(rec.X))
		binary.BigEndian.PutUint16(body[8:10], uint16(rec.Y))
		binary.BigEndian.PutUint16(body[10:12], 0x8000)
		binary.BigEndian.PutUint16(body[12:14], strWords)
		copy(body[14:], raw)
		return body

	default:
		if len(rec.RawBody) > 0 {
			return rec.RawBody
		}
		return []byte{0, 0}
	}
}

func utf8ToLatin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r <= 0xFF {
			out = append(out, byte(r))
		} else {
			out = append(out, '?')
		}
	}
	return out
}

// EncodeParcel serializes a full KiwiParcel (PDMF header + active frames + 32-byte alignment padding).
func EncodeParcel(p *KiwiParcel) ([]byte, error) {
	if p == nil {
		return nil, fmt.Errorf("nil KiwiParcel")
	}

	hdrWords := p.HdrWords
	if hdrWords == 0 {
		hdrWords = 0x0050
	}
	hdrBytes := int(hdrWords) * 2
	if len(p.RawHeader) >= 0x46 {
		hdrBytes = len(p.RawHeader)
		hdrWords = uint16(hdrBytes / 2)
	}

	hdr := make([]byte, hdrBytes)
	if len(p.RawHeader) == hdrBytes {
		copy(hdr, p.RawHeader)
	} else {
		binary.BigEndian.PutUint16(hdr[0:2], hdrWords)
		binary.BigEndian.PutUint32(hdr[2:6], EncodeKiwiCoord(p.Lat))
		binary.BigEndian.PutUint32(hdr[6:10], EncodeKiwiCoord(p.Lon))
		if hdrBytes >= 0x28 {
			hdr[0x0C] = 0xE0
			hdr[0x0D] = 0x00 // 1x1 single-cell scale/span flag
			hdr[0x0E] = 0x07 // CountryID = 7 (Switzerland)
			hdr[0x0F] = 0x00
			copy(hdr[0x10:0x1A], []byte{0x02, 0x00, 0x00, 0x64, 0x00, 0x3A, 0x00, 0x39, 0x00, 0x00})
			copy(hdr[0x22:0x28], []byte{0x00, 0x01, 0x08, 0x00, 0x02, 0x8A})
		}
		if hdrBytes >= 0xA0 {
			for i := 0; i < 8; i++ {
				nb := p.Neighbors[i]
				off := 0x70 + i*6
				if nb.PackedAddr == 0 && nb.Len32 == 0 {
					binary.BigEndian.PutUint32(hdr[off:off+4], 0xFFFFFFFF)
					binary.BigEndian.PutUint16(hdr[off+4:off+6], 0)
				} else {
					binary.BigEndian.PutUint32(hdr[off:off+4], nb.PackedAddr)
					binary.BigEndian.PutUint16(hdr[off+4:off+6], nb.Len32)
				}
			}
		}
	}

	var frameBytes [5][]byte
	if p.RoadFrame != nil {
		b, err := EncodeRoadFrame(p.RoadFrame)
		if err != nil {
			return nil, err
		}
		frameBytes[0] = b
	}
	if p.Background != nil {
		b, err := EncodeBackgroundFrame(p.Background)
		if err != nil {
			return nil, err
		}
		frameBytes[1] = b
	}
	if p.Names != nil {
		b, err := EncodeNameFrame(p.Names)
		if err != nil {
			return nil, err
		}
		frameBytes[2] = b
	}
	frameBytes[3] = p.ExtFrames[0]
	frameBytes[4] = p.ExtFrames[1]

	out := make([]byte, hdrBytes, hdrBytes+1024)
	for i := 0; i < 5; i++ {
		off := 0x28 + i*6
		if off+6 > len(hdr) {
			break
		}
		fb := frameBytes[i]
		if len(fb) == 0 {
			binary.BigEndian.PutUint32(hdr[off:off+4], 0xFFFFFFFF)
			binary.BigEndian.PutUint16(hdr[off+4:off+6], 0)
			continue
		}
		offWords := uint32(len(out) / 2)
		sizeWords := uint16(len(fb) / 2)
		binary.BigEndian.PutUint32(hdr[off:off+4], offWords)
		binary.BigEndian.PutUint16(hdr[off+4:off+6], sizeWords)
		out = append(out, fb...)
	}
	copy(out[:hdrBytes], hdr)

	if len(p.TailPadding) > 0 {
		out = append(out, p.TailPadding...)
	} else if rem := len(out) % 32; rem != 0 {
		out = append(out, make([]byte, 32-rem)...)
	}

	return out, nil
}

// BuildSyntheticParcel constructs a self-contained KIWI parcel from OSM-style geometry, linking roads to NDF names.
func BuildSyntheticParcel(lat, lon float64, roads []SyntheticRoad, polys []SyntheticPolygon, labels []SyntheticLabel) ([]byte, error) {
	return BuildSyntheticParcelWithNeighbors(lat, lon, [8]PackedParcelPtr{}, roads, polys, labels)
}

// BuildSyntheticParcelWithNeighbors constructs a self-contained KIWI parcel with explicit 8-neighbor pointers.
func BuildSyntheticParcelWithNeighbors(lat, lon float64, neighbors [8]PackedParcelPtr, roads []SyntheticRoad, polys []SyntheticPolygon, labels []SyntheticLabel) ([]byte, error) {
	// 1. Assemble Frame 2 (NDF) with shields (Slot 10), areas (Slot 7), and unique road/city names (Slot 13).
	nf := &NameFrame{
		HdrWords: 0x0021,
		Slots:    make([]NDFSlot, 16),
	}
	for i := range nf.Slots {
		nf.Slots[i] = NDFSlot{Index: i, OffWords: 0xFFFF}
	}
	for _, lb := range labels {
		switch lb.Slot {
		case 10:
			nf.Slots[10].Records = append(nf.Slots[10].Records, &NDFRecord{
				Slot:       10,
				HasCoord:   true,
				X:          lb.X,
				Y:          lb.Y,
				ShieldCode: lb.ShieldCode,
				Text:       lb.Text,
				Kind:       "shield",
			})
		case 7:
			nf.Slots[7].Records = append(nf.Slots[7].Records, &NDFRecord{
				Slot:     7,
				HasCoord: true,
				X:        lb.X,
				Y:        lb.Y,
				Text:     lb.Text,
				Kind:     "area",
			})
		}
	}

	streetIdx := make(map[string]*NDFRecord)
	muniIdx := make(map[string]*NDFRecord)
	for _, rd := range roads {
		if rd.StreetName != "" {
			if _, ok := streetIdx[rd.StreetName]; !ok {
				rec := &NDFRecord{
					Slot:   13,
					Text:   rd.StreetName,
					Kind:   "street",
					Meta10: [10]byte{0x04, 0x00, 0x00, 0x08, 0x02, 0x01, 0xFF, 0xFF, 0x00, 0x00},
				}
				streetIdx[rd.StreetName] = rec
				nf.Slots[13].Records = append(nf.Slots[13].Records, rec)
			}
		}
		if rd.Municipality != "" {
			if _, ok := muniIdx[rd.Municipality]; !ok {
				rec := &NDFRecord{
					Slot:   13,
					Text:   rd.Municipality,
					Kind:   "municipality",
					Meta10: [10]byte{0x04, 0x00, 0x00, 0x08, 0x02, 0x01, 0xFF, 0xFF, 0x00, 0x00},
				}
				muniIdx[rd.Municipality] = rec
				nf.Slots[13].Records = append(nf.Slots[13].Records, rec)
			}
		}
	}

	// Pre-encode NDF to assign exact WordOffsets to every NDFRecord.
	if _, err := EncodeNameFrame(nf); err != nil {
		return nil, fmt.Errorf("encode synthetic NDF: %w", err)
	}

	// 2. Assemble Frame 0 (RDF) using computed NDF WordOffsets in each road's NameSub.
	rf := &RoadFrame{
		HdrWords: 0x0030,
		HdrMeta:  [6]byte{0xFF, 0xFF, 0x10, 0x06, 0x08, 0x00},
		Slots:    make([]RoadLayerSlot, 22),
	}
	for i := range rf.Slots {
		rf.Slots[i] = RoadLayerSlot{Index: i, OffWords: 0xFFFF}
	}

	for _, sr := range roads {
		if len(sr.Points) < 2 {
			return nil, fmt.Errorf("synthetic road %q must have at least 2 points", sr.StreetName)
		}
		if sr.LayerSlot < 0 || sr.LayerSlot >= len(rf.Slots) {
			return nil, fmt.Errorf("invalid road layer slot %d", sr.LayerSlot)
		}
		nodes := encodePolylineToNodes(sr.Points)

		var nameRefs []uint16
		if sr.Municipality != "" {
			if rec, ok := muniIdx[sr.Municipality]; ok {
				nameRefs = append(nameRefs, rec.WordOffset)
			}
		}
		if sr.StreetName != "" {
			if rec, ok := streetIdx[sr.StreetName]; ok {
				nameRefs = append(nameRefs, rec.WordOffset)
			}
		}
		var nameSub []byte
		if len(nameRefs) > 0 {
			nameSubW := uint16(2 + len(nameRefs))
			nameSub = make([]byte, int(nameSubW)*2)
			binary.BigEndian.PutUint16(nameSub[0:2], nameSubW)
			binary.BigEndian.PutUint16(nameSub[2:4], 0xE000)
			for i, wo := range nameRefs {
				binary.BigEndian.PutUint16(nameSub[4+i*2:6+i*2], wo)
			}
		}

		attr := sr.Attr
		if attr == 0 {
			attr = 0x880D
		}
		var meta14 [14]byte
		var connTrailer []byte
		if sr.GlobalLinkID != 0 || sr.RoadClassFlags != 0 || sr.LengthMeters != 0 {
			binary.BigEndian.PutUint16(meta14[6:8], sr.RoadClassFlags)
			binary.BigEndian.PutUint32(meta14[8:12], sr.GlobalLinkID)
			if sr.LengthMeters > 0 {
				binary.BigEndian.PutUint16(meta14[0:2], 4)
				connTrailer = make([]byte, len(nodes)*8+8)
				ptrTbl := connTrailer[len(nodes)*8:]
				binary.BigEndian.PutUint16(ptrTbl[0:2], 0x0004)
				binary.BigEndian.PutUint16(ptrTbl[2:4], 0x028E)
				binary.BigEndian.PutUint16(ptrTbl[4:6], sr.LengthMeters)
			}
		}
		var prefix uint16
		if len(rf.Slots[sr.LayerSlot].Roads) == 0 {
			prefix = 0xE000
		}
		rf.Slots[sr.LayerSlot].Roads = append(rf.Slots[sr.LayerSlot].Roads, RoadPolyline{
			LayerSlot:    sr.LayerSlot,
			PrefixMarker: prefix,
			Attr:         attr,
			NodeCount:    len(nodes),
			Meta14:       meta14,
			Nodes:        nodes,
			ConnTrailer:  connTrailer,
			NameSubWords: uint16(len(nameSub) / 2),
			NameSub:      nameSub,
			Points:       sr.Points,
		})
	}

	// 3. Assemble Frame 1 (BDF) if any polygons/polylines are supplied.
	var bf *BackgroundFrame
	if len(polys) > 0 {
		bf = &BackgroundFrame{
			HdrWords: 0x0041,
			Slots:    make([]BDFSlot, 32),
		}
		for i := range bf.Slots {
			bf.Slots[i] = BDFSlot{Index: i, OffWords: 0xFFFF}
		}
		for _, sp := range polys {
			if len(sp.Points) == 0 {
				continue
			}
			if sp.Slot < 0 || sp.Slot >= len(bf.Slots) {
				return nil, fmt.Errorf("invalid BDF slot %d", sp.Slot)
			}
			shift := 0
			ptFlags := sp.PtFlags
			if ptFlags == 0 {
				ptFlags = 0xE000
			}
			if (ptFlags & 0xE000) == 0 {
				shift = int(sp.SubHeader & 0xFF)
			}
			deltas := make([][2]int8, 0, len(sp.Points)-1)
			curX, curY := sp.Points[0].X, sp.Points[0].Y
			for i := 1; i < len(sp.Points); i++ {
				dx := (sp.Points[i].X - curX) >> shift
				dy := (sp.Points[i].Y - curY) >> shift
				if dx < -128 || dx > 127 || dy < -128 || dy > 127 {
					return nil, fmt.Errorf("synthetic polygon delta (%d,%d) out of int8 range", dx, dy)
				}
				deltas = append(deltas, [2]int8{int8(dx), int8(dy)})
				curX += dx << shift
				curY += dy << shift
			}
			feat := BDFFeature{
				Slot:         sp.Slot,
				IsPolygon:    sp.IsPolygon,
				IsPolyline:   !sp.IsPolygon,
				PtFlags:      ptFlags,
				FeatureCode:  sp.FeatureCode,
				SubHeader:    sp.SubHeader,
				Shift:        shift,
				HasCountryID: sp.HasCountry,
				CountryID:    sp.CountryID,
				StartX:       sp.Points[0].X,
				StartY:       sp.Points[0].Y,
				Deltas:       deltas,
				Points:       sp.Points,
			}

			// Group features within the slot by geometry type (polygon vs polyline).
			sl := &bf.Slots[sp.Slot]
			var grpIdx = -1
			for gi, g := range sl.Groups {
				if g.IsPolygon == sp.IsPolygon {
					grpIdx = gi
					break
				}
			}
			if grpIdx < 0 {
				var flags uint16 = 0x4000
				if sp.IsPolygon {
					flags = 0x8000
				}
				sl.Groups = append(sl.Groups, BDFGroup{
					FlagsAndCount: flags,
					IsPolygon:     sp.IsPolygon,
					IsPolyline:    !sp.IsPolygon,
				})
				grpIdx = len(sl.Groups) - 1
			}
			sl.Groups[grpIdx].Features = append(sl.Groups[grpIdx].Features, feat)
		}
	}

	parcel := &KiwiParcel{
		HdrWords:   0x0050,
		Lat:        lat,
		Lon:        lon,
		Neighbors:  neighbors,
		RoadFrame:  rf,
		Background: bf,
		Names:      nf,
	}
	return EncodeParcel(parcel)
}

func encodePolylineToNodes(pts []RoadPoint) []RoadNode {
	var nodes []RoadNode
	n := len(pts)
	cur := RoadNode{
		X: uint16(pts[0].X),
		Y: uint16(pts[0].Y),
	}
	curX, curY := pts[0].X, pts[0].Y
	for i := 1; i < n-1; i++ {
		dx := pts[i].X - curX
		dy := pts[i].Y - curY
		if dx < -128 || dx > 127 || dy < -128 || dy > 127 || len(cur.Deltas) >= 1000 {
			nodes = append(nodes, cur)
			cur = RoadNode{
				X: uint16(pts[i].X),
				Y: uint16(pts[i].Y),
			}
			curX, curY = pts[i].X, pts[i].Y
			continue
		}
		cur.Deltas = append(cur.Deltas, [2]int8{int8(dx), int8(dy)})
		curX += dx
		curY += dy
	}
	nodes = append(nodes, cur)
	nodes = append(nodes, RoadNode{
		X: uint16(pts[n-1].X),
		Y: uint16(pts[n-1].Y),
	})
	return nodes
}
