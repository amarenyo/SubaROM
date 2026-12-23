package main

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"strings"
)

const (
	doomPayloadFwOffset = 0x02B2000 // Inside uniform-0xFF block b=03 (KSEG0 0x80400000)
	doomPayloadMaxSize  = 0x0E8000  // 928 KB (fw+0x02B2000..0x039A000)

	doomSwadMagic      = 0x44415753 // "SWAD" LE
	doomSwadHeaderSize = 52         // 5*4 + 4*8 = 52 bytes
	doomFwToKseg0Base  = 0x8014E000 // KSEG0 = 0x80000000 + fwOff + 0x0014E000
	doomMaxWadRawSize  = 0x00440000 // 4.25 MB safety limit
)

type wadRegion struct {
	label    string
	fwOffset int
	size     int
}

// Verified uniform-0xFF regions identical in both KN24 and KN26 (0 non-0xFF bytes).
var doomWadRegions = []wadRegion{
	{label: "WAD_CHUNK0", fwOffset: 0x057F000, size: 0x167000}, // 1,436 KB (KSEG0 0x806CD000)
	{label: "WAD_CHUNK1", fwOffset: 0x03B8000, size: 0x138000}, // 1,248 KB (KSEG0 0x80506000)
	{label: "WAD_CHUNK2", fwOffset: 0x0A92000, size: 0x12D000}, // 1,204 KB (KSEG0 0x80BE0000)
}

var doomStringPatches = []stringPatch{
	{"2004 KENWOOD CORPORATION", "2004 SUBAROM DOOM  PORT "},
	{"Enter Diag PIN...", "PIN 014220/666666"},
	{"Bitte eine Karten-DVD einlegen.", "SubaROM DOOM! Karten-DVD einleg"},
}

type swadChunk struct {
	fwOffset int
	addr     uint32
	data     []byte
}

func compressWAD(wadBytes []byte) ([]byte, error) {
	if len(wadBytes) == 0 || len(wadBytes) > doomMaxWadRawSize {
		return nil, fmt.Errorf("invalid WAD size %d (must be 1..%d bytes)", len(wadBytes), doomMaxWadRawSize)
	}
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(wadBytes); err != nil {
		_ = w.Close()
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func splitWADChunks(comp []byte) ([]swadChunk, error) {
	rem := comp
	chunks := make([]swadChunk, 0, len(doomWadRegions))
	for i, reg := range doomWadRegions {
		if len(rem) == 0 {
			break
		}
		off := reg.fwOffset
		capBytes := reg.size
		if i == 0 {
			// Reserve 4-byte aligned SWAD header at the start of WAD_CHUNK0.
			hdrRes := (doomSwadHeaderSize + 3) &^ 3
			off += hdrRes
			capBytes -= hdrRes
		}
		if capBytes <= 0 {
			return nil, fmt.Errorf("region %s too small", reg.label)
		}
		take := len(rem)
		if take > capBytes {
			take = capBytes
		}
		chunks = append(chunks, swadChunk{
			fwOffset: off,
			addr:     uint32(doomFwToKseg0Base + off),
			data:     rem[:take],
		})
		rem = rem[take:]
	}
	if len(rem) > 0 {
		return nil, fmt.Errorf("compressed WAD exceeds available 0xFF regions by %d bytes", len(rem))
	}
	return chunks, nil
}

func encodeSWADHeader(rawSize, rawCRC32, compSize uint32, chunks []swadChunk) []byte {
	hdr := make([]byte, doomSwadHeaderSize)
	binary.LittleEndian.PutUint32(hdr[0:4], doomSwadMagic)
	binary.LittleEndian.PutUint32(hdr[4:8], rawSize)
	binary.LittleEndian.PutUint32(hdr[8:12], rawCRC32)
	binary.LittleEndian.PutUint32(hdr[12:16], compSize)
	binary.LittleEndian.PutUint32(hdr[16:20], uint32(len(chunks)))
	for i, ch := range chunks {
		base := 20 + i*8
		binary.LittleEndian.PutUint32(hdr[base:base+4], ch.addr)
		binary.LittleEndian.PutUint32(hdr[base+4:base+8], uint32(len(ch.data)))
	}
	return hdr
}

func verifyEmbeddedSWAD(name string, fw []byte, wantWAD []byte, wantCRC uint32) error {
	baseOff := doomWadRegions[0].fwOffset
	if baseOff+doomSwadHeaderSize > len(fw) {
		return fmt.Errorf("%s SWAD header OOB", name)
	}
	hdr := fw[baseOff : baseOff+doomSwadHeaderSize]
	magic := binary.LittleEndian.Uint32(hdr[0:4])
	rawSize := binary.LittleEndian.Uint32(hdr[4:8])
	rawCRC := binary.LittleEndian.Uint32(hdr[8:12])
	compSize := binary.LittleEndian.Uint32(hdr[12:16])
	numChunks := binary.LittleEndian.Uint32(hdr[16:20])

	if magic != doomSwadMagic {
		return fmt.Errorf("%s bad SWAD magic 0x%08X", name, magic)
	}
	if int(rawSize) != len(wantWAD) || rawCRC != wantCRC {
		return fmt.Errorf("%s SWAD metadata mismatch (size=%d crc=0x%08X)", name, rawSize, rawCRC)
	}
	if numChunks == 0 || numChunks > 4 {
		return fmt.Errorf("%s bad SWAD numChunks=%d", name, numChunks)
	}

	var comp bytes.Buffer
	for i := uint32(0); i < numChunks; i++ {
		base := 20 + int(i)*8
		addr := binary.LittleEndian.Uint32(hdr[base : base+4])
		sz := binary.LittleEndian.Uint32(hdr[base+4 : base+8])
		if addr < doomFwToKseg0Base {
			return fmt.Errorf("%s SWAD chunk %d invalid addr 0x%08X", name, i, addr)
		}
		fwOff := int(addr - doomFwToKseg0Base)
		if fwOff < 0 || fwOff+int(sz) > len(fw) {
			return fmt.Errorf("%s SWAD chunk %d OOB (fw+0x%X +%d)", name, i, fwOff, sz)
		}
		comp.Write(fw[fwOff : fwOff+int(sz)])
	}
	if uint32(comp.Len()) != compSize {
		return fmt.Errorf("%s SWAD compSize mismatch (%d != %d)", name, comp.Len(), compSize)
	}

	r := flate.NewReader(bytes.NewReader(comp.Bytes()))
	defer r.Close()
	got, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("%s SWAD inflate failed: %w", name, err)
	}
	if !bytes.Equal(got, wantWAD) {
		return fmt.Errorf("%s SWAD inflated payload mismatch (got %d bytes, want %d)", name, len(got), len(wantWAD))
	}
	if crc32.ChecksumIEEE(got) != wantCRC {
		return fmt.Errorf("%s SWAD CRC32 mismatch", name)
	}
	return nil
}

// PatchDoomKWI injects the freestanding DOOM MIPSEL payload into block b=03,
// compresses and splits DOOM1.WAD across verified uniform-0xFF regions via a
// SWAD descriptor, installs VERSION/PIN hooks and UI strings in both KN24 and
// KN26, recomputes all Program Block checksums, and self-verifies everything.
func PatchDoomKWI(orig, payload, wadBytes []byte) ([]byte, error) {
	if len(payload) < 16 || len(payload) > doomPayloadMaxSize || len(payload)%4 != 0 {
		return nil, fmt.Errorf("invalid DOOM payload size %d (must be 16..%d bytes and 4-byte aligned)", len(payload), doomPayloadMaxSize)
	}
	comp, err := compressWAD(wadBytes)
	if err != nil {
		return nil, err
	}
	chunks, err := splitWADChunks(comp)
	if err != nil {
		return nil, err
	}
	wantCRC := crc32.ChecksumIEEE(wadBytes)
	hdr := encodeSWADHeader(uint32(len(wadBytes)), wantCRC, uint32(len(comp)), chunks)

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
		if err := applyDoomPlatformPatch(p.Name, fw, payload, hdr, chunks); err != nil {
			return nil, err
		}
		if err := RecomputeProgramBlocks(fw); err != nil {
			return nil, fmt.Errorf("platform %s recompute progblocks: %w", p.Name, err)
		}
	}

	if err := verifyPatchedKWI(buf); err != nil {
		return nil, err
	}
	verified, err := ParseKWI(buf)
	if err != nil {
		return nil, err
	}
	for _, p := range verified.Platforms {
		fw := buf[p.FwOffset : p.FwOffset+p.FwSize]
		if err := verifyEmbeddedSWAD(p.Name, fw, wadBytes, wantCRC); err != nil {
			return nil, err
		}
	}
	return buf, nil
}

func applyDoomPlatformPatch(name string, fw, payload, swadHdr []byte, chunks []swadChunk) error {
	tramp := buildVersionTrampoline()
	if len(tramp)*4 > test2TrampRegionSize {
		return fmt.Errorf("trampoline size %d exceeds reserved %d bytes", len(tramp)*4, test2TrampRegionSize)
	}
	pinOff, err := test2PinHookOffset(name)
	if err != nil {
		return err
	}

	// Pre-check every bounds, 0xFF slack region, hook opcode, and unique string before mutating.
	if doomPayloadFwOffset+len(payload) > len(fw) {
		return fmt.Errorf("platform %s firmware too small for DOOM payload", name)
	}
	if test2VersionHookOff+len(test2OrigVerInsns)*4 > len(fw) {
		return fmt.Errorf("platform %s firmware too small for VERSION hook", name)
	}
	if test2TrampFwOffset+test2TrampRegionSize > len(fw) {
		return fmt.Errorf("platform %s firmware too small for trampoline", name)
	}
	if pinOff+len(test2OrigPinInsns)*4 > len(fw) {
		return fmt.Errorf("platform %s firmware too small for PIN hook", name)
	}

	if err := verifyAllFF(fw[doomPayloadFwOffset:doomPayloadFwOffset+len(payload)], fmt.Sprintf("%s b=03 DOOM payload region", name)); err != nil {
		return err
	}
	if err := verifyAllFF(fw[test2TrampFwOffset:test2TrampFwOffset+test2TrampRegionSize], fmt.Sprintf("%s trampoline slack", name)); err != nil {
		return err
	}
	hdrOff := doomWadRegions[0].fwOffset
	if hdrOff+len(swadHdr) > len(fw) {
		return fmt.Errorf("platform %s firmware too small for SWAD header", name)
	}
	if err := verifyAllFF(fw[hdrOff:hdrOff+len(swadHdr)], fmt.Sprintf("%s SWAD header region", name)); err != nil {
		return err
	}
	for i, ch := range chunks {
		if ch.fwOffset+len(ch.data) > len(fw) {
			return fmt.Errorf("platform %s firmware too small for SWAD chunk %d", name, i)
		}
		if err := verifyAllFF(fw[ch.fwOffset:ch.fwOffset+len(ch.data)], fmt.Sprintf("%s SWAD chunk %d", name, i)); err != nil {
			return err
		}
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

	stringOffsets := make([]int, len(doomStringPatches))
	for i, sp := range doomStringPatches {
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

	// Apply patches only after all validations pass.
	copy(fw[doomPayloadFwOffset:doomPayloadFwOffset+len(payload)], payload)
	copy(fw[hdrOff:hdrOff+len(swadHdr)], swadHdr)
	for _, ch := range chunks {
		copy(fw[ch.fwOffset:ch.fwOffset+len(ch.data)], ch.data)
	}
	for i, insn := range tramp {
		binary.LittleEndian.PutUint32(fw[test2TrampFwOffset+i*4:], insn)
	}
	for i, insn := range test2PatchVerInsns {
		binary.LittleEndian.PutUint32(fw[test2VersionHookOff+i*4:], insn)
	}
	for i, insn := range test2PatchPinInsns {
		binary.LittleEndian.PutUint32(fw[pinOff+i*4:], insn)
	}
	for i, sp := range doomStringPatches {
		copy(fw[stringOffsets[i]:stringOffsets[i]+len(sp.newStr)], sp.newStr)
	}
	return nil
}

func runPatchDoom(orig []byte, payloadPath, wadPath, outPath string) error {
	if strings.HasSuffix(strings.ToLower(outPath), ".iso") {
		return fmt.Errorf("refusing to write KWI patch to .iso path: %s", outPath)
	}
	payload, err := os.ReadFile(payloadPath)
	if err != nil {
		return fmt.Errorf("read payload %s: %w", payloadPath, err)
	}
	wadBytes, err := os.ReadFile(wadPath)
	if err != nil {
		return fmt.Errorf("read WAD %s: %w", wadPath, err)
	}
	patched, err := PatchDoomKWI(orig, payload, wadBytes)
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
	fmt.Printf("Wrote patched DOOM LOADING.KWI: %s (%d bytes, payload=%d bytes, wad=%d bytes, 2 platforms self-verified)\n",
		outPath, len(patched), len(payload), len(wadBytes))
	return nil
}
