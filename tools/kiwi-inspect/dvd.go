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

func dvdCommand(a []string) error {
	if len(a) < 3 || len(a) > 4 {
		return fmt.Errorf("expected ISO, patched ALLDATA.KWI and folder name")
	}
	mode := ""
	if len(a) == 4 {
		mode = a[3]
		if mode != "--verify" && mode != "--plan" && mode != "--image" {
			return fmt.Errorf("invalid mode")
		}
	}
	if !filepath.IsLocal(a[2]) || filepath.Base(a[2]) != a[2] || strings.ContainsAny(a[2], "/\\:") || strings.TrimRight(a[2], " .") != a[2] {
		return fmt.Errorf("invalid folder name")
	}
	build, e := buildDirectory()
	if e != nil {
		return e
	}
	img, e := OpenUDF(a[0])
	if e != nil {
		return e
	}
	defer img.Close()
	patch, e := os.Open(a[1])
	if e != nil {
		return e
	}
	defer patch.Close()
	st, e := patch.Stat()
	if e != nil {
		return e
	}
	orig, e := img.OpenFile("ALLDATA.KWI")
	if e != nil {
		return e
	}
	if st.Size() > orig.Size() {
		if e = verifyDVDParcels(patch, orig.Size(), st.Size()); e != nil {
			return e
		}
	}
	out := filepath.Join(build, a[2])
	if mode == "--image" {
		if e = dvdRoot(img, patch, st.Size(), out, "--verify"); e != nil {
			return e
		}
		return masterDVD(img, patch, st.Size(), out)
	}
	return dvdRoot(img, patch, st.Size(), out, mode)
}

func sameDVDBytes(a, b io.ReaderAt, n int64, buf []byte) error {
	for off := int64(0); off < n; {
		k := min(int64(len(buf)/2), n-off)
		x, y := buf[:k], buf[k:2*k]
		if _, err := a.ReadAt(x, off); err != nil {
			return err
		}
		if _, err := b.ReadAt(y, off); err != nil {
			return err
		}
		if !bytes.Equal(x, y) {
			return fmt.Errorf("mismatch in range [%d,%d)", off, off+k)
		}
		off += k
	}
	return nil
}

func dvdRoot(img *UDFImage, patch io.ReaderAt, size int64, out, mode string) error {
	if img.VolumeID() != "464210-4771" {
		return fmt.Errorf("unexpected volume ID")
	}
	orig, e := img.OpenFile("ALLDATA.KWI")
	if e != nil {
		return e
	}
	if size < orig.Size() || size > 8500000000 {
		return fmt.Errorf("invalid patch size")
	}
	buf := make([]byte, 4<<20)
	if e = sameDVDBytes(orig, patch, 2048, buf); e != nil {
		return fmt.Errorf("sector 0: %w", e)
	}
	for _, name := range []string{"LOADING.KWI", "VERSION.TXT", "SPEC.KWI", "METADATA.KWI", "INDEXDAT.KWI"} {
		if _, e = img.OpenFile(name); e != nil {
			return e
		}
	}
	entries := img.Entries()
	var payload, rounded int64
	for i, f := range entries {
		if !filepath.IsLocal(f.Path) || strings.Contains(f.Path, "\\") || filepath.ToSlash(filepath.Clean(f.Path)) != f.Path || f.Path == "." {
			return fmt.Errorf("unsafe path %q", f.Path)
		}
		if f.IsDir {
			continue
		}
		if strings.EqualFold(f.Path, "ALLDATA.KWI") {
			entries[i].Size = size
		}
		n := entries[i].Size
		if n < 0 || n > 8500000000-rounded {
			return fmt.Errorf("payload exceeds capacity")
		}
		payload += n
		rounded += (n + 2047) / 2048 * 2048
	}
	fmt.Printf("Volume %s, payload %d, sector-rounded %d, space before filesystem overhead %d (8500000000 bytes)\n", img.VolumeID(), payload, rounded, 8500000000-rounded)
	if rounded > 8500000000 {
		return fmt.Errorf("too large")
	}
	if mode == "--plan" {
		return nil
	}
	if mode == "" {
		if e = os.Mkdir(out, 0755); e != nil {
			return e
		}
		for _, f := range entries {
			p := filepath.Join(out, f.Path)
			if f.IsDir {
				if e = os.Mkdir(p, 0755); e != nil {
					return e
				}
				continue
			}
			src, e := dvdSource(img, patch, f.Path)
			if e != nil {
				return e
			}
			dst, e := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0644)
			if e != nil {
				return e
			}
			n, e := io.CopyBuffer(dst, io.NewSectionReader(src, 0, f.Size), buf)
			closeErr := dst.Close()
			if e != nil {
				return e
			}
			if closeErr != nil {
				return closeErr
			}
			if n != f.Size {
				return io.ErrUnexpectedEOF
			}
		}
	}
	tree, e := os.OpenRoot(out)
	if e != nil {
		return e
	}
	defer tree.Close()
	count := 0
	e = filepath.WalkDir(out, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != out {
			count++
		}
		return nil
	})
	if e != nil {
		return e
	}
	if count != len(entries) {
		return fmt.Errorf("unexpected entry count %d", count)
	}
	for _, f := range entries {
		st, e := tree.Lstat(f.Path)
		if e != nil {
			return e
		}
		if f.IsDir && st.IsDir() {
			continue
		}
		if f.IsDir || !st.Mode().IsRegular() || st.Size() != f.Size {
			return fmt.Errorf("wrong type or size: %s", f.Path)
		}
		src, e := dvdSource(img, patch, f.Path)
		if e != nil {
			return e
		}
		dst, e := tree.Open(f.Path)
		if e != nil {
			return e
		}
		e = sameDVDBytes(src, dst, f.Size, buf)
		dst.Close()
		if e != nil {
			return fmt.Errorf("%s: %w", f.Path, e)
		}
	}
	fmt.Printf("Verified %d entries and ALLDATA sector 0 in %s\n", count, out)
	return nil
}
func dvdSource(img *UDFImage, patch io.ReaderAt, name string) (io.ReaderAt, error) {
	if strings.EqualFold(name, "ALLDATA.KWI") {
		return patch, nil
	}
	return img.OpenFile(name)
}

// Recover the contiguous append sequence produced by PatchAllDataFile.
// Look at every word because directory alignment can change within a sector.
func verifyDVDParcels(r io.ReaderAt, old, size int64) error {
	dir := make([]byte, Level0DirSectors*2048)
	if _, e := r.ReadAt(dir, Level0DirStartSec*2048); e != nil {
		return e
	}
	refs := map[int64]PackedParcelPtr{}
	for i := 0; i+6 <= len(dir); i += 2 {
		a := binary.BigEndian.Uint32(dir[i:])
		l := binary.BigEndian.Uint16(dir[i+4:])
		off, n := DecodePackedAddr(a, l)
		if a&0xc0 == 0 && off >= old && n >= 160 && off+n <= size {
			if prev, ok := refs[off]; ok && prev.Len32 != l {
				return fmt.Errorf("conflicting appended lengths")
			}
			refs[off] = PackedParcelPtr{a, l}
		}
	}
	var results []PatchedParcelResult
	for pos := (old + 31) &^ 31; pos < size; {
		ptr, ok := refs[pos]
		if !ok {
			return fmt.Errorf("no level 0 reference for appended bytes at %x", pos)
		}
		p, e := ParseParcel(r, ptr.PackedAddr, ptr.Len32)
		if e != nil {
			return e
		}
		results = append(results, PatchedParcelResult{OriginLat: p.Lat, OriginLon: p.Lon, NewPtr: ptr, NewByteOffset: pos, NewByteLength: p.ByteLength})
		pos += p.ByteLength
	}
	if len(results) == 0 {
		return fmt.Errorf("missing appended parcel")
	}
	n, _, e := VerifyPatchedAllData(r, size, results, "")
	if e != nil {
		return e
	}
	fmt.Printf("Verified %d appended parcels and %d neighbor reads\n", len(results), n)
	return nil
}

func buildDirectory() (string, error) {
	root := "."
	if _, err := os.Stat("tools/kiwi-inspect/go.mod"); err != nil {
		root = "../.."
	}
	if _, err := os.Stat(filepath.Join(root, "tools/kiwi-inspect/go.mod")); err != nil {
		return "", fmt.Errorf("run from repository or module root")
	}
	build := filepath.Join(root, "data", "build")
	for _, p := range []string{filepath.Join(root, "data"), build} {
		st, e := os.Lstat(p)
		if e != nil || !st.IsDir() {
			return "", fmt.Errorf("expected real directory %s", p)
		}
	}

	return build, nil
}
