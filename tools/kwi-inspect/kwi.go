package main

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// SectorSize is the 2048-byte optical-disc sector alignment used by DENSO KWI files.
	SectorSize = 2048

	outerMagic          = "DENSO"
	platformEntryOffset = 0x14
	platformEntryStride = 0x40
	sectorTableOffset   = 0x190
	sectorTableStride   = 0x100
)

// PlatformInfo describes one firmware platform entry inside a LOADING.KWI container.
type PlatformInfo struct {
	Index       int
	Flags       uint32
	Name        string
	Version     string
	StartSector uint16
	SectorCount uint16
	Offset      int
	Size        int
	SHA256      string

	Size0      uint32
	Size1      uint32
	Size2      uint32
	Reserved   uint32
	ModuleID   string
	Img0Offset int
	Img0Size   int
	Img0SHA256 string
	Img1Offset int
	Img1Size   int
	Img1SHA256 string
	FwOffset   int
	FwSize     int
	FwSHA256   string
}

// KWIFile holds the parsed outer and per-platform headers of a DENSO LOADING.KWI container.
type KWIFile struct {
	FormatVersion uint32
	Magic         string
	PlatformCount uint32
	FileSize      int
	TotalSectors  int
	Platforms     []PlatformInfo
}

// SectorRange represents a contiguous sequence of non-fill 2048-byte sectors.
type SectorRange struct {
	StartOffset int64
	EndOffset   int64
	Size        int64
	HeaderHex   string
	HeaderASCII string
}

// SignatureHit records a detected executable, container, or compression signature.
type SignatureHit struct {
	Offset int64
	Kind   string
	Detail string
}

// StringHit records a keyword-matched ASCII string found inside a firmware payload.
type StringHit struct {
	Offset int64
	Text   string
}

// ScanReport aggregates structural, signature, and keyword-string findings for a binary region.
type ScanReport struct {
	TotalBytes      int64
	NonEmptySectors int
	TotalSectors    int
	NonEmptyRanges  []SectorRange
	Signatures      []SignatureHit
	Strings         []StringHit
}

// DiffRange describes one coalesced differing byte span between two platform payloads.
type DiffRange struct {
	Offset  int
	Length  int
	SampleA string
	SampleB string
}

// DiffSummary summarizes byte-level differences between two equally sized platform slices.
type DiffSummary struct {
	SizeA          int
	SizeB          int
	DifferingBytes int
	Ranges         []DiffRange
	TotalRanges    int
}

// ParseKWI parses and validates a DENSO LOADING.KWI container in memory.
func ParseKWI(data []byte) (*KWIFile, error) {
	if len(data) < SectorSize {
		return nil, fmt.Errorf("file too small (%d bytes < %d)", len(data), SectorSize)
	}
	if len(data)%SectorSize != 0 {
		return nil, fmt.Errorf("file size %d is not a multiple of %d", len(data), SectorSize)
	}

	magic := trimNullASCII(data[0x04:0x0C])
	if magic != outerMagic {
		return nil, fmt.Errorf("unexpected KWI magic %q (expected %q)", magic, outerMagic)
	}

	formatVer := binary.BigEndian.Uint32(data[0x00:0x04])
	platformCount := uint32(binary.BigEndian.Uint16(data[0x10:0x12]))
	if platformCount == 0 {
		return nil, fmt.Errorf("platform count is zero")
	}
	if int(platformEntryOffset)+int(platformCount)*platformEntryStride > sectorTableOffset {
		return nil, fmt.Errorf("platform count %d overflows platform directory", platformCount)
	}
	if int(sectorTableOffset)+int(platformCount)*sectorTableStride > SectorSize {
		return nil, fmt.Errorf("platform count %d overflows sector table", platformCount)
	}

	kwi := &KWIFile{
		FormatVersion: formatVer,
		Magic:         magic,
		PlatformCount: platformCount,
		FileSize:      len(data),
		TotalSectors:  len(data) / SectorSize,
		Platforms:     make([]PlatformInfo, 0, platformCount),
	}

	for i := 0; i < int(platformCount); i++ {
		dirOff := platformEntryOffset + i*platformEntryStride
		secOff := sectorTableOffset + i*sectorTableStride

		flags := binary.BigEndian.Uint32(data[dirOff : dirOff+4])
		name := trimNullASCII(data[dirOff+4 : dirOff+0x38])
		ver := trimNullASCII(data[dirOff+0x38 : dirOff+0x40])

		startSector := binary.BigEndian.Uint16(data[secOff : secOff+2])
		sectorCount := binary.BigEndian.Uint16(data[secOff+2 : secOff+4])
		offset := int(startSector) * SectorSize
		size := int(sectorCount) * SectorSize

		if sectorCount == 0 || offset+size > len(data) || size < SectorSize {
			return nil, fmt.Errorf("platform %d (%s) has invalid sector span start=%d count=%d", i, name, startSector, sectorCount)
		}

		inner := data[offset : offset+SectorSize]
		size0 := binary.BigEndian.Uint32(inner[0:4])
		size1 := binary.BigEndian.Uint32(inner[4:8])
		size2 := binary.BigEndian.Uint32(inner[8:12])
		reserved := binary.BigEndian.Uint32(inner[12:16])
		moduleID := trimNullASCII(inner[16:48])

		totalInner := uint64(SectorSize) + uint64(size0) + uint64(size1) + uint64(size2)
		if totalInner != uint64(size) {
			return nil, fmt.Errorf("platform %d (%s) inner sizes (%d) != sector size (%d)", i, name, totalInner, size)
		}

		img0Off := offset + SectorSize
		img1Off := img0Off + int(size0)
		fwOff := img1Off + int(size1)

		p := PlatformInfo{
			Index:       i,
			Flags:       flags,
			Name:        name,
			Version:     ver,
			StartSector: startSector,
			SectorCount: sectorCount,
			Offset:      offset,
			Size:        size,
			SHA256:      sha256Hex(data[offset : offset+size]),
			Size0:       size0,
			Size1:       size1,
			Size2:       size2,
			Reserved:    reserved,
			ModuleID:    moduleID,
			Img0Offset:  img0Off,
			Img0Size:    int(size0),
			Img0SHA256:  sha256Hex(data[img0Off : img0Off+int(size0)]),
			Img1Offset:  img1Off,
			Img1Size:    int(size1),
			Img1SHA256:  sha256Hex(data[img1Off : img1Off+int(size1)]),
			FwOffset:    fwOff,
			FwSize:      int(size2),
			FwSHA256:    sha256Hex(data[fwOff : fwOff+int(size2)]),
		}
		kwi.Platforms = append(kwi.Platforms, p)
	}

	return kwi, nil
}

// ScanFirmware inspects a binary payload for non-fill regions, executable/compression signatures, and interesting strings.
func ScanFirmware(data []byte, baseOffset int64) ScanReport {
	totalSectors := len(data) / SectorSize
	report := ScanReport{
		TotalBytes:   int64(len(data)),
		TotalSectors: totalSectors,
	}

	inRange := false
	var rangeStart int64
	for s := 0; s < totalSectors; s++ {
		off := s * SectorSize
		sec := data[off : off+SectorSize]
		nonEmpty := !isUniformFill(sec)
		if nonEmpty {
			report.NonEmptySectors++
			if !inRange {
				inRange = true
				rangeStart = int64(off)
			}
		} else if inRange {
			report.NonEmptyRanges = append(report.NonEmptyRanges, makeSectorRange(data, rangeStart, int64(off), baseOffset))
			inRange = false
		}
	}
	if inRange {
		report.NonEmptyRanges = append(report.NonEmptyRanges, makeSectorRange(data, rangeStart, int64(totalSectors*SectorSize), baseOffset))
	}

	report.Signatures = scanSignatures(data, baseOffset)
	report.Strings = scanInterestingStrings(data, baseOffset)
	return report
}

// DiffPlatforms compares two platform slices byte-for-byte and summarizes differing offset ranges.
func DiffPlatforms(a, b []byte) DiffSummary {
	minLen := len(a)
	if len(b) < minLen {
		minLen = len(b)
	}
	summary := DiffSummary{
		SizeA: len(a),
		SizeB: len(b),
	}

	const maxGap = 64
	const maxRecorded = 30
	inDiff := false
	start := 0
	lastDiff := 0

	for i := 0; i < minLen; i++ {
		if a[i] != b[i] {
			summary.DifferingBytes++
			if !inDiff {
				inDiff = true
				start = i
			}
			lastDiff = i
		} else if inDiff && (i-lastDiff) > maxGap {
			summary.TotalRanges++
			if len(summary.Ranges) < maxRecorded {
				summary.Ranges = append(summary.Ranges, makeDiffRange(a, b, start, lastDiff+1))
			}
			inDiff = false
		}
	}
	if inDiff {
		summary.TotalRanges++
		if len(summary.Ranges) < maxRecorded {
			summary.Ranges = append(summary.Ranges, makeDiffRange(a, b, start, lastDiff+1))
		}
	}
	return summary
}

// ExtractRegions writes each platform's img0, img1, and fw payloads to outDir.
func ExtractRegions(kwi *KWIFile, data []byte, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	for _, p := range kwi.Platforms {
		name := sanitizeName(p.Name)
		targets := []struct {
			suffix string
			off    int
			size   int
		}{
			{"img0.bin", p.Img0Offset, p.Img0Size},
			{"img1.bin", p.Img1Offset, p.Img1Size},
			{"fw.bin", p.FwOffset, p.FwSize},
		}
		for _, t := range targets {
			path := filepath.Join(outDir, fmt.Sprintf("%s_%s", name, t.suffix))
			if err := os.WriteFile(path, data[t.off:t.off+t.size], 0o644); err != nil {
				return fmt.Errorf("write %s: %w", path, err)
			}
		}
	}
	return nil
}

func makeSectorRange(data []byte, start, end, baseOffset int64) SectorRange {
	previewLen := 64
	if int64(len(data))-start < int64(previewLen) {
		previewLen = int(int64(len(data)) - start)
	}
	slice := data[start : start+int64(previewLen)]
	return SectorRange{
		StartOffset: baseOffset + start,
		EndOffset:   baseOffset + end,
		Size:        end - start,
		HeaderHex:   strings.ToUpper(hex.EncodeToString(slice)),
		HeaderASCII: toPrintableASCII(slice),
	}
}

func makeDiffRange(a, b []byte, start, end int) DiffRange {
	sampleLen := 16
	if end-start < sampleLen {
		sampleLen = end - start
	}
	return DiffRange{
		Offset:  start,
		Length:  end - start,
		SampleA: strings.ToUpper(hex.EncodeToString(a[start : start+sampleLen])),
		SampleB: strings.ToUpper(hex.EncodeToString(b[start : start+sampleLen])),
	}
}

func scanSignatures(data []byte, baseOffset int64) []SignatureHit {
	var hits []SignatureHit
	const maxHits = 100

	for i := 0; i < len(data) && len(hits) < maxHits; i++ {
		if i+52 <= len(data) && data[i] == 0x7F && data[i+1] == 'E' && data[i+2] == 'L' && data[i+3] == 'F' {
			if detail, ok := describeELF(data[i:]); ok {
				hits = append(hits, SignatureHit{Offset: baseOffset + int64(i), Kind: "ELF", Detail: detail})
			}
		}
		if i+64 <= len(data) && data[i] == 'M' && data[i+1] == 'Z' {
			peOff := int(binary.LittleEndian.Uint32(data[i+0x3C : i+0x40]))
			if peOff > 0x40 && peOff < 4096 && i+peOff+6 <= len(data) &&
				bytes.Equal(data[i+peOff:i+peOff+4], []byte{'P', 'E', 0, 0}) {
				machine := binary.LittleEndian.Uint16(data[i+peOff+4 : i+peOff+6])
				hits = append(hits, SignatureHit{
					Offset: baseOffset + int64(i),
					Kind:   "PE/COFF",
					Detail: fmt.Sprintf("machine=0x%04X", machine),
				})
			}
		}
		if i+7 <= len(data) && bytes.Equal(data[i:i+7], []byte("B000FF\n")) {
			hits = append(hits, SignatureHit{Offset: baseOffset + int64(i), Kind: "WinCE-BIN", Detail: "B000FF header"})
		}
		if i+4 <= len(data) && bytes.Equal(data[i:i+4], []byte("ECEC")) && (i%4 == 0) {
			hits = append(hits, SignatureHit{Offset: baseOffset + int64(i), Kind: "WinCE-ROM", Detail: "ECEC marker"})
		}
		if i+3 <= len(data) && data[i] == 0x1F && data[i+1] == 0x8B && data[i+2] == 0x08 {
			if n, ok := tryGzip(data[i:]); ok {
				hits = append(hits, SignatureHit{Offset: baseOffset + int64(i), Kind: "gzip", Detail: fmt.Sprintf("valid stream (>=%d bytes)", n)})
			}
		}
		if i+2 <= len(data) && data[i] == 0x78 && (data[i+1] == 0x01 || data[i+1] == 0x5E || data[i+1] == 0x9C || data[i+1] == 0xDA) {
			if n, ok := tryZlib(data[i:]); ok {
				hits = append(hits, SignatureHit{Offset: baseOffset + int64(i), Kind: "zlib", Detail: fmt.Sprintf("valid stream (>=%d bytes)", n)})
			}
		}
		if i+10 <= len(data) && data[i] == 'S' && (data[i+1] == '0' || data[i+1] == '3') && (i == 0 || data[i-1] == '\n' || data[i-1] == 0 || data[i-1] == 0xFF) {
			if isHexASCII(data[i+2 : i+10]) {
				hits = append(hits, SignatureHit{Offset: baseOffset + int64(i), Kind: "S-Record", Detail: string(data[i : i+10])})
			}
		}
	}
	return hits
}

func describeELF(b []byte) (string, bool) {
	if len(b) < 52 {
		return "", false
	}
	classByte := b[4]
	dataByte := b[5]
	if (classByte != 1 && classByte != 2) || (dataByte != 1 && dataByte != 2) || b[6] != 1 {
		return "", false
	}
	var order binary.ByteOrder = binary.LittleEndian
	endianName := "LSB"
	if dataByte == 2 {
		order = binary.BigEndian
		endianName = "MSB"
	}
	eMachine := order.Uint16(b[18:20])
	className := "ELF32"
	if classByte == 2 {
		className = "ELF64"
	}
	return fmt.Sprintf("%s %s machine=%s (0x%04X)", className, endianName, elfMachineName(eMachine), eMachine), true
}

func elfMachineName(m uint16) string {
	switch m {
	case 0x08:
		return "MIPS"
	case 0x14:
		return "PowerPC"
	case 0x24:
		return "NEC-V850"
	case 0x28:
		return "ARM"
	case 0x2A:
		return "SuperH"
	default:
		return "Other"
	}
}

func tryGzip(b []byte) (int, bool) {
	limit := len(b)
	if limit > 65536 {
		limit = 65536
	}
	r, err := gzip.NewReader(bytes.NewReader(b[:limit]))
	if err != nil {
		return 0, false
	}
	defer r.Close()
	buf := make([]byte, 64)
	n, err := io.ReadAtLeast(r, buf, 16)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return 0, false
	}
	return n, n >= 16
}

func tryZlib(b []byte) (int, bool) {
	limit := len(b)
	if limit > 65536 {
		limit = 65536
	}
	r, err := zlib.NewReader(bytes.NewReader(b[:limit]))
	if err != nil {
		return 0, false
	}
	defer r.Close()
	buf := make([]byte, 64)
	n, err := io.ReadAtLeast(r, buf, 16)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return 0, false
	}
	return n, n >= 16
}

var scanKeywords = []string{
	"SH-4", "SH4", "SH-3", "SH3", "SH77", "SUPERH", "HITACHI", "RENESAS",
	"NEC", "V850", "MIPS", "ARM", "POWERPC",
	"ITRON", "UITRON", "TRON", "T-KERNEL", "PRKERNEL", "NORTI", "ESOL",
	"VXWORKS", "OSE", "QNX", "WINCE", "WINDOWS CE", "LINUX",
	"DENSO", "SUBARU", "KN24", "KN26", "KIWI", "KWI",
	"DVD", "ATAPI", "IDE", "FLASH", "BOOT", "LOADER",
	"COPYRIGHT", "GCC", "GREEN HILLS", "GHS", "WIND RIVER", "MICROTEC", "SHC",
}

func scanInterestingStrings(data []byte, baseOffset int64) []StringHit {
	const minLen = 5
	const maxHits = 200
	seen := make(map[string]struct{})
	var hits []StringHit

	start := -1
	for i := 0; i <= len(data); i++ {
		printable := i < len(data) && data[i] >= 0x20 && data[i] <= 0x7E
		if printable {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 && i-start >= minLen {
			s := string(data[start:i])
			upper := strings.ToUpper(s)
			if matchesAnyKeyword(upper) {
				if _, dup := seen[upper]; !dup {
					seen[upper] = struct{}{}
					if len(s) > 120 {
						s = s[:120] + "..."
					}
					hits = append(hits, StringHit{Offset: baseOffset + int64(start), Text: s})
					if len(hits) >= maxHits {
						return hits
					}
				}
			}
		}
		start = -1
	}
	return hits
}

func matchesAnyKeyword(upper string) bool {
	for _, kw := range scanKeywords {
		if strings.Contains(upper, kw) {
			return true
		}
	}
	return false
}

func isUniformFill(sec []byte) bool {
	if len(sec) == 0 {
		return true
	}
	first := sec[0]
	if first != 0xFF && first != 0x00 {
		return false
	}
	for _, b := range sec[1:] {
		if b != first {
			return false
		}
	}
	return true
}

func isHexASCII(b []byte) bool {
	for _, c := range b {
		isDigit := c >= '0' && c <= '9'
		isUpper := c >= 'A' && c <= 'F'
		isLower := c >= 'a' && c <= 'f'
		if !isDigit && !isUpper && !isLower {
			return false
		}
	}
	return true
}

func trimNullASCII(b []byte) string {
	b = bytes.TrimRight(b, "\x00 ")
	if idx := bytes.IndexByte(b, 0); idx >= 0 {
		b = b[:idx]
	}
	return string(b)
}

func toPrintableASCII(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		if c >= 0x20 && c <= 0x7E {
			out[i] = c
		} else {
			out[i] = '.'
		}
	}
	return string(out)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sanitizeName(s string) string {
	if s == "" {
		return "platform"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
