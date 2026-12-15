package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strings"
)

// IndexDatInfo summarizes INDEXDAT.KWI metadata and referenced files/regions.
type IndexDatInfo struct {
	FileSize   int64
	HeaderID   string
	Vendor     string
	IndexLabel string
	Tokens     []string
}

// ZoneMapping links a ZONESEL search zone ID to its human-readable names and IDX region file ID (100..115).
type ZoneMapping struct {
	SZCD       uint32
	ShortCode  string
	NameEN     string
	NameDE     string
	RegionID   string
	SADSRSize  int64
	SampleText []string
}

// ParseIndexDat parses INDEXDAT.KWI header fields and extracts readable index tokens.
func ParseIndexDat(r io.ReaderAt, size int64) (*IndexDatInfo, error) {
	if size < 128 {
		return nil, fmt.Errorf("INDEXDAT.KWI too small (%d bytes)", size)
	}
	readSize := size
	if readSize > 65536 {
		readSize = 65536
	}
	buf := make([]byte, readSize)
	if _, err := r.ReadAt(buf, 0); err != nil && err != io.EOF {
		return nil, err
	}

	info := &IndexDatInfo{
		FileSize:   size,
		HeaderID:   trimCtrlASCII(buf[0x00:0x0C]),
		Vendor:     trimCtrlASCII(buf[0x14:0x38]),
		IndexLabel: trimCtrlASCII(buf[0x78:0x88]),
		Tokens:     extractPrintableTokens(buf, 4, 80),
	}
	return info, nil
}

// ParseZoneMappings parses ZONESEL.IDX and ZONEZSRC.IDX to produce the exact SZCD -> Country -> IDX region (100..115) table.
func ParseZoneMappings(img *UDFImage) ([]ZoneMapping, error) {
	zsf, err := img.OpenFile("IDX/ZONESEL.IDX")
	if err != nil {
		return nil, err
	}
	zsb := make([]byte, zsf.Size())
	if _, err := zsf.ReadAt(zsb, 0); err != nil && err != io.EOF {
		return nil, err
	}

	zzf, err := img.OpenFile("IDX/ZONEZSRC.IDX")
	if err != nil {
		return nil, err
	}
	zzb := make([]byte, zzf.Size())
	if _, err := zzf.ReadAt(zzb, 0); err != nil && err != io.EOF {
		return nil, err
	}

	return BuildZoneMappings(zsb, zzb, img), nil
}

// BuildZoneMappings joins raw ZONESEL and ZONEZSRC byte buffers and optionally samples SADSR1xx files from img.
func BuildZoneMappings(zsb, zzb []byte, img *UDFImage) []ZoneMapping {
	// 1. Extract SZCD -> RegionID (`100`..`115`) from ZONEZSRC (`IDX/SADSR1xx.IDX` preceded by 10 bytes with uint32 SZCD at +0)
	szcdToReg := make(map[uint32]string)
	for i := 10; i+16 <= len(zzb); i++ {
		if string(zzb[i:i+9]) == "IDX/SADSR" && string(zzb[i+12:i+16]) == ".IDX" {
			szcd := binary.BigEndian.Uint32(zzb[i-10 : i-6])
			szcdToReg[szcd] = string(zzb[i+9 : i+12])
		}
	}

	// 2. Parse ZONESEL entries anchored by `02 00 00 <id>` records (`SZCD` at 0x020000xx)
	// Before each `0x06 * 12` run sits the localized name list (EN first, DE second); after it sits `<len> <shortCode>`.
	type zoneMeta struct {
		szcd  uint32
		en    string
		de    string
		short string
	}
	var zones []zoneMeta
	// First, locate each `02 00 00 xx` SZCD marker after offset 0x200
	var szcdOffsets []int
	for i := 0x200; i+8 < len(zsb); i++ {
		if zsb[i] == 0x02 && zsb[i+1] == 0x00 && zsb[i+2] == 0x00 && zsb[i+4] == 0x00 && zsb[i+5] == 0x00 && zsb[i+6] == 0x07 {
			szcdOffsets = append(szcdOffsets, i)
		}
	}
	// Each zone's `02 00 00 xx` appears just before its localized names (and `06`x12 + short code appear right after the names).
	for idx, off := range szcdOffsets {
		szcd := binary.BigEndian.Uint32(zsb[off : off+4])
		end := len(zsb)
		if idx+1 < len(szcdOffsets) {
			end = szcdOffsets[idx+1]
		}
		chunk := zsb[off:end]
		names := extractPrintableTokens(chunk, 3, 20)
		var en, de, short string
		for _, t := range names {
			if len(t) <= 3 && strings.ToUpper(t) == t {
				continue
			}
			if en == "" {
				en = t
			} else if de == "" {
				de = t
				break
			}
		}
		// Short code sits immediately after the `06`x12 marker inside chunk
		for p := 0; p+16 < len(chunk); p++ {
			if chunk[p] == 0x06 && chunk[p+1] == 0x06 && chunk[p+11] == 0x06 && (p == 0 || chunk[p-1] != 0x06) {
				scLen := int(chunk[p+12])
				if scLen >= 1 && scLen <= 4 && p+13+scLen <= len(chunk) {
					short = printableRun(chunk[p+13 : p+13+scLen])
				}
				break
			}
		}
		zones = append(zones, zoneMeta{szcd: szcd, en: en, de: de, short: short})
	}

	out := make([]ZoneMapping, 0, len(zones))
	for _, z := range zones {
		reg := szcdToReg[z.szcd]
		var sz int64
		var samples []string
		if img != nil && reg != "" {
			if rf, err := img.OpenFile(fmt.Sprintf("IDX/SADSR%s.IDX", reg)); err == nil {
				sz = rf.Size()
				if reg == "107" {
					// Sample Swiss street names at 0x800000 for verification
					buf := make([]byte, 8192)
					if _, err := rf.ReadAt(buf, 0x800000); err == nil || err == io.EOF {
						samples = extractPrintableTokens(buf, 6, 6)
					}
				}
			}
		}
		out = append(out, ZoneMapping{
			SZCD:       z.szcd,
			ShortCode:  z.short,
			NameEN:     z.en,
			NameDE:     z.de,
			RegionID:   reg,
			SADSRSize:  sz,
			SampleText: samples,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SZCD < out[j].SZCD })
	return out
}
