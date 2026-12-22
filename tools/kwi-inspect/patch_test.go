package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func execMIPSELUnalignedStore(mem []byte, addr uint32, val uint32, swr bool) {
	wordAddr := addr &^ 3
	byteOff := addr & 3
	if swr {
		// SWR rt, offset(base): stores least-significant bytes starting at addr up to word end.
		n := 4 - byteOff
		for i := uint32(0); i < n; i++ {
			mem[wordAddr+byteOff+i] = byte(val >> (i * 8))
		}
	} else {
		// SWL rt, offset(base): stores most-significant bytes ending at addr down to word start.
		n := byteOff + 1
		for i := uint32(0); i < n; i++ {
			mem[wordAddr+i] = byte(val >> ((3 - byteOff + i) * 8))
		}
	}
}

func TestPatchInsnsWriteDOOMAllAlignments(t *testing.T) {
	if test1PatchInsns[1] != 0x3c034d4f || test1PatchInsns[2] != 0x34634f44 {
		t.Fatalf("unexpected immediate encoding for DOOM")
	}
	if test1PatchInsns[3] != 0xb8830000 || test1PatchInsns[5] != 0xa8830003 {
		t.Fatalf("unexpected swr/swl encoding")
	}
	val := uint32(0x4d4f<<16 | 0x4f44)
	for align := uint32(0); align < 4; align++ {
		mem := bytes.Repeat([]byte{0xAA}, 16)
		addr := 4 + align
		execMIPSELUnalignedStore(mem, addr, val, true)    // swr $v1, 0($a0)
		execMIPSELUnalignedStore(mem, addr+3, val, false) // swl $v1, 3($a0)

		got := string(mem[addr : addr+4])
		if got != "DOOM" {
			t.Fatalf("align=%d: got %q, want %q", align, got, "DOOM")
		}
		for i := uint32(0); i < uint32(len(mem)); i++ {
			if i >= addr && i < addr+4 {
				continue
			}
			if mem[i] != 0xAA {
				t.Fatalf("align=%d: clobbered sentinel byte at %d: 0x%02X", align, i, mem[i])
			}
		}
	}
}

func TestRecomputeProgramBlocks(t *testing.T) {
	fw := make([]byte, 0x4000)
	for i, off := range ProgramBlockOffsets {
		blk := fw[off : off+0x400]
		copy(blk[0x00:0x0D], "Program Block")
		copy(blk[0x10:0x20], "KN24000009100000")
		copy(blk[0x20:0x28], "04/12/06")
		binary.BigEndian.PutUint32(blk[0x1D0:0x1D4], 0x00150000)
		binary.BigEndian.PutUint32(blk[0x310:0x314], 0x1000)
		binary.BigEndian.PutUint32(blk[0x314:0x318], 0x1000)
		blk[0x250] = 1
		blk[0x251] = 1
		if i == 2 || i == 3 {
			blk[0x29] = 2
		}
	}
	binary.BigEndian.PutUint32(fw[0x2000:0x2004], 0x12345678)
	binary.BigEndian.PutUint32(fw[0x3000:0x3004], 0xCAFEBABE)

	if err := RecomputeProgramBlocks(fw); err != nil {
		t.Fatalf("RecomputeProgramBlocks: %v", err)
	}
	pbs, err := ParseProgramBlocks(fw)
	if err != nil {
		t.Fatalf("ParseProgramBlocks: %v", err)
	}
	for _, pb := range pbs {
		if pb.HeaderMatch != "sum32BE" {
			t.Fatalf("block %d header match=%s, want sum32BE", pb.Index, pb.HeaderMatch)
		}
		if !pb.Blocks[0].MatchSum32BE || !pb.Blocks[1].MatchSum32BE {
			t.Fatalf("block %d payload checksum mismatch", pb.Index)
		}
	}

	// Mutate payload and verify recompute fixes both header and block checksums.
	fw[0x2004] = 0xFF
	pbs, err = ParseProgramBlocks(fw)
	if err != nil {
		t.Fatalf("ParseProgramBlocks after mutate: %v", err)
	}
	if pbs[0].Blocks[0].MatchSum32BE {
		t.Fatal("expected block 0 checksum mismatch after mutation")
	}
	if err := RecomputeProgramBlocks(fw); err != nil {
		t.Fatalf("RecomputeProgramBlocks after mutate: %v", err)
	}
	pbs, err = ParseProgramBlocks(fw)
	if err != nil {
		t.Fatalf("ParseProgramBlocks after recompute: %v", err)
	}
	for _, pb := range pbs {
		if pb.HeaderMatch != "sum32BE" || !pb.Blocks[0].MatchSum32BE {
			t.Fatalf("block %d failed after recompute", pb.Index)
		}
	}
}

func TestApplyTest1PlatformPatchErrors(t *testing.T) {
	fw := make([]byte, test1FwSize)
	if err := applyTest1PlatformPatch("KN24", fw); err == nil {
		t.Fatal("expected error on mismatched instructions")
	}

	for i, insn := range test1OrigInsns {
		binary.LittleEndian.PutUint32(fw[test1CodeOffset+i*4:], insn)
	}
	if err := applyTest1PlatformPatch("KN24", fw); err == nil {
		t.Fatal("expected error on missing strings")
	}
}
