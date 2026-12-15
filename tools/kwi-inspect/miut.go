package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var miutMagic = []byte{'M', 'I', 'U', 'T', 0, 0, 0, 0}

// MIUTModule describes a DENSO MIUT firmware module header and inferred span.
type MIUTModule struct {
	Index          int      `json:"index"`
	Name           string   `json:"name"`
	Subsystem      string   `json:"subsystem"`
	Description    string   `json:"description"`
	Version        string   `json:"version"`
	BuildDate      string   `json:"build_date"`
	FwOffset       int      `json:"fw_offset"`
	FileOffset     int64    `json:"file_offset"`
	EstSize        int      `json:"est_size"`
	VirtBase       uint32   `json:"virt_base"`
	EntryAddr      uint32   `json:"entry_addr"`
	Field58        uint32   `json:"field_58"`
	Field5C        uint32   `json:"field_5c"`
	Kseg1MMIOBases []string `json:"kseg1_mmio_bases,omitempty"`
}

// GhidraMemoryMap exports module segments for Ghidra import.
type GhidraMemoryMap struct {
	Target      string       `json:"target"`
	Arch        string       `json:"arch"`
	FwFileSize  int          `json:"fw_file_size"`
	ModuleCount int          `json:"module_count"`
	Modules     []MIUTModule `json:"modules"`
}

// ScanMIUTModules locates all sector-aligned MIUT headers inside a firmware payload and extracts metadata and kseg1 MMIO bases.
func ScanMIUTModules(fw []byte, fwFileOffset int64) []MIUTModule {
	var offsets []int
	for off := 0; off+0x60 <= len(fw); off += SectorSize {
		if bytes.Equal(fw[off:off+8], miutMagic) {
			offsets = append(offsets, off)
		}
	}

	modules := make([]MIUTModule, 0, len(offsets))
	for i, off := range offsets {
		hdr := fw[off : off+0x60]
		name := trimNullASCII(hdr[0x08:0x14])
		subsys := trimNullASCII(hdr[0x14:0x18])
		desc := formatDescription(hdr[0x18:0x38])
		ver := trimNullASCII(hdr[0x38:0x40])
		date := trimNullASCII(hdr[0x40:0x50])
		virtBase := binary.LittleEndian.Uint32(hdr[0x50:0x54])
		entryAddr := binary.LittleEndian.Uint32(hdr[0x54:0x58])
		field58 := binary.LittleEndian.Uint32(hdr[0x58:0x5C])
		field5C := binary.LittleEndian.Uint32(hdr[0x5C:0x60])

		nextLimit := len(fw)
		if i+1 < len(offsets) {
			nextLimit = offsets[i+1]
		}
		estSize := estimateMIUTModuleSize(fw, off, nextLimit)
		mmioBases := findMIPSLEKseg1LUI(fw[off : off+estSize])

		modules = append(modules, MIUTModule{
			Index:          i,
			Name:           name,
			Subsystem:      subsys,
			Description:    desc,
			Version:        ver,
			BuildDate:      date,
			FwOffset:       off,
			FileOffset:     fwFileOffset + int64(off),
			EstSize:        estSize,
			VirtBase:       virtBase,
			EntryAddr:      entryAddr,
			Field58:        field58,
			Field5C:        field5C,
			Kseg1MMIOBases: mmioBases,
		})
	}
	return modules
}

func estimateMIUTModuleSize(fw []byte, start, nextLimit int) int {
	// Advance sector-by-sector from start until an all-0xFF/all-0x00 sector or nextLimit.
	if start%SectorSize != 0 {
		if nextLimit-start > SectorSize {
			return SectorSize
		}
		return nextLimit - start
	}
	end := start + SectorSize
	for end+SectorSize <= nextLimit {
		sec := fw[end : end+SectorSize]
		if isUniformFill(sec) {
			break
		}
		end += SectorSize
	}
	return end - start
}

// findMIPSLEKseg1LUI finds unique 16-bit upper immediates in MIPS `lui $rt, imm16`
// instructions targeting kseg1 uncached hardware space (0xA000..0xBFFF).
func findMIPSLEKseg1LUI(code []byte) []string {
	seen := make(map[uint16]struct{})
	for i := 0; i+4 <= len(code); i += 4 {
		w := binary.LittleEndian.Uint32(code[i : i+4])
		opcode := w >> 26
		rs := (w >> 21) & 0x1F
		if opcode == 0x0F && rs == 0 {
			imm := uint16(w & 0xFFFF)
			if imm >= 0xA000 && imm <= 0xBFFF {
				seen[imm] = struct{}{}
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	vals := make([]int, 0, len(seen))
	for k := range seen {
		vals = append(vals, int(k))
	}
	sort.Ints(vals)
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, fmt.Sprintf("0x%04X0000", v))
	}
	return out
}

func formatDescription(b []byte) string {
	b = bytes.TrimRight(b, "\x00")
	if len(b) == 0 {
		return ""
	}
	allASCII := true
	for _, c := range b {
		if c < 0x20 || c > 0x7E {
			allASCII = false
			break
		}
	}
	if allASCII {
		return strings.TrimSpace(string(b))
	}
	return fmt.Sprintf("<shift-jis:%X>", b)
}

// WriteGhidraMemoryMap writes a JSON memory map for Ghidra import scripts.
func WriteGhidraMemoryMap(target string, fwSize int, modules []MIUTModule, outPath string) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	m := GhidraMemoryMap{
		Target:      target,
		Arch:        "MIPS:LE:32:default",
		FwFileSize:  fwSize,
		ModuleCount: len(modules),
		Modules:     modules,
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, raw, 0o644)
}
