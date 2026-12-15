package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// NameFrame holds all parsed slots and records from KIWI Frame 2 (NDF).
type NameFrame struct {
	HdrWords     uint16
	HdrExtra     []byte
	Slots        []NDFSlot
	ByWordOffset map[uint16]*NDFRecord
	Trailing     []byte
}

// NDFSlot represents one of the 16 label slots inside a Name Data Frame.
type NDFSlot struct {
	Index    int
	OffWords uint16
	RecCount uint16
	Records  []*NDFRecord
}

// NDFRecord holds one decoded NDF string/shield/area entry plus its raw payload for bit-exact encoding.
type NDFRecord struct {
	Slot       int
	WordOffset uint16
	RecWords   uint16
	HasCoord   bool
	X          int
	Y          int
	ShieldCode string
	Text       string
	Kind       string // "street", "municipality", "shield", "area", "other"
	Meta10     [10]byte
	StrWords   uint16
	RawBody    []byte // rec[2:] preserved for exact round-trip
}

// ParseNameFrame decodes KIWI Frame 2 (Name Data Frame).
func ParseNameFrame(frame []byte) (*NameFrame, error) {
	if len(frame) < 6 {
		return nil, fmt.Errorf("name frame too small (%d bytes)", len(frame))
	}
	hdrWords := binary.BigEndian.Uint16(frame[0:2])
	hdrBytes := int(hdrWords) * 2
	if hdrBytes < 6 || hdrBytes > len(frame) {
		return nil, fmt.Errorf("invalid name frame header size %d", hdrBytes)
	}

	numSlots := (hdrBytes - 2) / 4
	slotTableEnd := 2 + numSlots*4
	var hdrExtra []byte
	if slotTableEnd < hdrBytes {
		hdrExtra = append([]byte(nil), frame[slotTableEnd:hdrBytes]...)
	}

	nf := &NameFrame{
		HdrWords:     hdrWords,
		HdrExtra:     hdrExtra,
		Slots:        make([]NDFSlot, numSlots),
		ByWordOffset: make(map[uint16]*NDFRecord),
	}

	maxEnd := hdrBytes
	for s := 0; s < numSlots; s++ {
		p := 2 + s*4
		offW := binary.BigEndian.Uint16(frame[p : p+2])
		recCount := binary.BigEndian.Uint16(frame[p+2 : p+4])
		slot := NDFSlot{
			Index:    s,
			OffWords: offW,
			RecCount: recCount,
		}
		if offW == 0xFFFF || recCount == 0 {
			nf.Slots[s] = slot
			continue
		}

		pos := int(offW) * 2
		if pos < hdrBytes || pos >= len(frame) {
			return nil, fmt.Errorf("NDF slot %d start %d out of bounds", s, pos)
		}

		slot.Records = make([]*NDFRecord, 0, recCount)
		for i := 0; i < int(recCount); i++ {
			if pos+2 > len(frame) {
				return nil, fmt.Errorf("NDF slot %d rec %d truncated", s, i)
			}
			rw := binary.BigEndian.Uint16(frame[pos : pos+2])
			recBytes := int(rw) * 2
			if rw < 2 || pos+recBytes > len(frame) {
				return nil, fmt.Errorf("NDF slot %d rec %d invalid length %d at 0x%X", s, i, rw, pos)
			}
			rec := frame[pos : pos+recBytes]
			nr := decodeNDFRecord(s, uint16(pos/2), rw, rec)
			slot.Records = append(slot.Records, nr)
			nf.ByWordOffset[nr.WordOffset] = nr
			pos += recBytes
		}
		if pos > maxEnd {
			maxEnd = pos
		}
		nf.Slots[s] = slot
	}

	if maxEnd < len(frame) {
		nf.Trailing = append([]byte(nil), frame[maxEnd:]...)
	}
	return nf, nil
}

func decodeNDFRecord(slot int, wordOff, rw uint16, rec []byte) *NDFRecord {
	nr := &NDFRecord{
		Slot:       slot,
		WordOffset: wordOff,
		RecWords:   rw,
		Kind:       "other",
		RawBody:    append([]byte(nil), rec[2:]...),
	}

	switch slot {
	case 13:
		if len(rec) >= 14 {
			copy(nr.Meta10[:], rec[2:12])
			nr.StrWords = binary.BigEndian.Uint16(rec[12:14])
			strEnd := 14 + int(nr.StrWords)*2
			if strEnd > len(rec) {
				strEnd = len(rec)
			}
			raw := latin1ToUTF8Clean(rec[14:strEnd])
			switch {
			case strings.HasPrefix(raw, "1="):
				nr.Kind = "street"
				nr.Text = strings.TrimPrefix(raw, "1=")
			case strings.HasPrefix(raw, "A="):
				nr.Kind = "municipality"
				nr.Text = strings.TrimPrefix(raw, "A=")
			default:
				nr.Text = raw
			}
		}
	case 10:
		nr.Kind = "shield"
		if len(rec) >= 14 {
			nr.HasCoord = true
			nr.X = int(binary.BigEndian.Uint16(rec[8:10]))
			nr.Y = int(binary.BigEndian.Uint16(rec[10:12]))
			scLen := int(binary.BigEndian.Uint16(rec[12:14]))
			if scLen > 0 && 14+scLen <= len(rec) {
				nr.ShieldCode = latin1ToUTF8Clean(rec[14 : 14+scLen])
				rem := latin1ToUTF8Clean(rec[14+scLen:])
				nr.Text = strings.TrimLeft(rem, "\t ")
			} else {
				nr.Text = latin1ToUTF8Clean(rec[14:])
			}
		}
	case 7:
		nr.Kind = "area"
		if len(rec) >= 12 {
			nr.HasCoord = true
			nr.X = int(binary.BigEndian.Uint16(rec[8:10]))
			nr.Y = int(binary.BigEndian.Uint16(rec[10:12]))
		}
		if len(rec) >= 16 {
			sw := int(binary.BigEndian.Uint16(rec[14:16]))
			strEnd := 16 + sw*2
			if sw > 0 && strEnd <= len(rec) {
				nr.StrWords = uint16(sw)
				nr.Text = latin1ToUTF8Clean(rec[16:strEnd])
			}
		}
	default:
		if len(rec) > 4 {
			if toks := extractPrintableTokens(rec[2:], 3, 4); len(toks) > 0 {
				nr.Text = strings.Join(toks, " ")
			}
		}
	}

	return nr
}

func latin1ToUTF8Clean(b []byte) string {
	b = bytes.TrimRight(b, "\x00 ")
	if idx := bytes.IndexByte(b, 0); idx >= 0 {
		b = b[:idx]
	}
	var sb strings.Builder
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return strings.TrimSpace(sb.String())
}
