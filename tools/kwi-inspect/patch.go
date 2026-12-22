package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
)

const (
	test1CodeOffset = 0x4F10C8
	test1FwSize     = 21964800
)

var test1OrigInsns = [6]uint32{
	0x2465000c, // addiu $a1, $v1, 12
	0x34060004, // ori   $a2, $0, 4
	0x0e0c0cfb, // jal   0x083033ec (memcpy)
	0x8c840008, // lw    $a0, 8($a0)
	0x0a44043c, // j     0x091010f0
	0x00000000, // nop
}

// Replace the memcpy call with an alignment-safe inline store of "DOOM" (0x4D4F4F44 LE).
var test1PatchInsns = [6]uint32{
	0x8c840008, // lw    $a0, 8($a0)
	0x3c034d4f, // lui   $v1, 0x4d4f
	0x34634f44, // ori   $v1, $v1, 0x4f44
	0xb8830000, // swr   $v1, 0($a0)
	0x0a44043c, // j     0x091010f0
	0xa8830003, // swl   $v1, 3($a0) (delay slot)
}

type stringPatch struct {
	oldStr string
	newStr string
}

var test1StringPatches = []stringPatch{
	{"2004 KENWOOD CORPORATION", "2004 SUBAROM CUSTOM CODE"},
	{"Bitte eine Karten-DVD einlegen.", "SubaROM OK! Karten-DVD einlegen"},
	{"DVD-KARTE Lesefehler", "SubaROM OK! Kein Map"},
	{"Lesefehler Karten-DVD", "SubaROM OK! Test-Disk"},
	{"Die eingelegte Disk ist keine Karten-DVD.", "SubaROM OK! Test-DVD (keine Karten-DVD!)."},
}

// PatchTest1KWI applies the minimal custom-code and UI-string test patch to both platforms
// inside a DENSO LOADING.KWI container, recomputes Program Block checksums, and self-verifies.
func PatchTest1KWI(orig []byte) ([]byte, error) {
	buf := bytes.Clone(orig)
	kwi, err := ParseKWI(buf)
	if err != nil {
		return nil, fmt.Errorf("parse input KWI: %w", err)
	}
	if len(kwi.Platforms) != 2 {
		return nil, fmt.Errorf("expected 2 platforms, got %d", len(kwi.Platforms))
	}

	for _, p := range kwi.Platforms {
		if p.FwSize != test1FwSize {
			return nil, fmt.Errorf("platform %s unexpected fw size %d (expected %d)", p.Name, p.FwSize, test1FwSize)
		}
		fw := buf[p.FwOffset : p.FwOffset+p.FwSize]
		if err := applyTest1PlatformPatch(p.Name, fw); err != nil {
			return nil, err
		}
		if err := RecomputeProgramBlocks(fw); err != nil {
			return nil, fmt.Errorf("platform %s recompute progblocks: %w", p.Name, err)
		}
	}

	// Self-verify outer container and every Program Block header + flash block checksum.
	verified, err := ParseKWI(buf)
	if err != nil {
		return nil, fmt.Errorf("self-verify ParseKWI failed: %w", err)
	}
	for _, p := range verified.Platforms {
		fw := buf[p.FwOffset : p.FwOffset+p.FwSize]
		blocks, err := ParseProgramBlocks(fw)
		if err != nil {
			return nil, fmt.Errorf("self-verify ParseProgramBlocks (%s): %w", p.Name, err)
		}
		for _, pb := range blocks {
			if pb.HeaderMatch != "sum32BE" {
				return nil, fmt.Errorf("self-verify (%s) block header %d match=%s", p.Name, pb.Index, pb.HeaderMatch)
			}
			inRange, passed := 0, 0
			for _, e := range pb.Blocks {
				if e.InRange {
					inRange++
					if e.MatchSum32BE {
						passed++
					}
				}
			}
			if inRange != 32 || passed != 32 {
				return nil, fmt.Errorf("self-verify (%s) block header %d passed %d/%d", p.Name, pb.Index, passed, inRange)
			}
		}
	}
	return buf, nil
}

func applyTest1PlatformPatch(name string, fw []byte) error {
	if test1CodeOffset+len(test1OrigInsns)*4 > len(fw) {
		return fmt.Errorf("platform %s firmware too small for code patch", name)
	}
	for i, want := range test1OrigInsns {
		got := binary.LittleEndian.Uint32(fw[test1CodeOffset+i*4:])
		if got != want {
			return fmt.Errorf("platform %s instruction mismatch at fw+0x%X: got 0x%08X, want 0x%08X",
				name, test1CodeOffset+i*4, got, want)
		}
	}
	stringOffsets := make([]int, len(test1StringPatches))
	for i, sp := range test1StringPatches {
		if len(sp.oldStr) != len(sp.newStr) {
			return fmt.Errorf("string length mismatch: %q (%d) vs %q (%d)", sp.oldStr, len(sp.oldStr), sp.newStr, len(sp.newStr))
		}
		oldBytes := []byte(sp.oldStr)
		count := bytes.Count(fw, oldBytes)
		if count != 1 {
			return fmt.Errorf("platform %s expected exactly 1 occurrence of %q, found %d", name, sp.oldStr, count)
		}
		stringOffsets[i] = bytes.Index(fw, oldBytes)
	}
	for i, insn := range test1PatchInsns {
		binary.LittleEndian.PutUint32(fw[test1CodeOffset+i*4:], insn)
	}
	for i, sp := range test1StringPatches {
		copy(fw[stringOffsets[i]:stringOffsets[i]+len(sp.newStr)], sp.newStr)
	}
	return nil
}

// RecomputeProgramBlocks updates all 32 in-range flash block sum32BE checksums and the
// header sum32BE checksum for all 4 redundant Program Block headers in fw.
func RecomputeProgramBlocks(fw []byte) error {
	if len(fw) < 0x1800 {
		return fmt.Errorf("firmware too small (%d bytes) for Program Blocks", len(fw))
	}
	for _, off := range ProgramBlockOffsets {
		blk := fw[off : off+0x400]
		cumOff := 0x2000
		for b := 0; b < 32; b++ {
			blkSize := binary.BigEndian.Uint32(blk[0x310+b*4 : 0x314+b*4])
			if blkSize > 0 && cumOff+int(blkSize) <= len(fw) {
				sum := sumWords32BE(fw[cumOff : cumOff+int(blkSize)])
				binary.BigEndian.PutUint32(blk[0x110+b*4:0x114+b*4], sum)
			}
			cumOff += int(blkSize)
		}
		hdrSum := sumWords32BE(blk[0x000:0x3FC])
		binary.BigEndian.PutUint32(blk[0x3FC:0x400], hdrSum)
	}
	return nil
}

func runPatchTest1(orig []byte, outPath string) error {
	if strings.HasSuffix(strings.ToLower(outPath), ".iso") {
		return fmt.Errorf("refusing to write KWI patch to .iso path: %s", outPath)
	}
	patched, err := PatchTest1KWI(orig)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(outPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(patched)
	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(outPath)
		return writeErr
	}
	if closeErr != nil {
		_ = os.Remove(outPath)
		return closeErr
	}
	fmt.Printf("Wrote patched LOADING.KWI: %s (%d bytes, 2 platforms self-verified)\n", outPath, len(patched))
	return nil
}
