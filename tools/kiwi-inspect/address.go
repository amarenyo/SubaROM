package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strings"
)

// AddressIndex provides zero-copy access and geocoding over a DENSO DFSR address database (e.g. IDX/SADSR107.IDX).
type AddressIndex struct {
	r         io.ReaderAt
	FileSize  int64
	Table1Off int64 // SRHA (CITY) header offset
	CityP2Off int64
	CityP3Off int64
	CityP4Off int64
	CityP4End int64
	CityP5Off int64 // STREET ADDRESS/CITY child DFSR header offset
	SCP2Off   int64
	SCP3Off   int64
	SCP4Off   int64
	SCP4End   int64
	ARP3Off   int64
	ARP4Off   int64
	ARP4End   int64
	cities    []CityRecord
}

// CityRecord represents one decoded CITY P4 (`DCTFREAL`) record.
type CityRecord struct {
	Index           int
	PrevWords       uint8
	CurWords        uint8
	Tag4            [4]byte // "ARCD"
	AreaCode        uint32
	FGFZ            byte
	KeyName         string
	DisplayName     string
	HasExplicitName bool
	STFG            byte
	NXKDFN          byte
	SCTrieWordOff   uint32
	RLXYFlag        byte
	RawLat24        uint32
	RawLon24        uint32
	Lat             float64
	Lon             float64
	PadBytes        []byte
}

// StreetRecord represents one decoded STREET ADDRESS/CITY P4 (`DCTFREAL`) record.
type StreetRecord struct {
	PrevWords       uint8
	CurWords        uint8
	FGFZ            byte
	STFG            [2]byte
	StreetID        uint32
	NXKDFN          byte
	ARWordOff       uint32
	ARCount         uint32
	KeyName         string
	DisplayName     string
	HasExplicitName bool
	PadBytes        []byte
}

// AddressRangeRecord represents one decoded ADDRESS RANGE P4 (`DCTFREAL`) house-number & coordinate record.
type AddressRangeRecord struct {
	PrevWords       uint8
	CurWords        uint8
	FGSA            byte
	AreaCodes       []uint32
	RawLat24        uint32
	RawLon24        uint32
	Lat             float64
	Lon             float64
	LinkID          uint32
	STFG            byte
	ZipCode         string
	HouseA          uint32
	HouseB          uint32
	HasHouseNums    bool
	ExtraBeforeSTAD []byte
	ExtraAfterSTAD  []byte
}

// GeocodeResult describes a resolved address match from IDX/SADSR1xx.IDX.
type GeocodeResult struct {
	City            CityRecord
	Street          *StreetRecord
	Range           *AddressRangeRecord
	Lat             float64
	Lon             float64
	LinkID          uint32
	MatchedHouseNum int
	MatchType       string // "city", "street", "house_exact", "house_nearest"
}

// OpenAddressIndex parses the DFSR container hierarchy in IDX/SADSR1xx.IDX using dynamic self-file pointers.
func OpenAddressIndex(r io.ReaderAt, fileSize int64) (*AddressIndex, error) {
	if fileSize < 0x300 {
		return nil, fmt.Errorf("address index too small (%d bytes)", fileSize)
	}
	hdr := make([]byte, 0x400)
	n, err := r.ReadAt(hdr, 0)
	if err != nil && err != io.EOF {
		return nil, err
	}
	hdr = hdr[:n]
	if string(hdr[0:4]) != "DFSR" {
		return nil, fmt.Errorf("unexpected magic %q (expected DFSR)", hdr[0:4])
	}
	firstTblW := binary.BigEndian.Uint32(hdr[8:12])
	table1Off := int64(0x10) + int64(firstTblW)*2
	if table1Off <= 0 || table1Off+64 > int64(len(hdr)) {
		return nil, fmt.Errorf("invalid CITY SRHA offset 0x%X", table1Off)
	}

	cityPtrs := extractDFSRPointers(hdr[table1Off:])
	if len(cityPtrs) < 5 {
		return nil, fmt.Errorf("expected 5 pointers in CITY SRHA header, got %d", len(cityPtrs))
	}

	ai := &AddressIndex{
		r:         r,
		FileSize:  fileSize,
		Table1Off: table1Off,
		CityP2Off: int64(cityPtrs[1]) * 2,
		CityP3Off: int64(cityPtrs[2]) * 2,
		CityP4Off: int64(cityPtrs[3]) * 2,
		CityP5Off: int64(cityPtrs[4]) * 2,
	}
	ai.CityP4End = ai.CityP5Off
	if ai.CityP4End <= ai.CityP4Off || ai.CityP4End > fileSize {
		return nil, fmt.Errorf("invalid CITY P4 range [0x%X..0x%X]", ai.CityP4Off, ai.CityP4End)
	}

	// Read child DFSR table: STREET ADDRESS/CITY at CityP5Off
	scHdr := make([]byte, 0x300)
	if _, err := r.ReadAt(scHdr, ai.CityP5Off); err != nil && err != io.EOF {
		return nil, err
	}
	scPtrs := extractDFSRPointers(scHdr)
	if len(scPtrs) < 5 {
		return nil, fmt.Errorf("expected 5 pointers in STREET/CITY header at 0x%X, got %d", ai.CityP5Off, len(scPtrs))
	}
	ai.SCP2Off = int64(scPtrs[1]) * 2
	ai.SCP3Off = int64(scPtrs[2]) * 2
	ai.SCP4Off = int64(scPtrs[3]) * 2
	arHdrOff := int64(scPtrs[4]) * 2
	ai.SCP4End = arHdrOff

	// Read child SRT1 table: ADDRESS RANGE at arHdrOff
	arHdr := make([]byte, 0x300)
	if _, err := r.ReadAt(arHdr, arHdrOff); err != nil && err != io.EOF {
		return nil, err
	}
	arPtrs := extractDFSRPointers(arHdr)
	if len(arPtrs) < 2 {
		return nil, fmt.Errorf("expected 2 pointers in ADDRESS RANGE header at 0x%X, got %d", arHdrOff, len(arPtrs))
	}
	ai.ARP3Off = int64(arPtrs[0]) * 2
	ai.ARP4Off = int64(arPtrs[1]) * 2
	ai.ARP4End = fileSize

	return ai, nil
}

// extractDFSRPointers extracts uint32 BE word offsets paired with "IDX/SADSR" entries inside a DFSR header slice.
func extractDFSRPointers(hdr []byte) []uint32 {
	return dfsrPointers(hdr, []byte("IDX/SADSR"))
}
func dfsrPointers(hdr, marker []byte) []uint32 {
	var ptrs []uint32
	pos := 6
	for pos+len(marker) <= len(hdr) {
		rel := bytes.Index(hdr[pos:], marker)
		if rel < 0 {
			break
		}
		abs := pos + rel
		wordOff := binary.BigEndian.Uint32(hdr[abs-6 : abs-2])
		ptrs = append(ptrs, wordOff)
		pos = abs + len(marker)
	}
	return ptrs
}

// LoadCities reads and decodes all CITY P4 records once, caching the result on AddressIndex.
func (ai *AddressIndex) LoadCities() ([]CityRecord, error) {
	if ai.cities != nil {
		return ai.cities, nil
	}
	sz := ai.CityP4End - ai.CityP4Off
	if sz <= 0 || sz > 32*1024*1024 {
		return nil, fmt.Errorf("invalid CITY P4 size %d", sz)
	}
	buf := make([]byte, sz)
	if _, err := ai.r.ReadAt(buf, ai.CityP4Off); err != nil && err != io.EOF {
		return nil, err
	}

	var cities []CityRecord
	pos := 0
	for pos+2 <= len(buf) {
		curW := int(buf[pos+1])
		if curW == 0 {
			break
		}
		recLen := curW * 2
		if pos+recLen > len(buf) {
			break
		}
		rec, err := DecodeCityRecord(len(cities), buf[pos:pos+recLen])
		if err != nil {
			return nil, fmt.Errorf("city record #%d at +0x%X: %w", len(cities), pos, err)
		}
		cities = append(cities, rec)
		pos += recLen
	}
	ai.cities = cities
	return ai.cities, nil
}

// DecodeCityRecord decodes one CITY P4 (`DCTFREAL`) record.
func DecodeCityRecord(idx int, b []byte) (CityRecord, error) {
	if len(b) < 25 {
		return CityRecord{}, fmt.Errorf("city record too short (%d B)", len(b))
	}
	c := CityRecord{
		Index:     idx,
		PrevWords: b[0],
		CurWords:  b[1],
		AreaCode:  binary.BigEndian.Uint32(b[6:10]),
		FGFZ:      b[10],
	}
	copy(c.Tag4[:], b[2:6])

	klen := int(b[11])
	pos := 12
	if pos+klen+7 > len(b) {
		return CityRecord{}, fmt.Errorf("city key overflows record")
	}
	c.KeyName = latin1BytesToUTF8(b[pos : pos+klen])
	pos += klen

	c.STFG = b[pos]
	c.NXKDFN = b[pos+1]
	c.SCTrieWordOff = binary.BigEndian.Uint32(b[pos+2 : pos+6])
	pos += 6

	nlen := int(b[pos])
	pos++
	if pos+nlen+7 > len(b) {
		return CityRecord{}, fmt.Errorf("city display name overflows record")
	}
	if nlen > 0 {
		c.HasExplicitName = true
		c.DisplayName = latin1BytesToUTF8(b[pos : pos+nlen])
		pos += nlen
	} else {
		c.DisplayName = c.KeyName
	}

	c.RLXYFlag = b[pos]
	c.RawLat24 = readUint24BE(b[pos+1 : pos+4])
	c.RawLon24 = readUint24BE(b[pos+4 : pos+7])
	c.Lat = DecodeKiwiCoord24(c.RawLat24)
	c.Lon = DecodeKiwiCoord24(c.RawLon24)
	pos += 7

	if pos < len(b) {
		c.PadBytes = append([]byte(nil), b[pos:]...)
	}
	return c, nil
}

// EncodeCityRecord serializes a CityRecord back to exact CITY P4 bytes.
func EncodeCityRecord(c CityRecord) []byte {
	keyBytes := utf8ToLatin1(c.KeyName)
	var nameBytes []byte
	if c.HasExplicitName || c.DisplayName != c.KeyName {
		nameBytes = utf8ToLatin1(c.DisplayName)
	}
	rawLen := 12 + len(keyBytes) + 6 + 1 + len(nameBytes) + 7
	padLen := len(c.PadBytes)
	if padLen == 0 && rawLen%2 != 0 {
		padLen = 1
	}
	totalLen := rawLen + padLen
	out := make([]byte, totalLen)
	out[0] = c.PrevWords
	out[1] = uint8(totalLen / 2)
	copy(out[2:6], c.Tag4[:])
	binary.BigEndian.PutUint32(out[6:10], c.AreaCode)
	out[10] = c.FGFZ
	out[11] = byte(len(keyBytes))
	pos := 12
	copy(out[pos:], keyBytes)
	pos += len(keyBytes)

	out[pos] = c.STFG
	out[pos+1] = c.NXKDFN
	binary.BigEndian.PutUint32(out[pos+2:pos+6], c.SCTrieWordOff)
	pos += 6

	out[pos] = byte(len(nameBytes))
	pos++
	copy(out[pos:], nameBytes)
	pos += len(nameBytes)

	out[pos] = c.RLXYFlag
	writeUint24BE(out[pos+1:pos+4], c.RawLat24)
	writeUint24BE(out[pos+4:pos+7], c.RawLon24)
	pos += 7

	if len(c.PadBytes) > 0 {
		copy(out[pos:], c.PadBytes)
	}
	return out
}

// LoadCityStreets reads the SC P2 trie root for city and decodes all FNCT street records from SC P4.
func (ai *AddressIndex) LoadCityStreets(city CityRecord) ([]StreetRecord, error) {
	var root [12]byte
	rootOff := ai.SCP2Off + int64(city.SCTrieWordOff)*2
	if rootOff < ai.SCP2Off || rootOff+12 > ai.FileSize {
		return nil, fmt.Errorf("SC trie root out of bounds at 0x%X", rootOff)
	}
	if _, err := ai.r.ReadAt(root[:], rootOff); err != nil && err != io.EOF {
		return nil, err
	}
	fnst := binary.BigEndian.Uint32(root[0:4])
	fnct := int(binary.BigEndian.Uint32(root[4:8]))
	if fnct == 0 {
		return nil, nil
	}

	startOff := ai.SCP4Off + int64(fnst)*2
	maxRead := int64(fnct) * 96
	if startOff+maxRead > ai.SCP4End {
		maxRead = ai.SCP4End - startOff
	}
	if maxRead <= 0 {
		return nil, fmt.Errorf("invalid SC P4 read window at 0x%X", startOff)
	}

	buf := make([]byte, maxRead)
	n, err := ai.r.ReadAt(buf, startOff)
	if err != nil && err != io.EOF {
		return nil, err
	}
	buf = buf[:n]

	streets := make([]StreetRecord, 0, fnct)
	pos := 0
	for len(streets) < fnct && pos+2 <= len(buf) {
		curW := int(buf[pos+1])
		if curW == 0 {
			break
		}
		recLen := curW * 2
		if pos+recLen > len(buf) {
			break
		}
		st, err := DecodeStreetRecord(buf[pos : pos+recLen])
		if err != nil {
			return nil, fmt.Errorf("street record #%d in %q: %w", len(streets), city.KeyName, err)
		}
		streets = append(streets, st)
		pos += recLen
	}
	return streets, nil
}

// DecodeStreetRecord decodes one STREET ADDRESS/CITY P4 (`DCTFREAL`) record.
func DecodeStreetRecord(b []byte) (StreetRecord, error) {
	if len(b) < 20 {
		return StreetRecord{}, fmt.Errorf("street record too short (%d B)", len(b))
	}
	st := StreetRecord{
		PrevWords: b[0],
		CurWords:  b[1],
		FGFZ:      b[2],
		StreetID:  binary.BigEndian.Uint32(b[5:9]),
		NXKDFN:    b[9],
		ARWordOff: binary.BigEndian.Uint32(b[10:14]),
		ARCount:   binary.BigEndian.Uint32(b[14:18]),
	}
	copy(st.STFG[:], b[3:5])

	klen := int(b[18])
	pos := 19
	if pos+klen+1 > len(b) {
		return StreetRecord{}, fmt.Errorf("street key overflows record")
	}
	st.KeyName = latin1BytesToUTF8(b[pos : pos+klen])
	pos += klen

	nlen := int(b[pos])
	pos++
	if pos+nlen > len(b) {
		return StreetRecord{}, fmt.Errorf("street display name overflows record")
	}
	if nlen > 0 {
		st.HasExplicitName = true
		st.DisplayName = latin1BytesToUTF8(b[pos : pos+nlen])
		pos += nlen
	} else {
		st.DisplayName = st.KeyName
	}

	if pos < len(b) {
		st.PadBytes = append([]byte(nil), b[pos:]...)
	}
	return st, nil
}

// EncodeStreetRecord serializes a StreetRecord back into exact STREET ADDRESS/CITY P4 bytes.
func EncodeStreetRecord(st StreetRecord) []byte {
	keyBytes := utf8ToLatin1(st.KeyName)
	var nameBytes []byte
	if st.HasExplicitName || st.DisplayName != st.KeyName {
		nameBytes = utf8ToLatin1(st.DisplayName)
	}
	rawLen := 19 + len(keyBytes) + 1 + len(nameBytes)
	padLen := len(st.PadBytes)
	if padLen == 0 && rawLen%2 != 0 {
		padLen = 1
	}
	totalLen := rawLen + padLen
	out := make([]byte, totalLen)
	out[0] = st.PrevWords
	out[1] = uint8(totalLen / 2)
	out[2] = st.FGFZ
	copy(out[3:5], st.STFG[:])
	binary.BigEndian.PutUint32(out[5:9], st.StreetID)
	out[9] = st.NXKDFN
	binary.BigEndian.PutUint32(out[10:14], st.ARWordOff)
	binary.BigEndian.PutUint32(out[14:18], st.ARCount)
	out[18] = byte(len(keyBytes))
	pos := 19
	copy(out[pos:], keyBytes)
	pos += len(keyBytes)
	out[pos] = byte(len(nameBytes))
	pos++
	copy(out[pos:], nameBytes)
	pos += len(nameBytes)
	if len(st.PadBytes) > 0 {
		copy(out[pos:], st.PadBytes)
	}
	return out
}

// LoadAddressRanges reads all st.ARCount ADDRESS RANGE P4 records for a street.
func (ai *AddressIndex) LoadAddressRanges(st StreetRecord) ([]AddressRangeRecord, error) {
	if st.ARCount == 0 {
		return nil, nil
	}
	startOff := ai.ARP4Off + int64(st.ARWordOff)*2
	maxRead := int64(st.ARCount) * 64
	if startOff+maxRead > ai.ARP4End {
		maxRead = ai.ARP4End - startOff
	}
	if maxRead <= 0 {
		return nil, fmt.Errorf("invalid ADDRESS RANGE read window at 0x%X", startOff)
	}
	buf := make([]byte, maxRead)
	n, err := ai.r.ReadAt(buf, startOff)
	if err != nil && err != io.EOF {
		return nil, err
	}
	buf = buf[:n]

	ranges := make([]AddressRangeRecord, 0, st.ARCount)
	pos := 0
	for len(ranges) < int(st.ARCount) && pos+2 <= len(buf) {
		curW := int(buf[pos+1])
		if curW == 0 {
			break
		}
		recLen := curW * 2
		if pos+recLen > len(buf) {
			break
		}
		ar, err := DecodeAddressRangeRecord(buf[pos : pos+recLen])
		if err != nil {
			return nil, fmt.Errorf("address range #%d in %q: %w", len(ranges), st.KeyName, err)
		}
		ranges = append(ranges, ar)
		pos += recLen
	}
	return ranges, nil
}

// DecodeAddressRangeRecord decodes one ADDRESS RANGE P4 (`DCTFREAL`) record.
func DecodeAddressRangeRecord(b []byte) (AddressRangeRecord, error) {
	if len(b) < 20 {
		return AddressRangeRecord{}, fmt.Errorf("address range record too short (%d B)", len(b))
	}
	ar := AddressRangeRecord{
		PrevWords: b[0],
		CurWords:  b[1],
		FGSA:      b[2],
		HouseA:    0xFFFFFFFF,
		HouseB:    0xFFFFFFFF,
	}
	areaCnt := int(b[3])
	pos := 4
	if pos+areaCnt*4+11 > len(b) {
		return AddressRangeRecord{}, fmt.Errorf("area codes overflow record")
	}
	ar.AreaCodes = make([]uint32, areaCnt)
	for i := 0; i < areaCnt; i++ {
		ar.AreaCodes[i] = binary.BigEndian.Uint32(b[pos : pos+4])
		pos += 4
	}

	ar.RawLat24 = readUint24BE(b[pos : pos+3])
	ar.RawLon24 = readUint24BE(b[pos+3 : pos+6])
	ar.Lat = DecodeKiwiCoord24(ar.RawLat24)
	ar.Lon = DecodeKiwiCoord24(ar.RawLon24)
	pos += 6

	ar.LinkID = binary.BigEndian.Uint32(b[pos : pos+4])
	ar.STFG = b[pos+4]
	pos += 5

	if pos < len(b) {
		zlen := int(b[pos])
		if pos+1+zlen <= len(b) {
			if zlen > 0 {
				ar.ZipCode = latin1BytesToUTF8(b[pos+1 : pos+1+zlen])
			}
			pos += 1 + zlen
		} else {
			pos++
		}
	}

	rem := len(b) - pos
	switch {
	case rem == 8:
		ar.HouseA = binary.BigEndian.Uint32(b[pos : pos+4])
		ar.HouseB = binary.BigEndian.Uint32(b[pos+4 : pos+8])
		ar.HasHouseNums = ar.HouseA != 0xFFFFFFFF && ar.HouseB != 0xFFFFFFFF
	case rem == 9 && b[len(b)-1] == 0:
		ar.HouseA = binary.BigEndian.Uint32(b[pos : pos+4])
		ar.HouseB = binary.BigEndian.Uint32(b[pos+4 : pos+8])
		ar.HasHouseNums = ar.HouseA != 0xFFFFFFFF && ar.HouseB != 0xFFFFFFFF
		ar.ExtraAfterSTAD = []byte{0}
	case rem > 8:
		ar.ExtraBeforeSTAD = append([]byte(nil), b[pos:len(b)-8]...)
		ar.HouseA = binary.BigEndian.Uint32(b[len(b)-8 : len(b)-4])
		ar.HouseB = binary.BigEndian.Uint32(b[len(b)-4:])
		ar.HasHouseNums = ar.HouseA != 0xFFFFFFFF && ar.HouseB != 0xFFFFFFFF
	case rem > 0:
		ar.ExtraBeforeSTAD = append([]byte(nil), b[pos:]...)
	}

	return ar, nil
}

// EncodeAddressRangeRecord serializes an AddressRangeRecord back to exact ADDRESS RANGE P4 bytes.
func EncodeAddressRangeRecord(ar AddressRangeRecord) []byte {
	zipBytes := utf8ToLatin1(ar.ZipCode)
	rawLen := 4 + len(ar.AreaCodes)*4 + 6 + 5 + 1 + len(zipBytes) + len(ar.ExtraBeforeSTAD) + 8 + len(ar.ExtraAfterSTAD)
	pad := 0
	if rawLen%2 != 0 {
		pad = 1
	}
	totalLen := rawLen + pad
	out := make([]byte, totalLen)
	out[0] = ar.PrevWords
	out[1] = uint8(totalLen / 2)
	out[2] = ar.FGSA
	out[3] = byte(len(ar.AreaCodes))
	pos := 4
	for _, ac := range ar.AreaCodes {
		binary.BigEndian.PutUint32(out[pos:pos+4], ac)
		pos += 4
	}
	writeUint24BE(out[pos:pos+3], ar.RawLat24)
	writeUint24BE(out[pos+3:pos+6], ar.RawLon24)
	pos += 6
	binary.BigEndian.PutUint32(out[pos:pos+4], ar.LinkID)
	out[pos+4] = ar.STFG
	pos += 5

	out[pos] = byte(len(zipBytes))
	pos++
	copy(out[pos:], zipBytes)
	pos += len(zipBytes)

	if len(ar.ExtraBeforeSTAD) > 0 {
		copy(out[pos:], ar.ExtraBeforeSTAD)
		pos += len(ar.ExtraBeforeSTAD)
	}
	binary.BigEndian.PutUint32(out[pos:pos+4], ar.HouseA)
	binary.BigEndian.PutUint32(out[pos+4:pos+8], ar.HouseB)
	pos += 8
	if len(ar.ExtraAfterSTAD) > 0 {
		copy(out[pos:], ar.ExtraAfterSTAD)
	}
	return out
}

// RangeSpan returns (minHouse, maxHouse) sorted cleanly regardless of street side order.
func (ar AddressRangeRecord) RangeSpan() (uint32, uint32) {
	if !ar.HasHouseNums {
		return 0, 0
	}
	if ar.HouseA <= ar.HouseB {
		return ar.HouseA, ar.HouseB
	}
	return ar.HouseB, ar.HouseA
}

// NormalizeSearchKey uppercases a query and folds European Latin-1 diacritics to ASCII KIWI search keys.
func NormalizeSearchKey(s string) string {
	var sb strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch r {
		case 'ä', 'Ä', 'à', 'À', 'á', 'Á', 'â', 'Â', 'ã', 'Ã', 'å', 'Å':
			sb.WriteByte('A')
		case 'é', 'É', 'è', 'È', 'ê', 'Ê', 'ë', 'Ë':
			sb.WriteByte('E')
		case 'ï', 'Ï', 'î', 'Î', 'ì', 'Ì', 'í', 'Í':
			sb.WriteByte('I')
		case 'ö', 'Ö', 'ò', 'Ò', 'ó', 'Ó', 'ô', 'Ô', 'õ', 'Õ', 'ø', 'Ø':
			sb.WriteByte('O')
		case 'ü', 'Ü', 'ù', 'Ù', 'ú', 'Ú', 'û', 'Û':
			sb.WriteByte('U')
		case 'ç', 'Ç':
			sb.WriteByte('C')
		case 'ñ', 'Ñ':
			sb.WriteByte('N')
		case 'ß':
			sb.WriteString("SS")
		default:
			if r >= 'a' && r <= 'z' {
				sb.WriteRune(r - ('a' - 'A'))
			} else {
				sb.WriteRune(r)
			}
		}
	}
	return sb.String()
}

// Geocode resolves a (city, street, houseNum) query offline against IDX/SADSR1xx.IDX.
func (ai *AddressIndex) Geocode(cityQuery, streetQuery string, houseNum int) ([]GeocodeResult, error) {
	cities, err := ai.LoadCities()
	if err != nil {
		return nil, err
	}
	cq := NormalizeSearchKey(cityQuery)
	if cq == "" {
		return nil, fmt.Errorf("empty city query")
	}

	var exactCities, prefixCities []CityRecord
	for _, c := range cities {
		k := NormalizeSearchKey(c.KeyName)
		if k == cq {
			exactCities = append(exactCities, c)
		} else if strings.HasPrefix(k, cq) {
			prefixCities = append(prefixCities, c)
		}
	}
	matchedCities := exactCities
	if len(matchedCities) == 0 {
		matchedCities = prefixCities
	} else {
		// Also inspect ", <cq>" parent/canonical entries (e.g. "ZURICH, ZURICH") after exact match
		for _, pc := range prefixCities {
			if strings.HasPrefix(NormalizeSearchKey(pc.KeyName), cq+",") {
				matchedCities = append(matchedCities, pc)
			}
		}
	}
	if len(matchedCities) == 0 {
		return nil, fmt.Errorf("city %q not found in address index", cityQuery)
	}

	sq := NormalizeSearchKey(streetQuery)
	if sq == "" {
		res := make([]GeocodeResult, 0, len(matchedCities))
		for _, c := range matchedCities {
			res = append(res, GeocodeResult{
				City:      c,
				Lat:       c.Lat,
				Lon:       c.Lon,
				MatchType: "city",
			})
		}
		return res, nil
	}

	var exactResults, prefixResults, subResults []GeocodeResult
	for _, city := range matchedCities {
		streets, err := ai.LoadCityStreets(city)
		if err != nil {
			continue
		}
		for i := range streets {
			st := streets[i]
			sk := NormalizeSearchKey(st.KeyName)
			sd := NormalizeSearchKey(st.DisplayName)
			rank := 0
			switch {
			case sk == sq || sd == sq:
				rank = 1
			case strings.HasPrefix(sk, sq) || strings.HasPrefix(sd, sq):
				rank = 2
			case strings.Contains(sk, sq) || strings.Contains(sd, sq):
				rank = 3
			default:
				continue
			}

			ranges, _ := ai.LoadAddressRanges(st)
			gr := buildStreetGeocodeResult(city, &st, ranges, houseNum)
			switch rank {
			case 1:
				exactResults = append(exactResults, gr)
			case 2:
				prefixResults = append(prefixResults, gr)
			default:
				subResults = append(subResults, gr)
			}
		}
		if len(exactResults) > 0 && houseNum > 0 && exactResults[0].MatchType == "house_exact" {
			break
		}
	}

	out := exactResults
	if len(out) == 0 {
		out = prefixResults
	}
	if len(out) == 0 {
		out = subResults
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("street %q not found in %q", streetQuery, cityQuery)
	}
	sort.SliceStable(out, func(i, j int) bool {
		score := func(mt string) int {
			switch mt {
			case "house_exact":
				return 0
			case "house_nearest":
				return 1
			default:
				return 2
			}
		}
		return score(out[i].MatchType) < score(out[j].MatchType)
	})
	return out, nil
}

func buildStreetGeocodeResult(city CityRecord, st *StreetRecord, ranges []AddressRangeRecord, houseNum int) GeocodeResult {
	if len(ranges) == 0 {
		return GeocodeResult{
			City:      city,
			Street:    st,
			Lat:       city.Lat,
			Lon:       city.Lon,
			MatchType: "street",
		}
	}
	if houseNum > 0 {
		bestDist := int64(1 << 60)
		var bestRange *AddressRangeRecord
		for i := range ranges {
			if !ranges[i].HasHouseNums {
				continue
			}
			lo, hi := ranges[i].RangeSpan()
			if uint32(houseNum) >= lo && uint32(houseNum) <= hi {
				rCopy := ranges[i]
				return GeocodeResult{
					City:            city,
					Street:          st,
					Range:           &rCopy,
					Lat:             rCopy.Lat,
					Lon:             rCopy.Lon,
					LinkID:          rCopy.LinkID,
					MatchedHouseNum: houseNum,
					MatchType:       "house_exact",
				}
			}
			var d int64
			if uint32(houseNum) < lo {
				d = int64(lo) - int64(houseNum)
			} else {
				d = int64(houseNum) - int64(hi)
			}
			if d < bestDist {
				bestDist = d
				rCopy := ranges[i]
				bestRange = &rCopy
			}
		}
		if bestRange != nil {
			return GeocodeResult{
				City:            city,
				Street:          st,
				Range:           bestRange,
				Lat:             bestRange.Lat,
				Lon:             bestRange.Lon,
				LinkID:          bestRange.LinkID,
				MatchedHouseNum: houseNum,
				MatchType:       "house_nearest",
			}
		}
	}

	mid := ranges[len(ranges)/2]
	return GeocodeResult{
		City:      city,
		Street:    st,
		Range:     &mid,
		Lat:       mid.Lat,
		Lon:       mid.Lon,
		LinkID:    mid.LinkID,
		MatchType: "street",
	}
}

func latin1BytesToUTF8(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return sb.String()
}
