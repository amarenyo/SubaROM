package main

import (
	"encoding/binary"
	"fmt"
)

// Search MIPSEL code for ori $v1,$zero,opcode followed by sb $v1,0($s0).
// The latter is important: e.g. 0x46 stored at +5 is part of a text payload.
func packetStores(code []byte) map[int]byte {
	hits := map[int]byte{}
	for off := 0; off+8 <= len(code); off += 4 {
		w := binary.LittleEndian.Uint32(code[off:])
		if w&0xffffff00 == 0x34030000 && binary.LittleEndian.Uint32(code[off+4:]) == 0xa2030000 {
			hits[off] = byte(w)
		}
	}
	return hits
}

// CDFILE uses individual byte comparisons instead of a string literal.
// Require all six mismatch branches to reach the same failure path.
func isoCheck(code []byte) int {
	for start := 0; start+0x60 <= len(code); start += 4 {
		word := func(i int) uint32 { return binary.LittleEndian.Uint32(code[start+4*i:]) }
		if word(0) != 0x90620000 {
			continue
		}
		ok := true
		for _, c := range []struct {
			i int
			w uint32
		}{
			{1, 0x34190001}, {4, 0x90620001}, {5, 0x34190043}, {8, 0x90620002}, {9, 0x34190044},
			{12, 0x90790003}, {13, 0x34020030}, {16, 0x90790004}, {19, 0x90620005}, {20, 0x34190031},
			{24, 0x8c62008c}, {28, 0x8c630084},
		} {
			if start+4*(c.i+1) > len(code) || word(c.i) != c.w {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		for _, i := range []int{2, 6, 10, 14, 17, 21} {
			w := word(i)
			if (w>>16 != 0x1722 && w>>16 != 0x1459) || i+1+int(int16(w)) != 37 {
				ok = false
				break
			}
		}
		if ok {
			return start
		}
	}
	return -1
}

func inspectOptical(platform string, fw []byte) error {
	found := 0
	for _, m := range ScanMIUTModules(fw, 0) {
		if m.Name != "CDFILE" && m.Name != "ATAPI" {
			continue
		}
		if m.FwOffset < 0 || m.EstSize <= 0 || m.FwOffset > len(fw)-m.EstSize {
			return fmt.Errorf("invalid module span")
		}
		code := fw[m.FwOffset : m.FwOffset+m.EstSize]
		fmt.Printf("%s %s %s fw+%#x\n", platform, m.Name, m.Version, m.FwOffset)
		if m.Name == "CDFILE" {
			i := isoCheck(code)
			if i < 0 {
				return fmt.Errorf("ISO check not recognized")
			}
			fmt.Printf("  +%#x type 1 CD001 and path table fields\n", i)
			found |= 1
		} else {
			stores := packetStores(code)
			for _, c := range []struct {
				off   int
				op    byte
				label string
			}{
				{0x3464, 0xa8, "READ(12)"}, {0x3648, 0x42, "READ SUB-CHANNEL"}, {0x3690, 0x43, "READ TOC/PMA/ATIP"}, {0x3784, 0xad, "READ DVD STRUCTURE"},
			} {
				if stores[c.off] != c.op {
					return fmt.Errorf("unrecognized packet construction at +%#x", c.off)
				}
				fmt.Printf("  +%#x opcode %#x %s\n", c.off, c.op, c.label)
			}
			found |= 2
		}
	}
	if found != 3 {
		return fmt.Errorf("missing optical module")
	}
	return nil
}
