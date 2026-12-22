package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	dvdrSectorSize    = 2048
	dvdrOrigISOSize   = 8378548224
	dvdrPartStart     = 257
	dvdrFirmwareLBA   = 1018
	dvdrFirmwareSize  = 44550144
	dvdrDataEndSector = 1631631
	dvdrTotalSectors  = 1631785
	dvdrSecAVDPLBA    = dvdrTotalSectors - 1
	dvdrPartLen       = dvdrSecAVDPLBA - dvdrPartStart
)

func verifyUDFTagAndCRC(sec []byte, wantTag uint16, wantLoc uint32) error {
	if len(sec) != dvdrSectorSize {
		return fmt.Errorf("expected %d-byte sector, got %d", dvdrSectorSize, len(sec))
	}
	le := binary.LittleEndian
	tag := le.Uint16(sec[0:2])
	if tag != wantTag {
		return fmt.Errorf("unexpected UDF tag %d (want %d)", tag, wantTag)
	}
	if sec[4] != tagSum(sec) {
		return fmt.Errorf("UDF tag %d checksum mismatch: got 0x%02X want 0x%02X", tag, sec[4], tagSum(sec))
	}
	crcLen := int(le.Uint16(sec[10:12]))
	if crcLen < 0 || 16+crcLen > dvdrSectorSize {
		return fmt.Errorf("UDF tag %d invalid CRC length %d", tag, crcLen)
	}
	gotCRC := le.Uint16(sec[8:10])
	wantCRC := descriptorCRC(sec[16 : 16+crcLen])
	if gotCRC != wantCRC {
		return fmt.Errorf("UDF tag %d CRC mismatch: got 0x%04X want 0x%04X", tag, gotCRC, wantCRC)
	}
	if gotLoc := le.Uint32(sec[12:16]); gotLoc != wantLoc {
		return fmt.Errorf("UDF tag %d location mismatch: got %d want %d", tag, gotLoc, wantLoc)
	}
	return nil
}

func updateUDFTagAndCRC(sec []byte) error {
	if len(sec) < 16 {
		return fmt.Errorf("UDF sector too short (%d bytes)", len(sec))
	}
	le := binary.LittleEndian
	crcLen := int(le.Uint16(sec[10:12]))
	if crcLen < 0 || 16+crcLen > len(sec) {
		return fmt.Errorf("invalid UDF CRC length %d", crcLen)
	}
	le.PutUint16(sec[8:10], descriptorCRC(sec[16:16+crcLen]))
	sec[4] = tagSum(sec)
	return nil
}

func patchUDFPartitionDesc(orig []byte, lba, newPartLen uint32) ([]byte, error) {
	if err := verifyUDFTagAndCRC(orig, 5, lba); err != nil {
		return nil, fmt.Errorf("partition desc LBA %d: %w", lba, err)
	}
	out := bytes.Clone(orig)
	binary.LittleEndian.PutUint32(out[192:196], newPartLen)
	if err := updateUDFTagAndCRC(out); err != nil {
		return nil, err
	}
	return out, nil
}

func patchUDFLVID(orig []byte, lba, newPartLen uint32) ([]byte, error) {
	if err := verifyUDFTagAndCRC(orig, 9, lba); err != nil {
		return nil, fmt.Errorf("LVID LBA %d: %w", lba, err)
	}
	if binary.LittleEndian.Uint32(orig[72:76]) != 1 {
		return nil, fmt.Errorf("LVID LBA %d: expected NumberOfPartitions=1", lba)
	}
	out := bytes.Clone(orig)
	binary.LittleEndian.PutUint32(out[84:88], newPartLen)
	if err := updateUDFTagAndCRC(out); err != nil {
		return nil, err
	}
	return out, nil
}

func makeSecondaryAVDP(primaryAVDP []byte, newLoc uint32) ([]byte, error) {
	if err := verifyUDFTagAndCRC(primaryAVDP, 2, 256); err != nil {
		return nil, fmt.Errorf("primary AVDP LBA 256: %w", err)
	}
	out := bytes.Clone(primaryAVDP)
	binary.LittleEndian.PutUint32(out[12:16], newLoc)
	if err := updateUDFTagAndCRC(out); err != nil {
		return nil, err
	}
	return out, nil
}

func buildTestDVDR(img *UDFImage, origISO, patchedKWI, outISO string) error {
	absOrig, err := filepath.Abs(origISO)
	if err != nil {
		return err
	}
	absOut, err := filepath.Abs(outISO)
	if err != nil {
		return err
	}
	if strings.EqualFold(absOrig, absOut) {
		return fmt.Errorf("refusing to overwrite original ISO: %s", outISO)
	}
	if img.VolumeID() != "464210-4771" || img.isoSize != dvdrOrigISOSize || img.partStart != dvdrPartStart || img.blockSize != dvdrSectorSize {
		return fmt.Errorf("unsupported source ISO layout (vol=%q size=%d partStart=%d bs=%d)",
			img.VolumeID(), img.isoSize, img.partStart, img.blockSize)
	}
	kwiEntry, err := img.OpenFile("LOADING.KWI")
	if err != nil {
		return err
	}
	if kwiEntry.Size() != dvdrFirmwareSize || len(kwiEntry.entry.Extents) != 1 || kwiEntry.entry.Extents[0].ISOOffset != dvdrFirmwareLBA*dvdrSectorSize {
		return fmt.Errorf("unexpected LOADING.KWI extent in source ISO")
	}

	kwiFile, err := os.Open(patchedKWI)
	if err != nil {
		return err
	}
	defer kwiFile.Close()
	kwiStat, err := kwiFile.Stat()
	if err != nil {
		return err
	}
	if kwiStat.Size() != dvdrFirmwareSize {
		return fmt.Errorf("patched LOADING.KWI size %d != %d", kwiStat.Size(), dvdrFirmwareSize)
	}
	hdr := make([]byte, 16)
	if _, err := kwiFile.ReadAt(hdr, 0); err != nil {
		return err
	}
	if string(hdr[4:9]) != "DENSO" {
		return fmt.Errorf("patched LOADING.KWI missing DENSO magic")
	}

	pvd, err := img.readSector(16)
	if err != nil {
		return err
	}
	if string(pvd[:7]) != "\x01CD001\x01" {
		return fmt.Errorf("LBA 16 missing ISO 9660 PVD signature")
	}
	cdBoth(pvd[80:], dvdrTotalSectors)

	svd, err := img.readSector(17)
	if err != nil {
		return err
	}
	if string(svd[:7]) != "\x02CD001\x01" {
		return fmt.Errorf("LBA 17 missing Joliet SVD signature")
	}
	cdBoth(svd[80:], dvdrTotalSectors)

	mvdsPDOrig, err := img.readSector(34)
	if err != nil {
		return err
	}
	mvdsPD, err := patchUDFPartitionDesc(mvdsPDOrig, 34, dvdrPartLen)
	if err != nil {
		return err
	}

	rvdsPDOrig, err := img.readSector(50)
	if err != nil {
		return err
	}
	rvdsPD, err := patchUDFPartitionDesc(rvdsPDOrig, 50, dvdrPartLen)
	if err != nil {
		return err
	}

	lvidOrig, err := img.readSector(64)
	if err != nil {
		return err
	}
	lvid, err := patchUDFLVID(lvidOrig, 64, dvdrPartLen)
	if err != nil {
		return err
	}

	avdpOrig, err := img.readSector(256)
	if err != nil {
		return err
	}
	secAVDP, err := makeSecondaryAVDP(avdpOrig, dvdrSecAVDPLBA)
	if err != nil {
		return err
	}

	padZeros := make([]byte, (dvdrSecAVDPLBA-dvdrDataEndSector)*dvdrSectorSize)

	srcRange := func(startSec, endSec int64) io.Reader {
		return io.NewSectionReader(img.f, startSec*dvdrSectorSize, (endSec-startSec)*dvdrSectorSize)
	}

	stream := io.MultiReader(
		srcRange(0, 16),
		bytes.NewReader(pvd),
		bytes.NewReader(svd),
		srcRange(18, 34),
		bytes.NewReader(mvdsPD),
		srcRange(35, 50),
		bytes.NewReader(rvdsPD),
		srcRange(51, 64),
		bytes.NewReader(lvid),
		srcRange(65, dvdrFirmwareLBA),
		io.NewSectionReader(kwiFile, 0, dvdrFirmwareSize),
		srcRange(dvdrFirmwareLBA+dvdrFirmwareSize/dvdrSectorSize, dvdrDataEndSector),
		bytes.NewReader(padZeros),
		bytes.NewReader(secAVDP),
	)

	dst, err := os.OpenFile(outISO, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	buf := make([]byte, 4<<20)
	written, copyErr := io.CopyBuffer(dst, stream, buf)
	closeErr := dst.Close()
	if copyErr != nil {
		_ = os.Remove(outISO)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(outISO)
		return closeErr
	}
	wantBytes := int64(dvdrTotalSectors) * dvdrSectorSize
	if written != wantBytes {
		_ = os.Remove(outISO)
		return fmt.Errorf("short write: %d != %d", written, wantBytes)
	}

	if err := VerifyTestDVDR(img, kwiFile, outISO); err != nil {
		_ = os.Remove(outISO)
		return fmt.Errorf("verify output ISO: %w", err)
	}
	fmt.Printf("Verified %s (%d bytes, %d sectors)\n", outISO, written, dvdrTotalSectors)
	return nil
}

// VerifyTestDVDR validates the generated single-layer 4.7 GB DVD-R dual-format ISO
// through both raw ISO/UDF descriptors and OpenUDF file comparison.
func VerifyTestDVDR(origImg *UDFImage, kwiReader io.ReaderAt, outISO string) error {
	st, err := os.Stat(outISO)
	if err != nil {
		return err
	}
	wantBytes := int64(dvdrTotalSectors) * dvdrSectorSize
	if st.Size() != wantBytes {
		return fmt.Errorf("output ISO size %d != %d", st.Size(), wantBytes)
	}

	outImg, err := OpenUDF(outISO)
	if err != nil {
		return fmt.Errorf("OpenUDF(%s): %w", outISO, err)
	}
	defer outImg.Close()

	if outImg.VolumeID() != "464210-4771" || outImg.partStart != dvdrPartStart || outImg.partLen != dvdrPartLen {
		return fmt.Errorf("unexpected output UDF metadata: vol=%q partStart=%d partLen=%d",
			outImg.VolumeID(), outImg.partStart, outImg.partLen)
	}

	le := binary.LittleEndian
	for _, lba := range []uint32{16, 17} {
		sec, err := outImg.readSector(lba)
		if err != nil {
			return err
		}
		wantSig := "\x01CD001\x01"
		if lba == 17 {
			wantSig = "\x02CD001\x01"
		}
		if string(sec[:7]) != wantSig {
			return fmt.Errorf("output LBA %d bad signature", lba)
		}
		if gotLE := le.Uint32(sec[80:84]); gotLE != dvdrTotalSectors {
			return fmt.Errorf("output LBA %d volume space size LE=%d want %d", lba, gotLE, dvdrTotalSectors)
		}
		if gotBE := binary.BigEndian.Uint32(sec[84:88]); gotBE != dvdrTotalSectors {
			return fmt.Errorf("output LBA %d volume space size BE=%d want %d", lba, gotBE, dvdrTotalSectors)
		}
	}

	for _, c := range []struct {
		lba uint32
		tag uint16
	}{{34, 5}, {50, 5}, {64, 9}, {256, 2}, {dvdrSecAVDPLBA, 2}} {
		sec, err := outImg.readSector(c.lba)
		if err != nil {
			return err
		}
		if err := verifyUDFTagAndCRC(sec, c.tag, c.lba); err != nil {
			return fmt.Errorf("output LBA %d: %w", c.lba, err)
		}
		if c.lba == 50 && le.Uint32(sec[192:196]) != dvdrPartLen {
			return fmt.Errorf("output RVDS LBA 50 partLen=%d want %d", le.Uint32(sec[192:196]), dvdrPartLen)
		}
		if c.lba == 64 && le.Uint32(sec[84:88]) != dvdrPartLen {
			return fmt.Errorf("output LVID LBA 64 SizeTable[0]=%d want %d", le.Uint32(sec[84:88]), dvdrPartLen)
		}
	}

	buf := make([]byte, 4<<20)
	outKWI, err := outImg.OpenFile("LOADING.KWI")
	if err != nil {
		return err
	}
	if outKWI.Size() != dvdrFirmwareSize {
		return fmt.Errorf("output LOADING.KWI size %d", outKWI.Size())
	}
	if err := sameDVDBytes(outKWI, kwiReader, dvdrFirmwareSize, buf); err != nil {
		return fmt.Errorf("UDF LOADING.KWI mismatch: %w", err)
	}
	if err := sameDVDBytes(io.NewSectionReader(outImg.f, dvdrFirmwareLBA*dvdrSectorSize, dvdrFirmwareSize), kwiReader, dvdrFirmwareSize, buf); err != nil {
		return fmt.Errorf("raw LBA %d LOADING.KWI mismatch: %w", dvdrFirmwareLBA, err)
	}

	for _, name := range []string{"VERSION.TXT", "SPEC.KWI", "METADATA.KWI", "INDEXDAT.KWI"} {
		a, err := origImg.OpenFile(name)
		if err != nil {
			return err
		}
		b, err := outImg.OpenFile(name)
		if err != nil {
			return err
		}
		if a.Size() != b.Size() {
			return fmt.Errorf("%s size mismatch: %d != %d", name, a.Size(), b.Size())
		}
		if err := sameDVDBytes(a, b, a.Size(), buf); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}

	origAll, err := origImg.OpenFile("ALLDATA.KWI")
	if err != nil {
		return err
	}
	outAll, err := outImg.OpenFile("ALLDATA.KWI")
	if err != nil {
		return err
	}
	if err := sameDVDBytes(origAll, outAll, dvdrSectorSize, buf); err != nil {
		return fmt.Errorf("ALLDATA.KWI sector 0: %w", err)
	}
	return nil
}
