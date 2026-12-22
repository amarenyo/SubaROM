package main

import (
	"encoding/binary"
	"testing"
)

func syntheticUDFSector(tag uint16, loc uint32, crcLen uint16) []byte {
	sec := make([]byte, dvdrSectorSize)
	le := binary.LittleEndian
	le.PutUint16(sec[0:2], tag)
	le.PutUint16(sec[10:12], crcLen)
	le.PutUint32(sec[12:16], loc)
	le.PutUint16(sec[8:10], descriptorCRC(sec[16:16+crcLen]))
	sec[4] = tagSum(sec)
	return sec
}

func TestPatchUDFPartitionDesc(t *testing.T) {
	sec := syntheticUDFSector(5, 34, 496)
	binary.LittleEndian.PutUint32(sec[188:192], 257)
	binary.LittleEndian.PutUint32(sec[192:196], 4090830)
	if err := updateUDFTagAndCRC(sec); err != nil {
		t.Fatalf("updateUDFTagAndCRC: %v", err)
	}

	patched, err := patchUDFPartitionDesc(sec, 34, 1631527)
	if err != nil {
		t.Fatalf("patchUDFPartitionDesc: %v", err)
	}
	if err := verifyUDFTagAndCRC(patched, 5, 34); err != nil {
		t.Fatalf("verifyUDFTagAndCRC: %v", err)
	}
	if got := binary.LittleEndian.Uint32(patched[192:196]); got != 1631527 {
		t.Fatalf("partLen=%d, want 1631527", got)
	}

	// Corrupt CRC and ensure patcher rejects it.
	bad := append([]byte(nil), sec...)
	bad[100] ^= 0xFF
	if _, err := patchUDFPartitionDesc(bad, 34, 1631527); err == nil {
		t.Fatal("expected error on corrupt partition descriptor")
	}
}

func TestPatchUDFLVID(t *testing.T) {
	sec := syntheticUDFSector(9, 64, 72)
	binary.LittleEndian.PutUint32(sec[72:76], 1)
	binary.LittleEndian.PutUint32(sec[84:88], 4090830)
	if err := updateUDFTagAndCRC(sec); err != nil {
		t.Fatalf("updateUDFTagAndCRC: %v", err)
	}

	patched, err := patchUDFLVID(sec, 64, 1631527)
	if err != nil {
		t.Fatalf("patchUDFLVID: %v", err)
	}
	if err := verifyUDFTagAndCRC(patched, 9, 64); err != nil {
		t.Fatalf("verifyUDFTagAndCRC: %v", err)
	}
	if got := binary.LittleEndian.Uint32(patched[84:88]); got != 1631527 {
		t.Fatalf("SizeTable[0]=%d, want 1631527", got)
	}

	// Reject multi-partition LVID.
	bad := append([]byte(nil), sec...)
	binary.LittleEndian.PutUint32(bad[72:76], 2)
	_ = updateUDFTagAndCRC(bad)
	if _, err := patchUDFLVID(bad, 64, 1631527); err == nil {
		t.Fatal("expected error on NumberOfPartitions != 1")
	}
}

func TestMakeSecondaryAVDP(t *testing.T) {
	prim := syntheticUDFSector(2, 256, 496)
	binary.LittleEndian.PutUint32(prim[16:20], 32768)
	binary.LittleEndian.PutUint32(prim[20:24], 32)
	if err := updateUDFTagAndCRC(prim); err != nil {
		t.Fatalf("updateUDFTagAndCRC: %v", err)
	}

	sec, err := makeSecondaryAVDP(prim, dvdrSecAVDPLBA)
	if err != nil {
		t.Fatalf("makeSecondaryAVDP: %v", err)
	}
	if err := verifyUDFTagAndCRC(sec, 2, dvdrSecAVDPLBA); err != nil {
		t.Fatalf("verifyUDFTagAndCRC: %v", err)
	}
	if binary.LittleEndian.Uint32(sec[20:24]) != 32 {
		t.Fatal("MVDS location was altered")
	}
	if _, err := makeSecondaryAVDP(prim, 999); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := verifyUDFTagAndCRC(sec, 2, 256); err == nil {
		t.Fatal("expected location mismatch error")
	}
}
