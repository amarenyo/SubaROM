package main

import (
	"encoding/binary"
	"fmt"
)

// ProgramBlockOffsetList lists the 4 redundant 1024-byte Program Block headers inside fw.
var ProgramBlockOffsets = []int{0x800, 0xC00, 0x1000, 0x1400}

// FlashBlockEntry represents one flash erase/program block described inside a Program Block.
type FlashBlockEntry struct {
	Index           int
	FlashOffset     uint32
	FwOffset        int
	Size            uint32
	Flag            byte
	StoredChecksum  uint32
	ActualSum32BE   uint32
	MatchSum32BE    bool
	InRange         bool
	DescriptorBytes [4]byte
}

// ProgramBlock holds the parsed contents and checksum verification of one 1024-byte header block.
type ProgramBlock struct {
	Index          int
	FwOffset       int
	Title          string
	TargetRev      string
	BuildDate      string
	HeaderChecksum uint32
	Sum32BE        uint32
	NegSum32BE     uint32
	HeaderMatch    string
	Blocks         []FlashBlockEntry
}

// ParseProgramBlocks parses all 4 Program Block headers at fw+0x800..0x1400 and verifies checksums.
func ParseProgramBlocks(fw []byte) ([]ProgramBlock, error) {
	if len(fw) < 0x1800 {
		return nil, fmt.Errorf("firmware too small (%d bytes) for Program Blocks", len(fw))
	}

	out := make([]ProgramBlock, 0, len(ProgramBlockOffsets))
	for idx, off := range ProgramBlockOffsets {
		blk := fw[off : off+0x400]
		title := trimNullASCII(blk[0x00:0x10])
		targetRev := trimNullASCII(blk[0x10:0x20])
		buildDate := trimNullASCII(blk[0x20:0x28])
		hdrCsum := binary.BigEndian.Uint32(blk[0x3FC:0x400])

		var sum32BE uint32
		for p := 0; p < 0x3FC; p += 4 {
			sum32BE += binary.BigEndian.Uint32(blk[p : p+4])
		}
		negSum := -sum32BE
		hdrMatch := "NONE"
		switch hdrCsum {
		case sum32BE:
			hdrMatch = "sum32BE"
		case negSum:
			hdrMatch = "negSum32BE"
		case ^sum32BE:
			hdrMatch = "invSum32BE"
		}

		// Flash payload begins at fw+0x2000; block offsets accumulate from blkSize (+0x310).
		// Note: +0x1D0 holds 31 flash addresses (0x00150000..0x01556000) followed by sentinel 0x80000000,
		// while +0x310 holds all 32 block sizes (b=0..31).
		flashBase := binary.BigEndian.Uint32(blk[0x1D0:0x1D4])
		entries := make([]FlashBlockEntry, 0, 32)
		cumOff := 0x2000
		for b := 0; b < 32; b++ {
			flashOff := binary.BigEndian.Uint32(blk[0x1D0+b*4 : 0x1D0+b*4+4])
			blkSize := binary.BigEndian.Uint32(blk[0x310+b*4 : 0x310+b*4+4])
			flag := blk[0x250+b]
			storedCsum := binary.BigEndian.Uint32(blk[0x110+b*4 : 0x110+b*4+4])

			var desc [4]byte
			copy(desc[:], blk[0x8C+b*4:0x8C+b*4+4])

			fwOff := cumOff
			if flashOff == 0x80000000 {
				flashOff = flashBase + uint32(cumOff-0x2000)
			}
			inRange := blkSize > 0 && fwOff+int(blkSize) <= len(fw)
			var actual uint32
			match := false
			if inRange {
				actual = sumWords32BE(fw[fwOff : fwOff+int(blkSize)])
				match = actual == storedCsum
			}
			cumOff += int(blkSize)

			entries = append(entries, FlashBlockEntry{
				Index:           b,
				FlashOffset:     flashOff,
				FwOffset:        fwOff,
				Size:            blkSize,
				Flag:            flag,
				StoredChecksum:  storedCsum,
				ActualSum32BE:   actual,
				MatchSum32BE:    match,
				InRange:         inRange,
				DescriptorBytes: desc,
			})
		}

		out = append(out, ProgramBlock{
			Index:          idx,
			FwOffset:       off,
			Title:          title,
			TargetRev:      targetRev,
			BuildDate:      buildDate,
			HeaderChecksum: hdrCsum,
			Sum32BE:        sum32BE,
			NegSum32BE:     negSum,
			HeaderMatch:    hdrMatch,
			Blocks:         entries,
		})
	}
	return out, nil
}

func sumWords32BE(b []byte) uint32 {
	var s uint32
	for i := 0; i+4 <= len(b); i += 4 {
		s += binary.BigEndian.Uint32(b[i : i+4])
	}
	return s
}
