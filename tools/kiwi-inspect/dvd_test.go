package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestDVDTree(t *testing.T) {
	dir := t.TempDir()
	src, e := os.CreateTemp(dir, "source")
	if e != nil {
		t.Fatal(e)
	}
	defer src.Close()
	data := make([]byte, 2048)
	data[0] = 5
	if _, e = src.Write(data); e != nil {
		t.Fatal(e)
	}
	img := &UDFImage{f: src, volumeID: "464210-4771", entries: map[string]UDFEntry{}}
	for _, name := range []string{"ALLDATA.KWI", "LOADING.KWI", "VERSION.TXT", "METADATA.KWI", "SPEC.KWI", "INDEXDAT.KWI", "IDX", "IDX/A.IDX"} {
		img.sortedPaths = append(img.sortedPaths, name)
		img.entries[name] = UDFEntry{Path: name, IsDir: name == "IDX", Size: 2048, Extents: []UDFExtent{{0, 2048}}}
	}
	out := filepath.Join(dir, "dvd")
	run := func(mode string) error { return dvdRoot(img, bytes.NewReader(data), int64(len(data)), out, mode) }
	data[0]++
	if run("") == nil {
		t.Fatal("accepted sector change")
	}
	data[0]--
	data = append(data, 1)
	if e = run(""); e != nil {
		t.Fatal(e)
	}
	if run("") == nil {
		t.Fatal("overwrote existing root")
	}
	if e = run("--verify"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(out, "extra"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	if run("--verify") == nil {
		t.Fatal("accepted extra")
	}
	if e = os.Remove(filepath.Join(out, "extra")); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(out, "LOADING.KWI"), make([]byte, 2048), 0600); e != nil {
		t.Fatal(e)
	}
	if run("--verify") == nil {
		t.Fatal("accepted changed firmware")
	}
}

func TestExtendUDF(t *testing.T) {
	if descriptorCRC([]byte("123456789")) != 0x31c3 {
		t.Fatal("CRC")
	}
	b := make([]byte, 2048)
	le := binary.LittleEndian
	le.PutUint16(b, 261)
	le.PutUint16(b[10:], 184)
	le.PutUint64(b[56:], 4097)
	le.PutUint64(b[64:], 3)
	le.PutUint32(b[172:], 24)
	le.PutUint32(b[176:], 2048)
	le.PutUint32(b[184:], 2048)
	le.PutUint32(b[192:], 1)
	le.PutUint16(b[8:], descriptorCRC(b[16:200]))
	b[4] = tagSum(b)
	if growEntry(bytes.Clone(b), 1<<30, 100) == nil {
		t.Fatal("accepted oversized input")
	}
	if e := growEntry(b, 7100, 100); e != nil {
		t.Fatal(e)
	}
	if le.Uint32(b[192:]) != 2048 || le.Uint32(b[200:]) != 956 || le.Uint32(b[204:]) != 100 || tagSum(b) != b[4] || descriptorCRC(b[16:208]) != le.Uint16(b[8:]) {
		t.Fatal("bad short_ad or tag")
	}
}
func TestPOINames(t *testing.T) {
	for flags, n := range map[byte]int{255: 26, 254: 24, 193: 11, 97: 15} {
		b := make([]byte, n)
		b[7] = flags
		b = append(b, 1, 'X')
		if flags != 97 {
			b = append(b, 1, 0xdc)
		}
		for i := range b {
			if _, e := decodePOIName(b[:i]); e == nil {
				t.Fatalf("accepted truncation %d", i)
			}
		}
		p, e := decodePOIName(b)
		if e != nil || p.key != "X" || !bytes.Equal(p.encode(), b) {
			t.Fatal(flags, e)
		}
	}
}

func TestRoadOpaqueRoundtrip(t *testing.T) {
	// One undecodable record followed by a two-node record with a
	// nonstandard subheader and two extra words in its node section.
	raw := make([]byte, 12+28+42)
	put := binary.BigEndian.PutUint16
	put(raw, 6)
	put(raw[8:], 6)
	put(raw[10:], 2)
	put(raw[12:], 14)
	r := raw[40:]
	put(r, 21)
	put(r[4:], 2)
	put(r[6:], 8)
	put(r[22:], 0x300)
	f, e := ParseRoadFrameFull(raw)
	if e != nil {
		t.Fatal(e)
	}
	if len(f.Slots[0].Opaque) != 1 || len(f.Roads) != 1 {
		t.Fatal("record lost")
	}
	out, e := EncodeRoadFrame(f)
	if e != nil || !bytes.Equal(out, raw) {
		t.Fatal("road roundtrip", e)
	}
}

func TestRejectMissingDVDReference(t *testing.T) {
	end := int64((Level0DirStartSec + Level0DirSectors) * 2048)
	if verifyDVDParcels(bytes.NewReader(make([]byte, end)), end, end+160) == nil {
		t.Fatal("accepted orphan")
	}
}
