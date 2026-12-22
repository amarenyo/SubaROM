package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
)

const (
	test2PayloadFwOffset = 0x02B2000 // Inside uniform-0xFF block b=03 (KSEG0 0x80400000)
	test2PayloadMaxSize  = 0x20000   // 128 KB max payload before backup buf at 0x80420000
	test2VersionHookOff  = 0x0D346FC // VA 0x49E036FC (identical in KN24 & KN26)
	test2TrampFwOffset   = 0x0D35A80 // VA 0x49E04A80 (uniform-0xFF slack in 0x49E00000)
	test2TrampRegionSize = 0xC0      // 192 bytes reserved for trampoline (160 B used)
	test2PinHookKN24Off  = 0x0FBB310 // Enter Diag PIN compare call site in KN24
	test2PinHookKN26Off  = 0x0FBB320 // Enter Diag PIN compare call site in KN26
)

var test2OrigVerInsns = [2]uint32{
	0x8C2F6818, // lw    $t7, 0x6818($at)
	0x26311EF4, // addiu $s1, $s1, 0x1EF4
}

var test2PatchVerInsns = [2]uint32{
	0x0E7812A0, // jal   0x49E04A80 (trampoline)
	0x26311EF4, // addiu $s1, $s1, 0x1EF4 (delay slot)
}

var test2OrigPinInsns = [5]uint32{
	0x03C02825, // or    $a1, $fp, $zero
	0x26460004, // addiu $a2, $s2, 4
	0x26671A8E, // addiu $a3, $s3, 0x1A8E
	0x0F101B75, // jal   0x4C406DD4
	0x00604025, // or    $t0, $v1, $zero
}

var test2PatchPinInsns = [5]uint32{
	0x26460004, // addiu $a2, $s2, 4
	0x26671A8E, // addiu $a3, $s3, 0x1A8E
	0x3C198040, // lui   $t9, 0x8040
	0x0320F809, // jalr  $ra, $t9 (0x80400000 = entry_pin_hook)
	0x03C02825, // or    $a1, $fp, $zero (delay slot)
}

var test2StringPatches = []stringPatch{
	{"2004 KENWOOD CORPORATION", "2004 SUBAROM TEST 2 DOOM"},
	{"Enter Diag PIN...", "PIN 014220/666666"},
	{"Bitte eine Karten-DVD einlegen.", "SubaROM T2! Karten-DVD einlegen"},
}

func mipsSW(rt uint32, off int16) uint32 {
	return 0xAC000000 | (29 << 21) | (rt << 16) | uint32(uint16(off))
}

func mipsLW(rt uint32, off int16) uint32 {
	return 0x8C000000 | (29 << 21) | (rt << 16) | uint32(uint16(off))
}

// buildVersionTrampoline builds the register-preserving trampoline placed at
// fw+0x0D35A80 (VA 0x49E04A80) that invokes entry_version_hook (0x80400008),
// stores its return value in $t7, and restores all saved caller registers.
func buildVersionTrampoline() []uint32 {
	savedRegs := []uint32{
		31, 2, 3, // $ra, $v0, $v1
		4, 5, 6, 7, // $a0..$a3
		8, 9, 10, 11, 12, 13, 14, // $t0..$t6
		24, 25, // $t8, $t9 (16 regs total = 64 bytes)
	}
	insns := make([]uint32, 0, 1+len(savedRegs)*2+7)
	insns = append(insns, 0x27BDFFC0) // addiu $sp, $sp, -64
	for i, reg := range savedRegs {
		insns = append(insns, mipsSW(reg, int16(60-i*4)))
	}
	insns = append(insns,
		0x3C198040, // lui  $t9, 0x8040
		0x37390008, // ori  $t9, $t9, 0x0008 (entry_version_hook)
		0x0320F809, // jalr $ra, $t9
		0x00000000, // nop
		0x00407825, // or   $t7, $v0, $zero
	)
	for i, reg := range savedRegs {
		insns = append(insns, mipsLW(reg, int16(60-i*4)))
	}
	insns = append(insns,
		0x03E00008, // jr    $ra
		0x27BD0040, // addiu $sp, $sp, 64 (delay slot)
	)
	return insns
}

func test2PinHookOffset(platformName string) (int, error) {
	switch platformName {
	case "KN24":
		return test2PinHookKN24Off, nil
	case "KN26":
		return test2PinHookKN26Off, nil
	default:
		return 0, fmt.Errorf("unsupported platform %q for test2 pin hook (expected KN24 or KN26)", platformName)
	}
}

func verifyAllFF(region []byte, label string) error {
	for i, b := range region {
		if b != 0xFF {
			return fmt.Errorf("%s not empty at +0x%X (got 0x%02X, want 0xFF)", label, i, b)
		}
	}
	return nil
}

// PatchTest2KWI injects the freestanding Test 2 MIPSEL payload into block b=03,
// installs the VERSION and Enter Diag PIN hooks plus UI strings in both KN24 and
// KN26, recomputes all Program Block checksums, and self-verifies the output.
func PatchTest2KWI(orig []byte, payload []byte) ([]byte, error) {
	if len(payload) < 16 || len(payload) > test2PayloadMaxSize || len(payload)%4 != 0 {
		return nil, fmt.Errorf("invalid payload size %d (must be 16..%d bytes and 4-byte aligned)", len(payload), test2PayloadMaxSize)
	}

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
		if err := applyTest2PlatformPatch(p.Name, fw, payload); err != nil {
			return nil, err
		}
		if err := RecomputeProgramBlocks(fw); err != nil {
			return nil, fmt.Errorf("platform %s recompute progblocks: %w", p.Name, err)
		}
	}

	if err := verifyPatchedKWI(buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func applyTest2PlatformPatch(name string, fw []byte, payload []byte) error {
	tramp := buildVersionTrampoline()
	if len(tramp)*4 > test2TrampRegionSize {
		return fmt.Errorf("trampoline size %d exceeds reserved %d bytes", len(tramp)*4, test2TrampRegionSize)
	}
	pinOff, err := test2PinHookOffset(name)
	if err != nil {
		return err
	}

	// Pre-check all bounds, empty regions, original instructions, and unique strings before mutating.
	if test2PayloadFwOffset+len(payload) > len(fw) {
		return fmt.Errorf("platform %s firmware too small for payload", name)
	}
	if test2VersionHookOff+len(test2OrigVerInsns)*4 > len(fw) {
		return fmt.Errorf("platform %s firmware too small for version hook", name)
	}
	if test2TrampFwOffset+test2TrampRegionSize > len(fw) {
		return fmt.Errorf("platform %s firmware too small for trampoline", name)
	}
	if pinOff+len(test2OrigPinInsns)*4 > len(fw) {
		return fmt.Errorf("platform %s firmware too small for pin hook", name)
	}

	if err := verifyAllFF(fw[test2PayloadFwOffset:test2PayloadFwOffset+len(payload)], fmt.Sprintf("%s b=03 payload region", name)); err != nil {
		return err
	}
	if err := verifyAllFF(fw[test2TrampFwOffset:test2TrampFwOffset+test2TrampRegionSize], fmt.Sprintf("%s trampoline slack", name)); err != nil {
		return err
	}

	for i, want := range test2OrigVerInsns {
		got := binary.LittleEndian.Uint32(fw[test2VersionHookOff+i*4:])
		if got != want {
			return fmt.Errorf("platform %s VERSION hook mismatch at fw+0x%X: got 0x%08X, want 0x%08X",
				name, test2VersionHookOff+i*4, got, want)
		}
	}
	for i, want := range test2OrigPinInsns {
		got := binary.LittleEndian.Uint32(fw[pinOff+i*4:])
		if got != want {
			return fmt.Errorf("platform %s PIN hook mismatch at fw+0x%X: got 0x%08X, want 0x%08X",
				name, pinOff+i*4, got, want)
		}
	}

	stringOffsets := make([]int, len(test2StringPatches))
	for i, sp := range test2StringPatches {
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

	// Apply patches after all validations pass.
	copy(fw[test2PayloadFwOffset:test2PayloadFwOffset+len(payload)], payload)
	for i, insn := range tramp {
		binary.LittleEndian.PutUint32(fw[test2TrampFwOffset+i*4:], insn)
	}
	for i, insn := range test2PatchVerInsns {
		binary.LittleEndian.PutUint32(fw[test2VersionHookOff+i*4:], insn)
	}
	for i, insn := range test2PatchPinInsns {
		binary.LittleEndian.PutUint32(fw[pinOff+i*4:], insn)
	}
	for i, sp := range test2StringPatches {
		copy(fw[stringOffsets[i]:stringOffsets[i]+len(sp.newStr)], sp.newStr)
	}
	return nil
}

func verifyPatchedKWI(buf []byte) error {
	verified, err := ParseKWI(buf)
	if err != nil {
		return fmt.Errorf("self-verify ParseKWI failed: %w", err)
	}
	for _, p := range verified.Platforms {
		fw := buf[p.FwOffset : p.FwOffset+p.FwSize]
		blocks, err := ParseProgramBlocks(fw)
		if err != nil {
			return fmt.Errorf("self-verify ParseProgramBlocks (%s): %w", p.Name, err)
		}
		for _, pb := range blocks {
			if pb.HeaderMatch != "sum32BE" {
				return fmt.Errorf("self-verify (%s) block header %d match=%s", p.Name, pb.Index, pb.HeaderMatch)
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
				return fmt.Errorf("self-verify (%s) block header %d passed %d/%d", p.Name, pb.Index, passed, inRange)
			}
		}
	}
	return nil
}

func runPatchTest2(orig []byte, payloadPath, outPath string) error {
	if strings.HasSuffix(strings.ToLower(outPath), ".iso") {
		return fmt.Errorf("refusing to write KWI patch to .iso path: %s", outPath)
	}
	payload, err := os.ReadFile(payloadPath)
	if err != nil {
		return fmt.Errorf("read payload %s: %w", payloadPath, err)
	}
	patched, err := PatchTest2KWI(orig, payload)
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
	fmt.Printf("Wrote patched Test 2 LOADING.KWI: %s (%d bytes, payload=%d bytes, 2 platforms self-verified)\n",
		outPath, len(patched), len(payload))
	return nil
}
