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

// This is a recognition probe, not a navigable database. Retain the factory
// path tables' locations, root LBA and firmware LBA for the observed pressing.
const (
	cdRoot     = 1005
	cdFirmware = 1018
	cdSector   = 2048
)

var cdNames = []string{"ALLDATA.KWI", "INDEXDAT.KWI", "LOADING.KWI", "METADATA.KWI", "SPEC.KWI", "VERSION.TXT"}

func cdBoth(p []byte, n uint32) {
	binary.LittleEndian.PutUint32(p, n)
	binary.BigEndian.PutUint32(p[4:], n)
}

func cdRecords(root []byte) (map[string][]byte, error) {
	records := map[string][]byte{}
	for len(root) > 0 && root[0] != 0 {
		n := int(root[0])
		if n < 34 || n > len(root) || root[32] == 0 || 33+int(root[32]) > n {
			return nil, fmt.Errorf("invalid ISO directory record")
		}
		name := string(root[33 : 33+int(root[32])])
		if records[name] != nil {
			return nil, fmt.Errorf("duplicate ISO record")
		}
		records[name] = root[:n]
		root = root[n:]
	}
	return records, nil
}

func cdSource(img *UDFImage, name string) (*UDFFile, int64, error) {
	f, e := img.OpenFile(name)
	if e != nil {
		return nil, 0, e
	}
	n := f.Size()
	if name == "ALLDATA.KWI" && n >= cdSector {
		n = cdSector
	}
	if n < 1 || n > 50<<20 || name == "ALLDATA.KWI" && n != cdSector {
		return nil, 0, fmt.Errorf("unexpected size of %s", name)
	}
	return f, n, nil
}

func makeTestCD(img *UDFImage) ([]byte, error) {
	if img.blockSize != cdSector {
		return nil, fmt.Errorf("expected 2048-byte sectors")
	}
	p, e := img.readSector(16)
	if e != nil {
		return nil, e
	}
	le := binary.LittleEndian.Uint32
	if img.VolumeID() != "464210-4771" || string(p[:7]) != "\x01CD001\x01" || strings.TrimRight(string(p[40:72]), "\x00 ") != img.VolumeID() || le(p[158:]) != cdRoot || le(p[166:]) != cdSector || le(p[140:]) != 1001 || binary.BigEndian.Uint32(p[148:]) != 1002 || le(p[144:]) != 0 || le(p[152:]) != 0 {
		return nil, fmt.Errorf("unsupported factory ISO layout")
	}
	root, e := img.readSector(cdRoot)
	if e != nil {
		return nil, e
	}
	rec, e := cdRecords(root)
	if e != nil {
		return nil, e
	}
	if rec["\x00"] == nil || rec["\x01"] == nil || rec["LOADING.KWI;1"] == nil || le(rec["LOADING.KWI;1"][2:]) != cdFirmware {
		return nil, fmt.Errorf("missing factory root or firmware")
	}
	firmware, e := img.OpenFile("LOADING.KWI")
	if e != nil {
		return nil, e
	}
	if firmware.Size() != 44550144 {
		return nil, fmt.Errorf("unexpected firmware length")
	}
	end := cdFirmware + int(firmware.Size()/cdSector)
	image := make([]byte, (end+150)*cdSector)
	sector := func(i int) []byte { return image[i*cdSector : (i+1)*cdSector] }
	cdBoth(p[80:], uint32(end+150))
	cdBoth(p[132:], 10)
	copy(sector(16), p)
	copy(sector(17), "\xffCD001\x01")
	for _, i := range []int{1001, 1002} {
		t := sector(i)
		t[0] = 1
		var order binary.ByteOrder = binary.LittleEndian
		if i == 1002 {
			order = binary.BigEndian
		}
		order.PutUint32(t[2:], cdRoot)
		order.PutUint16(t[6:], 1)
	}
	dir := sector(cdRoot)
	pos := copy(dir, rec["\x00"])
	pos += copy(dir[pos:], rec["\x01"])
	next := cdRoot + 1
	for _, name := range cdNames {
		f, n, e := cdSource(img, name)
		if e != nil {
			return nil, e
		}
		r := rec[name+";1"]
		if r == nil || r[25] != 0 || pos+len(r) > len(dir) || int64(le(r[10:])) != f.Size() {
			return nil, fmt.Errorf("invalid factory record %s", name)
		}
		lba := next
		if name == "LOADING.KWI" {
			lba = cdFirmware
		} else {
			if next < cdFirmware && next+int((n+2047)/2048) > cdFirmware {
				next = end
				lba = end
			}
			next += int((n + 2047) / 2048)
		}
		off := int64(lba) * cdSector
		if off+n > int64(len(image)) {
			return nil, fmt.Errorf("CD layout overflow")
		}
		cdBoth(r[2:], uint32(lba))
		cdBoth(r[10:], uint32(n))
		pos += copy(dir[pos:], r)
		if _, e = f.ReadAt(image[off:off+n], 0); e != nil {
			return nil, e
		}
	}
	return image, nil
}

func verifyTestCD(img *UDFImage, r io.ReaderAt, size int64) error {
	b := make([]byte, cdSector)
	if _, e := r.ReadAt(b, 16*cdSector); e != nil {
		return e
	}
	le := binary.LittleEndian.Uint32
	if string(b[:7]) != "\x01CD001\x01" || int64(le(b[80:]))*cdSector != size || le(b[158:]) != cdRoot || le(b[132:]) != 10 {
		return fmt.Errorf("invalid CD descriptor")
	}
	if _, e := r.ReadAt(b, cdRoot*cdSector); e != nil {
		return e
	}
	records, e := cdRecords(b)
	if e != nil {
		return e
	}
	if len(records) != len(cdNames)+2 {
		return fmt.Errorf("unexpected CD file count")
	}
	buf := make([]byte, 2<<20)
	for _, name := range cdNames {
		f, n, e := cdSource(img, name)
		if e != nil {
			return e
		}
		entry := records[name+";1"]
		if entry == nil || int64(le(entry[10:])) != n {
			return fmt.Errorf("wrong CD entry %s", name)
		}
		off := int64(le(entry[2:])) * cdSector
		if off+n > size || name == "LOADING.KWI" && off != cdFirmware*cdSector {
			return fmt.Errorf("invalid extent %s", name)
		}
		if e = sameDVDBytes(f, io.NewSectionReader(r, off, n), n, buf); e != nil {
			return fmt.Errorf("%s: %w", name, e)
		}
		fmt.Printf("%s LBA=%d verified bytes=%d\n", name, off/cdSector, n)
	}
	return nil
}

func buildTestCD(img *UDFImage, args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--verify" {
		return fmt.Errorf("expected optional --verify")
	}
	dir, e := buildDirectory()
	if e != nil {
		return e
	}
	path := filepath.Join(dir, "cd-probe.iso")
	data, e := makeTestCD(img)
	if e != nil {
		return e
	}
	if len(args) == 0 {
		dst, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if e != nil {
			return e
		}
		_, e = dst.Write(data)
		ce := dst.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
	}
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return e
	}
	if st.Size() != int64(len(data)) {
		return fmt.Errorf("wrong image size")
	}
	if e = sameDVDBytes(f, bytes.NewReader(data), st.Size(), make([]byte, 2<<20)); e != nil {
		return e
	}
	if e = verifyTestCD(img, f, st.Size()); e != nil {
		return e
	}
	fmt.Printf("Verified %s (%d bytes). Recognition only. No navigation data.\n", path, len(data))
	return nil
}
