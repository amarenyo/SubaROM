package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
)

// CountryEntry describes one country record from ALLDATA.KWI Sector 2.
type CountryEntry struct {
	ID          uint8
	ISO3        string
	DriveFlag0  uint8
	DriveFlag1  uint8
	DrivingSide string
	DefaultLang string
}

// MapLevel describes one zoom/scale level from ALLDATA.KWI Sector 3.
type MapLevel struct {
	Index      int
	LevelByte  uint8
	SubFlag    uint8
	MinScale   uint32
	MaxScale   uint32
	HeaderOffset int
}

// AllDataInfo holds parsed header, country, and level metadata from ALLDATA.KWI.
type AllDataInfo struct {
	FileSize      int64
	SpecString    string
	LanguagesRaw  string
	FormatVersion string
	DataVersion   string
	FormatTitle   string
	InternalVer   string
	GridBounds    [4]uint16
	SectorSize    uint16
	ExternalKWIs  []string
	Countries     []CountryEntry
	Levels        []MapLevel
}

// ParcelSubEntry represents one 6-byte record inside a 2048-byte ALLDATA block-set table.
type ParcelSubEntry struct {
	Key    uint32
	Length uint16
}

// ParcelSample captures one directory pointer and the first records at rawOffset * 2048.
type ParcelSample struct {
	DirSector   int
	DirOffset   int
	ParcelID    uint16
	SectorOff   uint32
	SectorCount uint32
	ByteOffset  int64
	HeaderHex   string
	SubEntries  []ParcelSubEntry
}

// ParcelSurvey summarizes directory scanning and sampled parcel records in ALLDATA.KWI.
type ParcelSurvey struct {
	SampledDirSectors int
	NonEmptyEntries   int
	EmptyEntries      int
	Samples           []ParcelSample
}

// ParseAllDataHeader parses sectors 0..3 (first 8192 bytes) of ALLDATA.KWI.
func ParseAllDataHeader(r io.ReaderAt, size int64) (*AllDataInfo, error) {
	if size < 4*udfSectorSize {
		return nil, fmt.Errorf("ALLDATA.KWI too small (%d bytes)", size)
	}
	buf := make([]byte, 4*udfSectorSize)
	if _, err := r.ReadAt(buf, 0); err != nil && err != io.EOF {
		return nil, err
	}

	sec0 := buf[0x0000:0x0800]
	sec1 := buf[0x0800:0x1000]
	sec2 := buf[0x1000:0x1800]
	sec3 := buf[0x1800:0x2000]

	info := &AllDataInfo{
		FileSize:      size,
		SpecString:    trimCtrlASCII(sec0[0x0C:0x40]),
		LanguagesRaw:  trimCtrlASCII(sec0[0x5B:0x80]),
		FormatVersion: trimCtrlASCII(sec0[0xA0:0xE0]),
		DataVersion:   trimCtrlASCII(sec0[0xE0:0x120]),
		FormatTitle:   trimCtrlASCII(sec0[0x120:0x1A0]),
		InternalVer:   trimCtrlASCII(sec0[0x1A8:0x1C8]),
		GridBounds: [4]uint16{
			binary.BigEndian.Uint16(sec0[0x1C8:0x1CA]),
			binary.BigEndian.Uint16(sec0[0x1CC:0x1CE]),
			binary.BigEndian.Uint16(sec0[0x1D0:0x1D2]),
			binary.BigEndian.Uint16(sec0[0x1D4:0x1D6]),
		},
		SectorSize:   binary.BigEndian.Uint16(sec0[0x1DA:0x1DC]),
		ExternalKWIs: extractKWIFilenames(sec1),
		Countries:    parseCountries(sec2),
		Levels:       parseLevels(sec3),
	}
	return info, nil
}

// InspectParcels scans directory sectors starting at 0x2000 and probes block-set offsets in ALLDATA.KWI.
func InspectParcels(r io.ReaderAt, size int64) (*ParcelSurvey, error) {
	survey := &ParcelSurvey{}
	const maxDirSectors = 6

	buf := make([]byte, maxDirSectors*udfSectorSize)
	toRead := len(buf)
	if int64(0x2000+toRead) > size {
		toRead = int(size - 0x2000)
	}
	if toRead <= 0 {
		return survey, nil
	}
	if _, err := r.ReadAt(buf[:toRead], 0x2000); err != nil && err != io.EOF {
		return nil, err
	}

	type dirRec struct {
		sec  int
		off  int
		id   uint16
		rawO uint32
		rawS uint32
	}
	var candidates []dirRec

	for s := 0; s < toRead/udfSectorSize; s++ {
		survey.SampledDirSectors++
		sec := buf[s*udfSectorSize : (s+1)*udfSectorSize]
		startOff := 4
		if s == 2 {
			// Sector 6 (0x3000) has entries starting at +0x06 (`00 E8 FF FF FF FF ...`, `00 E9 00 00 1A 5B ...`)
			startOff = 6
		}
		for p := startOff; p+10 <= len(sec); p += 10 {
			id := binary.BigEndian.Uint16(sec[p : p+2])
			rawO := binary.BigEndian.Uint32(sec[p+2 : p+6])
			rawS := binary.BigEndian.Uint32(sec[p+6 : p+10])
			if rawO == 0xFFFFFFFF {
				survey.EmptyEntries++
				continue
			}
			byteOff := int64(rawO) * udfSectorSize
			if id > 0 && rawO > 0 && rawS > 0 && rawS < 0x10000 && byteOff+64 <= size {
				survey.NonEmptyEntries++
				if len(candidates) < 6 {
					candidates = append(candidates, dirRec{sec: 4 + s, off: 0x2000 + s*udfSectorSize + p, id: id, rawO: rawO, rawS: rawS})
				}
			}
		}
	}

	for _, c := range candidates {
		byteOff := int64(c.rawO) * udfSectorSize
		hdr := make([]byte, 64)
		n, _ := r.ReadAt(hdr, byteOff)
		if n < 32 {
			continue
		}
		var subs []ParcelSubEntry
		// Observed 6-byte records starting at +0x04 (`53 0E 0A 8E | 09 62 C7 30 00 31 | ...`)
		for p := 4; p+6 <= n && len(subs) < 4; p += 6 {
			subs = append(subs, ParcelSubEntry{
				Key:    binary.BigEndian.Uint32(hdr[p : p+4]),
				Length: binary.BigEndian.Uint16(hdr[p+4 : p+6]),
			})
		}
		survey.Samples = append(survey.Samples, ParcelSample{
			DirSector:   c.sec,
			DirOffset:   c.off,
			ParcelID:    c.id,
			SectorOff:   c.rawO,
			SectorCount: c.rawS,
			ByteOffset:  byteOff,
			HeaderHex:   strings.ToUpper(hex.EncodeToString(hdr[:32])),
			SubEntries:  subs,
		})
	}

	return survey, nil
}

func parseCountries(sec2 []byte) []CountryEntry {
	tableBytes := int(binary.BigEndian.Uint16(sec2[0:2])) * 2
	if tableBytes > len(sec2) || tableBytes < 0x37 {
		tableBytes = len(sec2)
	}
	var out []CountryEntry
	// Verified 55-byte (0x37) stride starting at 0x37 (`01 ita ...`, `02 fra ...`)
	for p := 0x37; p+22 <= tableBytes; p += 55 {
		id := sec2[p]
		iso3 := trimCtrlASCII(sec2[p+1 : p+4])
		if id == 0 || !isLowerAlpha(iso3) {
			continue
		}
		df0 := sec2[p+4]
		df1 := sec2[p+5]
		side := "unknown"
		if df0 == 1 && df1 == 0 {
			side = "RHT (right)"
		} else if df0 == 0 && df1 == 1 {
			side = "LHT (left)"
		}
		defLang := trimCtrlASCII(sec2[p+19 : p+22])
		out = append(out, CountryEntry{
			ID:          id,
			ISO3:        iso3,
			DriveFlag0:  df0,
			DriveFlag1:  df1,
			DrivingSide: side,
			DefaultLang: defLang,
		})
	}
	return out
}

func parseLevels(sec3 []byte) []MapLevel {
	offsets := []int{0x1E, 0xC8, 0x172, 0x21C, 0x2C7, 0x371}
	var out []MapLevel
	for i, off := range offsets {
		if off+12 > len(sec3) {
			break
		}
		levelByte := sec3[off+2]
		minScale := binary.BigEndian.Uint32(sec3[off+3 : off+7])
		maxScale := binary.BigEndian.Uint32(sec3[off+7 : off+11])
		if minScale == 0 || maxScale == 0 || maxScale < minScale || maxScale > 50000000 {
			continue
		}
		out = append(out, MapLevel{
			Index:        i,
			LevelByte:    levelByte,
			SubFlag:      sec3[off],
			MinScale:     minScale,
			MaxScale:     maxScale,
			HeaderOffset: 0x1800 + off,
		})
	}
	return out
}

func extractKWIFilenames(b []byte) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, tok := range extractPrintableTokens(b, 5, 64) {
		up := strings.ToUpper(tok)
		if strings.HasSuffix(up, ".KWI") {
			if _, dup := seen[up]; !dup {
				seen[up] = struct{}{}
				out = append(out, tok)
			}
		}
	}
	return out
}

func extractPrintableTokens(b []byte, minLen, maxTokens int) []string {
	var out []string
	start := -1
	for i := 0; i <= len(b); i++ {
		ok := i < len(b) && ((b[i] >= 0x20 && b[i] <= 0x7E) || (b[i] >= 0xC0 && b[i] <= 0xFF))
		if ok {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 && i-start >= minLen {
			out = append(out, latin1ToUTF8(b[start:i]))
			if len(out) >= maxTokens {
				return out
			}
		}
		start = -1
	}
	return out
}

func latin1ToUTF8(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return strings.TrimSpace(sb.String())
}

func trimCtrlASCII(b []byte) string {
	b = bytes.TrimRight(b, "\x00\r\n ")
	if idx := bytes.IndexByte(b, 0); idx >= 0 {
		b = b[:idx]
	}
	return strings.TrimSpace(string(b))
}

func isLowerAlpha(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return true
}

func printableRun(b []byte) string {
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
