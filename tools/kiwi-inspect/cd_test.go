package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestCDRecords(t *testing.T) {
	for _, b := range [][]byte{{1}, {34}, append([]byte{34}, make([]byte, 33)...)} {
		if _, e := cdRecords(b); e == nil {
			t.Fatal("invalid record accepted")
		}
	}
}

func TestRecognitionImage(t *testing.T) {
	f, e := os.Create(filepath.Join(t.TempDir(), "fixture"))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e = f.Truncate(50 << 20); e != nil {
		t.Fatal(e)
	}
	img := &UDFImage{f: f, blockSize: 2048, isoSize: 50 << 20, volumeID: "464210-4771", entries: map[string]UDFEntry{}}
	p := make([]byte, cdSector)
	copy(p, "\x01CD001\x01")
	copy(p[40:], img.volumeID)
	binary.LittleEndian.PutUint32(p[140:], 1001)
	binary.BigEndian.PutUint32(p[148:], 1002)
	cdBoth(p[158:], cdRoot)
	cdBoth(p[166:], cdSector)
	if _, e = f.WriteAt(p, 16*cdSector); e != nil {
		t.Fatal(e)
	}
	root := make([]byte, cdSector)
	at := 0
	add := func(name string, lba, n uint32) {
		r := root[at:]
		r[0] = byte((34 + len(name)) &^ 1)
		r[32] = byte(len(name))
		copy(r[33:], name)
		cdBoth(r[2:], lba)
		cdBoth(r[10:], n)
		at += int(r[0])
	}
	add("\x00", cdRoot, cdSector)
	add("\x01", cdRoot, cdSector)
	for i, name := range cdNames {
		n := int64(50)
		if name == "LOADING.KWI" {
			n = 44550144
		}
		if name == "ALLDATA.KWI" {
			n = 4096
		}
		off := int64(3<<20 + i*cdSector)
		if _, e = f.WriteAt([]byte{byte(i + 1)}, off); e != nil {
			t.Fatal(e)
		}
		img.entries[name] = UDFEntry{Path: name, Size: n, Extents: []UDFExtent{{off, n}}}
		add(name+";1", cdFirmware, uint32(n))
	}
	if _, e = f.WriteAt(root, cdRoot*cdSector); e != nil {
		t.Fatal(e)
	}
	b, e := makeTestCD(img)
	if e != nil {
		t.Fatal(e)
	}
	verify := func() error { return verifyTestCD(img, bytes.NewReader(b), int64(len(b))) }
	if e = verify(); e != nil {
		t.Fatal(e)
	}
	for _, i := range []int{16 * cdSector, cdRoot * cdSector, cdFirmware * cdSector, (cdRoot + 1) * cdSector} {
		b[i] ^= 1
		if verify() == nil {
			t.Fatalf("missed change at %x", i)
		}
		b[i] ^= 1
	}
}
