package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func buildSyntheticKWI() []byte {
	const (
		img0Size = 2048
		img1Size = 2048
		fwSize   = 4096
		platSize = SectorSize + img0Size + img1Size + fwSize // 10240 bytes = 5 sectors
		platSecs = platSize / SectorSize
		totalSec = 1 + 2*platSecs
	)
	buf := make([]byte, totalSec*SectorSize)

	// Outer header
	binary.BigEndian.PutUint32(buf[0x00:0x04], 0x00010000)
	copy(buf[0x04:0x0C], "DENSO")
	binary.BigEndian.PutUint16(buf[0x10:0x12], 2)

	writePlat := func(idx int, name, ver string, startSec uint16, fwFill byte) {
		dirOff := platformEntryOffset + idx*platformEntryStride
		binary.BigEndian.PutUint32(buf[dirOff:dirOff+4], 1)
		copy(buf[dirOff+4:dirOff+0x38], name)
		copy(buf[dirOff+0x38:dirOff+0x40], ver)

		secOff := sectorTableOffset + idx*sectorTableStride
		binary.BigEndian.PutUint16(buf[secOff:secOff+2], startSec)
		binary.BigEndian.PutUint16(buf[secOff+2:secOff+4], platSecs)

		off := int(startSec) * SectorSize
		binary.BigEndian.PutUint32(buf[off+0:off+4], img0Size)
		binary.BigEndian.PutUint32(buf[off+4:off+8], img1Size)
		binary.BigEndian.PutUint32(buf[off+8:off+12], fwSize)
		copy(buf[off+16:off+48], name+ver)

		fwOff := off + SectorSize + img0Size + img1Size
		for j := 0; j < fwSize; j++ {
			buf[fwOff+j] = fwFill
		}
	}

	writePlat(0, "KN24", "0910", 1, 0xFF)
	writePlat(1, "KN26", "0910", 1+platSecs, 0xFF)

	// Place a synthetic ELF header + string inside KN24 fw sector 1
	p0Fw := (1)*SectorSize + SectorSize + img0Size + img1Size
	copy(buf[p0Fw+SectorSize:], []byte{0x7F, 'E', 'L', 'F', 1, 2, 1})
	binary.BigEndian.PutUint16(buf[p0Fw+SectorSize+18:p0Fw+SectorSize+20], 0x2A) // SuperH
	copy(buf[p0Fw+SectorSize+64:], "DENSO SH-4 BOOT LOADER")

	return buf
}

func TestParseKWIValid(t *testing.T) {
	raw := buildSyntheticKWI()
	kwi, err := ParseKWI(raw)
	if err != nil {
		t.Fatalf("ParseKWI failed: %v", err)
	}
	if kwi.Magic != "DENSO" || kwi.PlatformCount != 2 {
		t.Fatalf("unexpected header: %+v", kwi)
	}
	if kwi.Platforms[0].Name != "KN24" || kwi.Platforms[1].Name != "KN26" {
		t.Fatalf("unexpected platform names: %+v", kwi.Platforms)
	}
	if kwi.Platforms[0].FwSize != 4096 || kwi.Platforms[0].ModuleID != "KN240910" {
		t.Fatalf("unexpected inner header: %+v", kwi.Platforms[0])
	}
}

func TestParseKWIErrors(t *testing.T) {
	if _, err := ParseKWI([]byte("short")); err == nil {
		t.Fatal("expected error for short buffer")
	}
	bad := bytes.Repeat([]byte{0}, SectorSize)
	copy(bad[0x04:], "WRONG")
	if _, err := ParseKWI(bad); err == nil {
		t.Fatal("expected error for bad magic")
	}
}

func TestDiffAndScan(t *testing.T) {
	raw := buildSyntheticKWI()
	kwi, err := ParseKWI(raw)
	if err != nil {
		t.Fatalf("ParseKWI failed: %v", err)
	}
	p0 := kwi.Platforms[0]
	p1 := kwi.Platforms[1]

	diff := DiffPlatforms(raw[p0.FwOffset:p0.FwOffset+p0.FwSize], raw[p1.FwOffset:p1.FwOffset+p1.FwSize])
	if diff.DifferingBytes == 0 || diff.TotalRanges == 0 {
		t.Fatalf("expected non-zero diff, got %+v", diff)
	}

	rep := ScanFirmware(raw[p0.FwOffset:p0.FwOffset+p0.FwSize], int64(p0.FwOffset))
	if rep.NonEmptySectors != 1 || len(rep.NonEmptyRanges) != 1 {
		t.Fatalf("expected 1 non-empty sector range, got %+v", rep)
	}
	if len(rep.Signatures) == 0 || rep.Signatures[0].Kind != "ELF" {
		t.Fatalf("expected ELF signature, got %+v", rep.Signatures)
	}
	if len(rep.Strings) == 0 {
		t.Fatalf("expected interesting string match, got none")
	}
}

func TestDecodeSplash(t *testing.T) {
	buf := make([]byte, 0x846)
	// Palette entry 1: R=0x10, G=0x20, B=0x30
	binary.BigEndian.PutUint16(buf[8:10], 1)
	buf[8+5] = 0x10
	buf[8+6] = 0x20
	buf[8+7] = 0x30
	// Byte-swapped ASCII "GraphicDB  V0564"
	hdr := "GraphicDB  V0564"
	for i := 0; i < len(hdr); i += 2 {
		buf[0x800+i] = hdr[i+1]
		buf[0x800+i+1] = hdr[i]
	}
	binary.LittleEndian.PutUint16(buf[0x83C:0x83E], 4)
	binary.LittleEndian.PutUint16(buf[0x83E:0x840], 2)
	// 8 pixels: 5x color 1, 3x color 0
	buf[0x840] = 1
	buf[0x841] = 5
	buf[0x842] = 0
	buf[0x843] = 3
	buf[0x844] = 0xFF
	buf[0x845] = 0xFF

	info, img, err := DecodeSplash(buf)
	if err != nil {
		t.Fatalf("DecodeSplash failed: %v", err)
	}
	if info.Width != 4 || info.Height != 2 || info.Pixels != 8 || info.HeaderText != hdr {
		t.Fatalf("unexpected splash info: %+v", info)
	}
	r, g, b, _ := img.At(0, 0).RGBA()
	if uint8(r>>8) != 0x10 || uint8(g>>8) != 0x20 || uint8(b>>8) != 0x30 {
		t.Fatalf("unexpected pixel color: %d,%d,%d", r>>8, g>>8, b>>8)
	}
}

func TestScanMIUTAndProgBlock(t *testing.T) {
	fw := bytes.Repeat([]byte{0xFF}, 0x4000)

	// Synthetic MIUT module at 0x2000 (block 0 starts at 0x2000, size 0x2000)
	for i := 0x2000; i < 0x2060; i++ {
		fw[i] = 0
	}
	copy(fw[0x2000:], []byte{'M', 'I', 'U', 'T', 0, 0, 0, 0})
	copy(fw[0x2008:], "ATAPI")
	copy(fw[0x2014:], "OS")
	copy(fw[0x2038:], "Ver41C1")
	copy(fw[0x2040:], "02/09/02")
	binary.LittleEndian.PutUint32(fw[0x2050:0x2054], 0x37200000)
	binary.LittleEndian.PutUint32(fw[0x2054:0x2058], 0x37200158)
	// MIPS LE `lui $t0, 0xAB00` = 0x3C08AB00
	binary.LittleEndian.PutUint32(fw[0x2080:0x2084], 0x3C08AB00)

	mods := ScanMIUTModules(fw, 0x4C000)
	if len(mods) != 1 || mods[0].Name != "ATAPI" || mods[0].VirtBase != 0x37200000 {
		t.Fatalf("unexpected MIUT modules: %+v", mods)
	}
	if len(mods[0].Kseg1MMIOBases) != 1 || mods[0].Kseg1MMIOBases[0] != "0xAB000000" {
		t.Fatalf("unexpected MMIO bases: %+v", mods[0].Kseg1MMIOBases)
	}

	// Synthetic Program Block at 0x800 with valid b=0 checksum and header checksum
	blk := fw[0x800:0xC00]
	for i := range blk {
		blk[i] = 0
	}
	copy(blk[0x00:0x10], "Program Block")
	copy(blk[0x10:0x20], "KN24000009100000")
	copy(blk[0x20:0x28], "04/12/06")
	binary.BigEndian.PutUint32(blk[0x1D0:0x1D4], 0x00150000)
	binary.BigEndian.PutUint32(blk[0x310:0x314], 0x00002000)
	b0sum := sumWords32BE(fw[0x2000:0x4000])
	binary.BigEndian.PutUint32(blk[0x110:0x114], b0sum)
	hdrSum := sumWords32BE(blk[0:0x3FC])
	binary.BigEndian.PutUint32(blk[0x3FC:0x400], hdrSum)

	pbs, err := ParseProgramBlocks(fw)
	if err != nil {
		t.Fatalf("ParseProgramBlocks failed: %v", err)
	}
	if pbs[0].HeaderMatch != "sum32BE" || !pbs[0].Blocks[0].MatchSum32BE {
		t.Fatalf("expected header and block 0 checksums to pass, got hdr=%s b0=%v", pbs[0].HeaderMatch, pbs[0].Blocks[0].MatchSum32BE)
	}
}
