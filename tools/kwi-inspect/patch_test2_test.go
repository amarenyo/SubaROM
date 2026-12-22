package main

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"testing"
)

func makeSyntheticTest2FW(t *testing.T, name string) []byte {
	t.Helper()
	fw := make([]byte, test1FwSize)
	// Fill payload and trampoline regions with 0xFF.
	for i := test2PayloadFwOffset; i < test2PayloadFwOffset+test2PayloadMaxSize; i++ {
		fw[i] = 0xFF
	}
	for i := test2TrampFwOffset; i < test2TrampFwOffset+test2TrampRegionSize; i++ {
		fw[i] = 0xFF
	}
	// Populate valid Program Block headers (all 4 copies, 32 synthetic in-range blocks covering fw).
	for i, off := range ProgramBlockOffsets {
		blk := fw[off : off+0x400]
		copy(blk[0x00:0x0D], "Program Block")
		copy(blk[0x10:0x20], name+"000009100000")
		copy(blk[0x20:0x28], "04/12/06")
		binary.BigEndian.PutUint32(blk[0x1D0:0x1D4], 0x00150000)
		// Split (test1FwSize - 0x2000) across 32 flash blocks of equal aligned size.
		rem := test1FwSize - 0x2000
		each := (rem / 32) &^ 0x3
		for b := 0; b < 32; b++ {
			sz := each
			if b == 31 {
				sz = rem - each*31
			}
			binary.BigEndian.PutUint32(blk[0x310+b*4:0x314+b*4], uint32(sz))
			blk[0x250+b] = 1
		}
		if i == 2 || i == 3 {
			blk[0x29] = 2
		}
	}
	// Original hook instructions.
	for i, insn := range test2OrigVerInsns {
		binary.LittleEndian.PutUint32(fw[test2VersionHookOff+i*4:], insn)
	}
	pinOff, err := test2PinHookOffset(name)
	if err != nil {
		t.Fatal(err)
	}
	for i, insn := range test2OrigPinInsns {
		binary.LittleEndian.PutUint32(fw[pinOff+i*4:], insn)
	}
	// Unique UI strings.
	copy(fw[0x0050000:], test2StringPatches[0].oldStr)
	copy(fw[0x0050100:], test2StringPatches[1].oldStr)
	copy(fw[0x0050200:], test2StringPatches[2].oldStr)
	if err := RecomputeProgramBlocks(fw); err != nil {
		t.Fatal(err)
	}
	return fw
}

func TestBuildVersionTrampoline(t *testing.T) {
	tramp := buildVersionTrampoline()
	if len(tramp)*4 > test2TrampRegionSize {
		t.Fatalf("trampoline too big: %d bytes", len(tramp)*4)
	}
	if tramp[0] != 0x27BDFFC0 {
		t.Fatalf("prologue got 0x%08X, want 0x27BDFFC0", tramp[0])
	}
	if tramp[1] != 0xAFBF003C {
		t.Fatalf("save $ra got 0x%08X, want 0xAFBF003C", tramp[1])
	}
	if tramp[len(tramp)-2] != 0x03E00008 || tramp[len(tramp)-1] != 0x27BD0040 {
		t.Fatalf("epilogue mismatch: 0x%08X 0x%08X", tramp[len(tramp)-2], tramp[len(tramp)-1])
	}
}

func TestApplyTest2PlatformPatchValidAndErrors(t *testing.T) {
	payload := bytes.Repeat([]byte{0x11, 0x22, 0x33, 0x44}, 16) // 64 bytes

	for _, name := range []string{"KN24", "KN26"} {
		fw := makeSyntheticTest2FW(t, name)
		if err := applyTest2PlatformPatch(name, fw, payload); err != nil {
			t.Fatalf("%s valid patch failed: %v", name, err)
		}
		// Verify payload copy.
		if !bytes.Equal(fw[test2PayloadFwOffset:test2PayloadFwOffset+len(payload)], payload) {
			t.Fatalf("%s payload mismatch", name)
		}
		// Verify VERSION hook.
		for i, want := range test2PatchVerInsns {
			got := binary.LittleEndian.Uint32(fw[test2VersionHookOff+i*4:])
			if got != want {
				t.Fatalf("%s VERSION hook[%d]=0x%08X want 0x%08X", name, i, got, want)
			}
		}
		// Verify PIN hook.
		pinOff, _ := test2PinHookOffset(name)
		for i, want := range test2PatchPinInsns {
			got := binary.LittleEndian.Uint32(fw[pinOff+i*4:])
			if got != want {
				t.Fatalf("%s PIN hook[%d]=0x%08X want 0x%08X", name, i, got, want)
			}
		}
		// Verify strings replaced.
		for _, sp := range test2StringPatches {
			if bytes.Count(fw, []byte(sp.newStr)) != 1 {
				t.Fatalf("%s missing patched string %q", name, sp.newStr)
			}
		}
		// Verify RecomputeProgramBlocks passes ParseProgramBlocks.
		if err := RecomputeProgramBlocks(fw); err != nil {
			t.Fatalf("%s recompute: %v", name, err)
		}
		pbs, err := ParseProgramBlocks(fw)
		if err != nil {
			t.Fatalf("%s parse progblocks: %v", name, err)
		}
		if pbs[0].HeaderMatch != "sum32BE" {
			t.Fatalf("%s header mismatch: %s", name, pbs[0].HeaderMatch)
		}
	}

	// Error: non-0xFF in b=03 payload region.
	fwBad := makeSyntheticTest2FW(t, "KN24")
	fwBad[test2PayloadFwOffset+4] = 0x00
	if err := applyTest2PlatformPatch("KN24", fwBad, payload); err == nil {
		t.Fatal("expected error for non-0xFF payload region")
	}

	// Error: non-0xFF in trampoline slack.
	fwBad = makeSyntheticTest2FW(t, "KN24")
	fwBad[test2TrampFwOffset+12] = 0xAA
	if err := applyTest2PlatformPatch("KN24", fwBad, payload); err == nil {
		t.Fatal("expected error for non-0xFF trampoline slack")
	}

	// Error: VERSION instruction mismatch.
	fwBad = makeSyntheticTest2FW(t, "KN24")
	binary.LittleEndian.PutUint32(fwBad[test2VersionHookOff:], 0x00000000)
	if err := applyTest2PlatformPatch("KN24", fwBad, payload); err == nil {
		t.Fatal("expected error for VERSION hook mismatch")
	}

	// Error: PIN instruction mismatch (also ensures no mutation happened beforehand).
	fwBad = makeSyntheticTest2FW(t, "KN26")
	binary.LittleEndian.PutUint32(fwBad[test2PinHookKN26Off:], 0x00000000)
	if err := applyTest2PlatformPatch("KN26", fwBad, payload); err == nil {
		t.Fatal("expected error for PIN hook mismatch")
	}
	if fwBad[test2PayloadFwOffset] != 0xFF {
		t.Fatal("payload region was mutated despite pre-check failure")
	}

	// Error: invalid payload size / alignment.
	if _, err := PatchTest2KWI(nil, make([]byte, 8)); err == nil {
		t.Fatal("expected error for short payload")
	}
	if _, err := PatchTest2KWI(nil, make([]byte, 17)); err == nil {
		t.Fatal("expected error for unaligned payload")
	}
	if _, err := PatchTest2KWI(nil, make([]byte, test2PayloadMaxSize+4)); err == nil {
		t.Fatal("expected error for oversized payload")
	}

	// Error: refuse .iso output path.
	if err := runPatchTest2(nil, filepath.Join(t.TempDir(), "missing.bin"), filepath.Join(t.TempDir(), "out.iso")); err == nil {
		t.Fatal("expected error refusing .iso output path")
	}
}
