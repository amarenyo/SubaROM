package main

import (
	"encoding/binary"
	"fmt"
)

// BackgroundFrame holds all parsed slots, groups, and polygon/polyline features from KIWI Frame 1 (BDF).
type BackgroundFrame struct {
	HdrWords   uint16
	HdrExtra   []byte
	Slots      []BDFSlot
	Features   []BDFFeature
	Trailing   []byte
}

// BDFSlot represents one of the 32 feature-layer slots inside a Background Data Frame.
type BDFSlot struct {
	Index     int
	OffWords  uint16
	SizeWords uint16
	Groups    []BDFGroup
	TailBytes []byte
}

// BDFGroup represents a typed geometry group inside a BDF slot.
type BDFGroup struct {
	DataOffWords  uint16
	FlagsAndCount uint16
	IsPolygon     bool
	IsPolyline    bool
	Features      []BDFFeature
}

// BDFFeature represents a single decoded background polygon or polyline (water, forest, park, railway, urban area).
type BDFFeature struct {
	Slot         int
	IsPolygon    bool
	IsPolyline   bool
	RecWords     uint16
	PtFlags      uint16
	FeatureCode  uint16
	SubHeader    uint16
	Shift        int
	HasCountryID bool
	CountryID    uint16
	StartX       int
	StartY       int
	Deltas       [][2]int8
	Points       []RoadPoint
	ExtraTail    []byte
}

// Category returns the human-readable map layer category for a BDF feature code.
func (f BDFFeature) Category() string {
	switch f.FeatureCode {
	case 0x0121, 0x0122, 0x0123:
		return "water"
	case 0x0141:
		return "forest"
	case 0x0522, 0x0480, 0x0464:
		return "park"
	case 0x0242:
		return "railway"
	case 0x0131:
		return "urban"
	default:
		return fmt.Sprintf("unknown_0x%04X", f.FeatureCode)
	}
}

// ParseBackgroundFrame decodes KIWI Frame 1 (Background Data Frame).
func ParseBackgroundFrame(frame []byte) (*BackgroundFrame, error) {
	if len(frame) < 6 {
		return nil, fmt.Errorf("background frame too small (%d bytes)", len(frame))
	}
	hdrWords := binary.BigEndian.Uint16(frame[0:2])
	hdrBytes := int(hdrWords) * 2
	if hdrBytes < 6 || hdrBytes > len(frame) {
		return nil, fmt.Errorf("invalid background frame header size %d", hdrBytes)
	}

	numSlots := (hdrBytes - 2) / 4
	slotTableEnd := 2 + numSlots*4
	var hdrExtra []byte
	if slotTableEnd < hdrBytes {
		hdrExtra = append([]byte(nil), frame[slotTableEnd:hdrBytes]...)
	}

	bf := &BackgroundFrame{
		HdrWords: hdrWords,
		HdrExtra: hdrExtra,
		Slots:    make([]BDFSlot, numSlots),
	}

	maxEnd := hdrBytes
	for s := 0; s < numSlots; s++ {
		p := 2 + s*4
		offW := binary.BigEndian.Uint16(frame[p : p+2])
		sizeW := binary.BigEndian.Uint16(frame[p+2 : p+4])
		slot := BDFSlot{
			Index:     s,
			OffWords:  offW,
			SizeWords: sizeW,
		}
		if offW == 0xFFFF || sizeW == 0 {
			bf.Slots[s] = slot
			continue
		}

		start := int(offW) * 2
		end := start + int(sizeW)*2
		if start < hdrBytes || end > len(frame) {
			return nil, fmt.Errorf("BDF slot %d out of bounds [%d..%d] (frame=%d)", s, start, end, len(frame))
		}
		if end > maxEnd {
			maxEnd = end
		}

		sb := frame[start:end]
		if len(sb) < 2 {
			return nil, fmt.Errorf("BDF slot %d truncated", s)
		}
		grpCount := int(binary.BigEndian.Uint16(sb[0:2]))
		grpHdrEnd := 2 + grpCount*4
		if grpHdrEnd > len(sb) {
			return nil, fmt.Errorf("BDF slot %d group table overflows (%d > %d)", s, grpHdrEnd, len(sb))
		}

		slot.Groups = make([]BDFGroup, grpCount)
		slotMaxPos := grpHdrEnd
		for g := 0; g < grpCount; g++ {
			gp := 2 + g*4
			dataOffW := binary.BigEndian.Uint16(sb[gp : gp+2])
			flagsAndCount := binary.BigEndian.Uint16(sb[gp+2 : gp+4])
			isPoly := (flagsAndCount & 0x8000) != 0
			isLine := (flagsAndCount & 0x4000) != 0
			recCount := int(flagsAndCount & 0x0FFF)

			pos := int(dataOffW) * 2
			if pos < grpHdrEnd || pos > len(sb) {
				return nil, fmt.Errorf("BDF slot %d group %d start %d out of bounds", s, g, pos)
			}

			grp := BDFGroup{
				DataOffWords:  dataOffW,
				FlagsAndCount: flagsAndCount,
				IsPolygon:     isPoly,
				IsPolyline:    isLine,
				Features:      make([]BDFFeature, 0, recCount),
			}

			for ri := 0; ri < recCount; ri++ {
				if pos+12 > len(sb) {
					return nil, fmt.Errorf("BDF slot %d group %d record %d truncated at %d", s, g, ri, pos)
				}
				recWords := binary.BigEndian.Uint16(sb[pos : pos+2])
				recBytes := int(recWords) * 2
				if recWords < 6 || pos+recBytes > len(sb) {
					return nil, fmt.Errorf("BDF slot %d group %d record %d invalid len %d", s, g, ri, recWords)
				}
				rec := sb[pos : pos+recBytes]
				ptWord := binary.BigEndian.Uint16(rec[2:4])
				ptFlags := ptWord & 0xF000
				deltaCount := int(ptWord & 0x0FFF)
				featCode := binary.BigEndian.Uint16(rec[4:6])
				subHdr := binary.BigEndian.Uint16(rec[6:8])
				startX := int(binary.BigEndian.Uint16(rec[8:10]))
				startY := int(binary.BigEndian.Uint16(rec[10:12]))

				isStd := (ptWord & 0xE000) != 0
				shift := 0
				if !isStd {
					shift = int(subHdr & 0xFF)
				}

				deltaEnd := 12 + deltaCount*2
				if deltaEnd > len(rec) {
					return nil, fmt.Errorf("BDF slot %d group %d record %d deltas exceed record (%d > %d)", s, g, ri, deltaEnd, len(rec))
				}

				deltas := make([][2]int8, deltaCount)
				pts := make([]RoadPoint, 0, deltaCount+1)
				pts = append(pts, RoadPoint{X: startX, Y: startY})
				curX, curY := startX, startY
				for d := 0; d < deltaCount; d++ {
					dx := int8(rec[12+d*2])
					dy := int8(rec[12+d*2+1])
					deltas[d] = [2]int8{dx, dy}
					curX += int(dx) << shift
					curY += int(dy) << shift
					pts = append(pts, RoadPoint{X: curX, Y: curY})
				}

				consumed := deltaEnd
				var hasCountry bool
				var countryID uint16
				if !isStd && consumed+2 <= len(rec) {
					hasCountry = true
					countryID = binary.BigEndian.Uint16(rec[consumed : consumed+2])
					consumed += 2
				}
				var extraTail []byte
				if consumed < len(rec) {
					extraTail = append([]byte(nil), rec[consumed:]...)
				}

				feat := BDFFeature{
					Slot:         s,
					IsPolygon:    isPoly,
					IsPolyline:   isLine,
					RecWords:     recWords,
					PtFlags:      ptFlags,
					FeatureCode:  featCode,
					SubHeader:    subHdr,
					Shift:        shift,
					HasCountryID: hasCountry,
					CountryID:    countryID,
					StartX:       startX,
					StartY:       startY,
					Deltas:       deltas,
					Points:       pts,
					ExtraTail:    extraTail,
				}
				grp.Features = append(grp.Features, feat)
				bf.Features = append(bf.Features, feat)
				pos += recBytes
			}

			if pos > slotMaxPos {
				slotMaxPos = pos
			}
			slot.Groups[g] = grp
		}

		if slotMaxPos < len(sb) {
			slot.TailBytes = append([]byte(nil), sb[slotMaxPos:]...)
		}
		bf.Slots[s] = slot
	}

	if maxEnd < len(frame) {
		bf.Trailing = append([]byte(nil), frame[maxEnd:]...)
	}
	return bf, nil
}
