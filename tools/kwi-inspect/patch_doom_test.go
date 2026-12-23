package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"path/filepath"
	"testing"
)

func makeSyntheticDoomFW(t *testing.T, name string) []byte {
	t.Helper()
	fw := makeSyntheticTest2FW(t, name)
	// Fill DOOM payload region & all WAD chunk regions with 0xFF.
	for i := doomPayloadFwOffset; i < doomPayloadFwOffset+doomPayloadMaxSize; i++ {
		fw[i] = 0xFF
	}
	for _, reg := range doomWadRegions {
		for i := reg.fwOffset; i < reg.fwOffset+reg.size; i++ {
			fw[i] = 0xFF
		}
	}
	// Replace test2 strings with original doom string baselines (same strings).
	if err := RecomputeProgramBlocks(fw); err != nil {
		t.Fatal(err)
	}
	return fw
}

func TestSplitAndVerifyMultiChunkSWAD(t *testing.T) {
	// Synthesize pseudo-random incompressible data > WAD_CHUNK0 (1.436 MB) so it splits across 2 chunks.
	wad := make([]byte, 1900*1024)
	var x uint32 = 0x9E3779B9
	for i := range wad {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		wad[i] = byte(x)
	}

	comp, err := compressWAD(wad)
	if err != nil {
		t.Fatalf("compressWAD: %v", err)
	}
	chunks, err := splitWADChunks(comp)
	if err != nil {
		t.Fatalf("splitWADChunks: %v", err)
	}
	if len(chunks) < 2 {
		t.Fatalf("expected multi-chunk split, got %d chunk(s) (comp=%d bytes)", len(chunks), len(comp))
	}

	payload := bytes.Repeat([]byte{0xDE, 0xAD, 0xBE, 0xEF}, 64)
	fw := makeSyntheticDoomFW(t, "KN24")
	wantCRC := crc32.ChecksumIEEE(wad)
	hdr := encodeSWADHeader(uint32(len(wad)), wantCRC, uint32(len(comp)), chunks)

	if err := applyDoomPlatformPatch("KN24", fw, payload, hdr, chunks); err != nil {
		t.Fatalf("applyDoomPlatformPatch: %v", err)
	}
	if err := verifyEmbeddedSWAD("KN24", fw, wad, wantCRC); err != nil {
		t.Fatalf("verifyEmbeddedSWAD: %v", err)
	}
	if err := RecomputeProgramBlocks(fw); err != nil {
		t.Fatalf("RecomputeProgramBlocks: %v", err)
	}
	pbs, err := ParseProgramBlocks(fw)
	if err != nil {
		t.Fatalf("ParseProgramBlocks: %v", err)
	}
	if pbs[0].HeaderMatch != "sum32BE" {
		t.Fatalf("header checksum match=%s", pbs[0].HeaderMatch)
	}
	// Verify patched strings exist.
	for _, sp := range doomStringPatches {
		if bytes.Count(fw, []byte(sp.newStr)) != 1 {
			t.Fatalf("missing patched string %q", sp.newStr)
		}
	}
}

func TestDoomPatchRejectsDirtyAndBadArgs(t *testing.T) {
	wad := []byte("IWAD-SYNTHETIC-TEST-PAYLOAD-1234567890")
	comp, err := compressWAD(wad)
	if err != nil {
		t.Fatal(err)
	}
	chunks, err := splitWADChunks(comp)
	if err != nil {
		t.Fatal(err)
	}
	hdr := encodeSWADHeader(uint32(len(wad)), crc32.ChecksumIEEE(wad), uint32(len(comp)), chunks)
	payload := bytes.Repeat([]byte{1, 2, 3, 4}, 16)

	// Dirty SWAD header region must fail without mutating payload region.
	fw := makeSyntheticDoomFW(t, "KN26")
	fw[doomWadRegions[0].fwOffset+8] = 0x42
	if err := applyDoomPlatformPatch("KN26", fw, payload, hdr, chunks); err == nil {
		t.Fatal("expected error for non-0xFF SWAD header region")
	}
	if fw[doomPayloadFwOffset] != 0xFF {
		t.Fatal("payload region mutated despite failed pre-check")
	}

	// Dirty chunk 0 region must fail.
	fw = makeSyntheticDoomFW(t, "KN24")
	fw[chunks[0].fwOffset+2] = 0x00
	if err := applyDoomPlatformPatch("KN24", fw, payload, hdr, chunks); err == nil {
		t.Fatal("expected error for non-0xFF SWAD chunk region")
	}

	// Bad PIN hook opcode must fail.
	fw = makeSyntheticDoomFW(t, "KN26")
	binary.LittleEndian.PutUint32(fw[test2PinHookKN26Off:], 0x12345678)
	if err := applyDoomPlatformPatch("KN26", fw, payload, hdr, chunks); err == nil {
		t.Fatal("expected error for PIN hook mismatch")
	}

	// Refuse invalid payload sizes & .iso output path.
	if _, err := PatchDoomKWI(nil, make([]byte, 12), wad); err == nil {
		t.Fatal("expected error for short payload")
	}
	if _, err := PatchDoomKWI(nil, make([]byte, 21), wad); err == nil {
		t.Fatal("expected error for unaligned payload")
	}
	if _, err := PatchDoomKWI(nil, make([]byte, doomPayloadMaxSize+4), wad); err == nil {
		t.Fatal("expected error for oversized payload")
	}
	if err := runPatchDoom(nil, filepath.Join(t.TempDir(), "a.bin"), filepath.Join(t.TempDir(), "a.wad"), filepath.Join(t.TempDir(), "out.iso")); err == nil {
		t.Fatal("expected error refusing .iso output path")
	}
}
