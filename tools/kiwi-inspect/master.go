package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"sort"
)

func descriptorCRC(data []byte) uint16 {
	var c uint16
	for _, v := range data {
		c ^= uint16(v) << 8
		for i := 0; i < 8; i++ {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x1021
			} else {
				c <<= 1
			}
		}
	}
	return c
}
func tagSum(b []byte) byte {
	var sum byte
	for i, v := range b[:16] {
		if i != 4 {
			sum += v
		}
	}
	return sum
}

// Extend the last partial block and describe the overflow in one new short_ad.
func growEntry(b []byte, size int64, tail uint32) error {
	le := binary.LittleEndian
	if len(b) != 2048 || le.Uint16(b) != 261 || le.Uint16(b[34:])&7 != 0 {
		return fmt.Errorf("unsupported file entry")
	}
	pos := 176 + int(le.Uint32(b[168:])) + int(le.Uint32(b[172:]))
	if pos > 2040 || le.Uint32(b[172:]) != 24 || int(le.Uint16(b[10:])) != pos-16 || tagSum(b) != b[4] || descriptorCRC(b[16:pos]) != le.Uint16(b[8:]) {
		return fmt.Errorf("unexpected file entry layout or CRC")
	}
	old := int64(le.Uint64(b[56:]))
	blocks := (old + 2047) / 2048
	extra := size - blocks*2048
	if extra <= 0 || extra > 136*2048 || int64(le.Uint64(b[64:])) != blocks {
		return fmt.Errorf("unsupported growth %d", extra)
	}
	last := le.Uint32(b[pos-8:])
	if last >= 1<<30-2048 || int64(last)%2048 != old%2048 {
		return fmt.Errorf("invalid last extent")
	}
	le.PutUint32(b[pos-8:], (last+2047)&^2047)
	le.PutUint32(b[pos:], uint32(extra))
	le.PutUint32(b[pos+4:], tail)
	le.PutUint32(b[172:], 32)
	le.PutUint64(b[56:], uint64(size))
	le.PutUint64(b[64:], uint64((size+2047)/2048))
	le.PutUint16(b[10:], uint16(pos+8-16))
	le.PutUint16(b[8:], descriptorCRC(b[16:pos+8]))
	b[4] = tagSum(b)
	return nil
}

type dvdSpan struct {
	off, n int64
	r      io.Reader
}

func masterDVD(img *UDFImage, patch io.ReaderAt, size int64, out string) error {
	const tail = 4090936
	if img.isoSize != 8378548224 || img.partStart != 257 || img.partLen != 4091087-257 || img.blockSize != 2048 {
		return fmt.Errorf("unsupported source layout")
	}
	for _, f := range img.Entries() {
		for _, x := range f.Extents {
			if x.ISOOffset+x.Length > tail*2048 {
				return fmt.Errorf("tail occupied")
			}
		}
	}
	zeros := make([]byte, 136*2048)
	if e := sameDVDBytes(io.NewSectionReader(img.f, tail*2048, int64(len(zeros))), bytes.NewReader(zeros), int64(len(zeros)), make([]byte, 8192)); e != nil {
		return fmt.Errorf("nonempty tail: %w", e)
	}
	f, e := img.OpenFile("ALLDATA.KWI")
	if e != nil {
		return e
	}
	if f.Size() != 2744621057 || len(f.entry.Extents) != 3 {
		return fmt.Errorf("unexpected ALLDATA layout")
	}
	fe, e := img.readPartBlock(f.entry.fileLBA)
	if e != nil {
		return e
	}
	if e = growEntry(fe, size, tail-img.partStart); e != nil {
		return e
	}
	// Advertise UDF alone. The old ISO9660 directory describes the original size.
	vrs := make([]byte, 6*2048)
	for i, id := range []string{"BEA01", "NSR02", "TEA01"} {
		b, e := img.readSector(uint32(19 + i))
		if e != nil || string(b[1:6]) != id {
			return fmt.Errorf("unexpected VRS")
		}
		copy(vrs[i*2048:], b)
	}
	spans := []dvdSpan{{16 * 2048, int64(len(vrs)), bytes.NewReader(vrs)}, {int64(img.partStart+f.entry.fileLBA) * 2048, 2048, bytes.NewReader(fe)}}
	var offset int64
	for _, x := range f.entry.Extents {
		n := (x.Length + 2047) / 2048 * 2048
		spans = append(spans, dvdSpan{x.ISOOffset, n, io.NewSectionReader(patch, offset, n)})
		offset += n
	}
	spans = append(spans, dvdSpan{tail * 2048, size - offset, io.NewSectionReader(patch, offset, size-offset)})
	sort.Slice(spans, func(i, j int) bool { return spans[i].off < spans[j].off })
	var parts []io.Reader
	var pos int64
	for _, s := range spans {
		if s.off < pos || s.n <= 0 || s.off+s.n > img.isoSize {
			return fmt.Errorf("invalid span")
		}
		parts = append(parts, io.NewSectionReader(img.f, pos, s.off-pos), s.r)
		pos = s.off + s.n
	}
	parts = append(parts, io.NewSectionReader(img.f, pos, img.isoSize-pos))
	path := out + ".udf"
	dst, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if e != nil {
		return e
	}
	n, e := io.Copy(dst, io.MultiReader(parts...))
	ce := dst.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if n != img.isoSize {
		return io.ErrUnexpectedEOF
	}
	check, e := OpenUDF(path)
	if e != nil {
		return e
	}
	defer check.Close()
	data, e := check.OpenFile("ALLDATA.KWI")
	if e != nil {
		return e
	}
	if data.Size() != size {
		return fmt.Errorf("image size mismatch")
	}
	if e = sameDVDBytes(data, patch, size, make([]byte, 4<<20)); e != nil {
		return e
	}
	if e = dvdRoot(check, patch, size, out, "--verify"); e != nil {
		return e
	}
	fmt.Printf("Verified %s (%d bytes)\n", path, n)
	return nil
}
