package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"unicode/utf16"
)

const udfSectorSize = 2048

// UDFExtent represents one contiguous byte extent on the underlying ISO image.
type UDFExtent struct {
	ISOOffset int64
	Length    int64
}

// UDFEntry describes a file or directory discovered inside the UDF 1.02 image.
type UDFEntry struct {
	fileLBA uint32
	Path    string
	Name    string
	IsDir   bool
	Size    int64
	Extents []UDFExtent
}

// UDFImage provides read-only zero-copy access to files inside an OSTA UDF 1.02 ISO.
type UDFImage struct {
	f           *os.File
	isoSize     int64
	partStart   uint32
	partLen     uint32
	blockSize   uint32
	volumeID    string
	entries     map[string]UDFEntry
	sortedPaths []string
}

// UDFFile implements io.ReaderAt over a single file's extents inside a UDFImage.
type UDFFile struct {
	img   *UDFImage
	entry UDFEntry
}

// OpenUDF opens an ISO file, parses OSTA UDF 1.02 volume and directory structures, and indexes all files.
func OpenUDF(isoPath string) (*UDFImage, error) {
	f, err := os.Open(isoPath)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}

	img := &UDFImage{
		f:         f,
		isoSize:   st.Size(),
		blockSize: udfSectorSize,
		entries:   make(map[string]UDFEntry),
	}

	if err := img.parse(); err != nil {
		f.Close()
		return nil, err
	}
	return img, nil
}

// Close closes the underlying ISO file handle.
func (u *UDFImage) Close() error {
	if u.f != nil {
		return u.f.Close()
	}
	return nil
}

// VolumeID returns the UDF Logical Volume Identifier.
func (u *UDFImage) VolumeID() string {
	return u.volumeID
}

// Entries returns all indexed UDF entries sorted by path.
func (u *UDFImage) Entries() []UDFEntry {
	out := make([]UDFEntry, 0, len(u.sortedPaths))
	for _, p := range u.sortedPaths {
		out = append(out, u.entries[p])
	}
	return out
}

// OpenFile returns an io.ReaderAt handle for the given path (case-insensitive, "/" or "\" separators).
func (u *UDFImage) OpenFile(path string) (*UDFFile, error) {
	norm := normalizeUDFPath(path)
	e, ok := u.entries[norm]
	if !ok {
		return nil, fmt.Errorf("file not found in UDF image: %s", path)
	}
	if e.IsDir {
		return nil, fmt.Errorf("path is a directory: %s", path)
	}
	return &UDFFile{img: u, entry: e}, nil
}

// Size returns the file's exact byte size.
func (uf *UDFFile) Size() int64 {
	return uf.entry.Size
}

// ReadAt reads len(p) bytes starting at offset off directly from the underlying ISO extents.
func (uf *UDFFile) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negative offset %d", off)
	}
	if off >= uf.entry.Size {
		return 0, io.EOF
	}
	toRead := int64(len(p))
	if off+toRead > uf.entry.Size {
		toRead = uf.entry.Size - off
	}

	totalRead := 0
	curFileOff := int64(0)
	for _, ext := range uf.entry.Extents {
		if totalRead >= int(toRead) {
			break
		}
		extEnd := curFileOff + ext.Length
		if off+int64(totalRead) < extEnd {
			inExtOff := (off + int64(totalRead)) - curFileOff
			avail := ext.Length - inExtOff
			need := toRead - int64(totalRead)
			if need > avail {
				need = avail
			}
			n, err := uf.img.f.ReadAt(p[totalRead:totalRead+int(need)], ext.ISOOffset+inExtOff)
			totalRead += n
			if err != nil && err != io.EOF {
				return totalRead, err
			}
		}
		curFileOff = extEnd
	}
	if totalRead < len(p) {
		return totalRead, io.EOF
	}
	return totalRead, nil
}

func (u *UDFImage) readSector(lba uint32) ([]byte, error) {
	buf := make([]byte, u.blockSize)
	off := int64(lba) * int64(u.blockSize)
	if off+int64(u.blockSize) > u.isoSize {
		return nil, fmt.Errorf("sector %d out of bounds", lba)
	}
	if _, err := u.f.ReadAt(buf, off); err != nil && err != io.EOF {
		return nil, err
	}
	return buf, nil
}

func (u *UDFImage) readPartBlock(lba uint32) ([]byte, error) {
	return u.readSector(u.partStart + lba)
}

func (u *UDFImage) parse() error {
	avdp, err := u.readSector(256)
	if err != nil {
		return fmt.Errorf("read AVDP: %w", err)
	}
	if tag := binary.LittleEndian.Uint16(avdp[0:2]); tag != 2 {
		return fmt.Errorf("unexpected AVDP tag %d (expected 2)", tag)
	}
	mvdsLen := binary.LittleEndian.Uint32(avdp[16:20])
	mvdsLoc := binary.LittleEndian.Uint32(avdp[20:24])
	mvdsSectors := int(mvdsLen / udfSectorSize)

	var partFound bool
	var fsdLBA uint32
	for s := 0; s < mvdsSectors; s++ {
		sec, err := u.readSector(mvdsLoc + uint32(s))
		if err != nil {
			return err
		}
		tag := binary.LittleEndian.Uint16(sec[0:2])
		if tag == 8 {
			break
		}
		switch tag {
		case 5: // Partition Descriptor
			u.partStart = binary.LittleEndian.Uint32(sec[188:192])
			u.partLen = binary.LittleEndian.Uint32(sec[192:196])
			partFound = true
		case 6: // Logical Volume Descriptor
			u.volumeID = decodeDString(sec[84:212])
			bs := binary.LittleEndian.Uint32(sec[212:216])
			if bs != 0 {
				u.blockSize = bs
			}
			// LogicalVolumeContentsUse long_ad at +248
			fsdLBA = binary.LittleEndian.Uint32(sec[252:256])
		}
	}
	if !partFound {
		return fmt.Errorf("UDF partition descriptor not found")
	}

	fsd, err := u.readPartBlock(fsdLBA)
	if err != nil {
		return fmt.Errorf("read FSD: %w", err)
	}
	if tag := binary.LittleEndian.Uint16(fsd[0:2]); tag != 256 {
		return fmt.Errorf("unexpected FSD tag %d (expected 256)", tag)
	}
	rootLBA := binary.LittleEndian.Uint32(fsd[404:408])

	if err := u.walkDir("", rootLBA); err != nil {
		return err
	}

	u.sortedPaths = make([]string, 0, len(u.entries))
	for p := range u.entries {
		u.sortedPaths = append(u.sortedPaths, p)
	}
	sort.Strings(u.sortedPaths)
	return nil
}

func (u *UDFImage) walkDir(prefix string, dirLBA uint32) error {
	entry, err := u.readFileEntry(prefix, "", true, dirLBA)
	if err != nil {
		return err
	}
	dirData := make([]byte, entry.Size)
	df := &UDFFile{img: u, entry: entry}
	if _, err := df.ReadAt(dirData, 0); err != nil && err != io.EOF {
		return fmt.Errorf("read dir %q: %w", prefix, err)
	}

	pos := 0
	for pos+38 <= len(dirData) {
		tag := binary.LittleEndian.Uint16(dirData[pos : pos+2])
		if tag != 257 {
			break
		}
		chars := dirData[pos+18]
		lfi := int(dirData[pos+19])
		icbLBA := binary.LittleEndian.Uint32(dirData[pos+24 : pos+28])
		liu := int(binary.LittleEndian.Uint16(dirData[pos+36 : pos+38]))

		recLen := (38 + liu + lfi + 3) &^ 3
		if pos+recLen > len(dirData) {
			break
		}

		// Skip deleted (bit 2) and parent (bit 3) entries
		if (chars&0x04) == 0 && (chars&0x08) == 0 && lfi > 0 {
			name := decodeDString(dirData[pos+38+liu : pos+38+liu+lfi])
			isDir := (chars & 0x02) != 0
			relPath := name
			if prefix != "" {
				relPath = prefix + "/" + name
			}
			child, err := u.readFileEntry(relPath, name, isDir, icbLBA)
			if err != nil {
				return err
			}
			u.entries[normalizeUDFPath(relPath)] = child
			if isDir {
				if err := u.walkDir(relPath, icbLBA); err != nil {
					return err
				}
			}
		}
		pos += recLen
	}
	return nil
}

func (u *UDFImage) readFileEntry(relPath, name string, isDir bool, lba uint32) (UDFEntry, error) {
	sec, err := u.readPartBlock(lba)
	if err != nil {
		return UDFEntry{}, err
	}
	tag := binary.LittleEndian.Uint16(sec[0:2])
	icbFlags := binary.LittleEndian.Uint16(sec[34:36])
	adType := icbFlags & 7
	infoLen := int64(binary.LittleEndian.Uint64(sec[56:64]))

	var adOff int
	var lAD int
	switch tag {
	case 261: // File Entry
		lEA := int(binary.LittleEndian.Uint32(sec[168:172]))
		lAD = int(binary.LittleEndian.Uint32(sec[172:176]))
		adOff = 176 + lEA
	case 266: // Extended File Entry
		lEA := int(binary.LittleEndian.Uint32(sec[208:212]))
		lAD = int(binary.LittleEndian.Uint32(sec[212:216]))
		adOff = 216 + lEA
	default:
		return UDFEntry{}, fmt.Errorf("unexpected file entry tag %d at LBA %d", tag, lba)
	}

	if adOff+lAD > len(sec) {
		return UDFEntry{}, fmt.Errorf("allocation descriptors overflow sector at LBA %d", lba)
	}

	var extents []UDFExtent
	adBytes := sec[adOff : adOff+lAD]
	switch adType {
	case 0: // short_ad (8 bytes)
		for i := 0; i+8 <= len(adBytes); i += 8 {
			rawLen := binary.LittleEndian.Uint32(adBytes[i : i+4])
			extLoc := binary.LittleEndian.Uint32(adBytes[i+4 : i+8])
			extLen := int64(rawLen & 0x3FFFFFFF)
			if extLen == 0 {
				continue
			}
			extents = append(extents, UDFExtent{
				ISOOffset: int64(u.partStart+extLoc) * int64(u.blockSize),
				Length:    extLen,
			})
		}
	case 1: // long_ad (16 bytes)
		for i := 0; i+16 <= len(adBytes); i += 16 {
			rawLen := binary.LittleEndian.Uint32(adBytes[i : i+4])
			extLoc := binary.LittleEndian.Uint32(adBytes[i+4 : i+8])
			extLen := int64(rawLen & 0x3FFFFFFF)
			if extLen == 0 {
				continue
			}
			extents = append(extents, UDFExtent{
				ISOOffset: int64(u.partStart+extLoc) * int64(u.blockSize),
				Length:    extLen,
			})
		}
	case 3: // inline data
		extents = append(extents, UDFExtent{
			ISOOffset: int64(u.partStart+lba)*int64(u.blockSize) + int64(adOff),
			Length:    int64(lAD),
		})
	default:
		return UDFEntry{}, fmt.Errorf("unsupported AD type %d at LBA %d", adType, lba)
	}

	return UDFEntry{
		fileLBA: lba, Path: relPath,
		Name:    name,
		IsDir:   isDir,
		Size:    infoLen,
		Extents: extents,
	}, nil
}

func decodeDString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	compID := b[0]
	payload := b[1:]
	switch compID {
	case 8:
		var sb strings.Builder
		for _, c := range payload {
			if c == 0 {
				break
			}
			sb.WriteRune(rune(c))
		}
		return sb.String()
	case 16:
		var u16 []uint16
		for i := 0; i+1 < len(payload); i += 2 {
			v := binary.BigEndian.Uint16(payload[i : i+2])
			if v == 0 {
				break
			}
			u16 = append(u16, v)
		}
		return string(utf16.Decode(u16))
	default:
		return strings.TrimRight(string(b), "\x00 ")
	}
}

func normalizeUDFPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimPrefix(p, "/")
	return strings.ToUpper(p)
}
