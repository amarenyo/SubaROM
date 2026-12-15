package main

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// OSMNode holds a geographic node and its OSM tags.
type OSMNode struct {
	ID   int64
	Lat  float64
	Lon  float64
	Tags map[string]string
}

// OSMWay holds an ordered node reference sequence and its OSM tags.
type OSMWay struct {
	ID      int64
	NodeIDs []int64
	Tags    map[string]string
}

// OSMRelMember describes one member of an OSM relation.
type OSMRelMember struct {
	Type string // "node", "way", "relation"
	Ref  int64
	Role string
}

// OSMRelation holds an OSM relation (e.g. turn restrictions or multipolygons).
type OSMRelation struct {
	ID      int64
	Members []OSMRelMember
	Tags    map[string]string
}

// OSMDataset holds parsed OpenStreetMap nodes, ways, and relations.
type OSMDataset struct {
	Nodes     map[int64]*OSMNode
	Ways      []*OSMWay
	Relations []*OSMRelation
}

// LoadOSMFile loads an OpenStreetMap extract in .osm, .osm.gz, .xml, or .osm.pbf format.
func LoadOSMFile(path string) (*OSMDataset, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".pbf"):
		return ParseOSMPBF(f)
	case strings.HasSuffix(lower, ".gz"):
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, fmt.Errorf("open gzip OSM %s: %w", path, err)
		}
		defer gz.Close()
		return ParseOSMXML(gz)
	default:
		return ParseOSMXML(f)
	}
}

// ParseOSMXML decodes an OpenStreetMap XML stream into an OSMDataset.
func ParseOSMXML(r io.Reader) (*OSMDataset, error) {
	ds := &OSMDataset{
		Nodes: make(map[int64]*OSMNode),
	}
	dec := xml.NewDecoder(r)

	var curNode *OSMNode
	var curWay *OSMWay
	var curRel *OSMRelation

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse OSM XML: %w", err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "node":
				var id int64
				var lat, lon float64
				for _, a := range el.Attr {
					switch a.Name.Local {
					case "id":
						id, _ = strconv.ParseInt(a.Value, 10, 64)
					case "lat":
						lat, _ = strconv.ParseFloat(a.Value, 64)
					case "lon":
						lon, _ = strconv.ParseFloat(a.Value, 64)
					}
				}
				curNode = &OSMNode{ID: id, Lat: lat, Lon: lon}
			case "way":
				var id int64
				for _, a := range el.Attr {
					if a.Name.Local == "id" {
						id, _ = strconv.ParseInt(a.Value, 10, 64)
					}
				}
				curWay = &OSMWay{ID: id}
			case "relation":
				var id int64
				for _, a := range el.Attr {
					if a.Name.Local == "id" {
						id, _ = strconv.ParseInt(a.Value, 10, 64)
					}
				}
				curRel = &OSMRelation{ID: id}
			case "nd":
				if curWay != nil {
					for _, a := range el.Attr {
						if a.Name.Local == "ref" {
							ref, err := strconv.ParseInt(a.Value, 10, 64)
							if err == nil {
								curWay.NodeIDs = append(curWay.NodeIDs, ref)
							}
						}
					}
				}
			case "member":
				if curRel != nil {
					var m OSMRelMember
					for _, a := range el.Attr {
						switch a.Name.Local {
						case "type":
							m.Type = a.Value
						case "ref":
							m.Ref, _ = strconv.ParseInt(a.Value, 10, 64)
						case "role":
							m.Role = a.Value
						}
					}
					curRel.Members = append(curRel.Members, m)
				}
			case "tag":
				var k, v string
				for _, a := range el.Attr {
					switch a.Name.Local {
					case "k":
						k = a.Value
					case "v":
						v = a.Value
					}
				}
				if k != "" {
					switch {
					case curNode != nil:
						if curNode.Tags == nil {
							curNode.Tags = make(map[string]string)
						}
						curNode.Tags[k] = v
					case curWay != nil:
						if curWay.Tags == nil {
							curWay.Tags = make(map[string]string)
						}
						curWay.Tags[k] = v
					case curRel != nil:
						if curRel.Tags == nil {
							curRel.Tags = make(map[string]string)
						}
						curRel.Tags[k] = v
					}
				}
			}
		case xml.EndElement:
			switch el.Name.Local {
			case "node":
				if curNode != nil {
					ds.Nodes[curNode.ID] = curNode
					curNode = nil
				}
			case "way":
				if curWay != nil {
					ds.Ways = append(ds.Ways, curWay)
					curWay = nil
				}
			case "relation":
				if curRel != nil {
					ds.Relations = append(ds.Relations, curRel)
					curRel = nil
				}
			}
		}
	}
	return ds, nil
}

// ParseOSMPBF decodes an OpenStreetMap Protocol Buffer Binary (.osm.pbf) stream using pure Go stdlib.
func ParseOSMPBF(r io.Reader) (*OSMDataset, error) {
	ds := &OSMDataset{
		Nodes: make(map[int64]*OSMNode),
	}
	var hdrLenBuf [4]byte
	for {
		_, err := io.ReadFull(r, hdrLenBuf[:])
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read PBF BlobHeader length: %w", err)
		}
		hdrLen := binary.BigEndian.Uint32(hdrLenBuf[:])
		if hdrLen == 0 || hdrLen > 64*1024 {
			return nil, fmt.Errorf("invalid PBF BlobHeader size %d", hdrLen)
		}
		hdrBuf := make([]byte, hdrLen)
		if _, err := io.ReadFull(r, hdrBuf); err != nil {
			return nil, fmt.Errorf("read PBF BlobHeader: %w", err)
		}
		blobType, dataSize, err := decodePBFBlobHeader(hdrBuf)
		if err != nil {
			return nil, err
		}
		if dataSize <= 0 || dataSize > 64*1024*1024 {
			return nil, fmt.Errorf("invalid PBF Blob size %d", dataSize)
		}
		blobBuf := make([]byte, dataSize)
		if _, err := io.ReadFull(r, blobBuf); err != nil {
			return nil, fmt.Errorf("read PBF Blob payload: %w", err)
		}
		if blobType != "OSMData" {
			continue
		}
		raw, err := decodePBFBlobPayload(blobBuf)
		if err != nil {
			return nil, err
		}
		if err := decodePBFPrimitiveBlock(raw, ds); err != nil {
			return nil, err
		}
	}
	return ds, nil
}

func readProtoVarint(b []byte, pos int) (uint64, int, error) {
	v, n := binary.Uvarint(b[pos:])
	if n <= 0 {
		return 0, pos, fmt.Errorf("invalid protobuf varint at offset %d", pos)
	}
	return v, pos + n, nil
}

func skipProtoField(b []byte, pos int, wireType uint64) (int, error) {
	switch wireType {
	case 0: // varint
		_, np, err := readProtoVarint(b, pos)
		return np, err
	case 1: // 64-bit
		if pos+8 > len(b) {
			return pos, io.ErrUnexpectedEOF
		}
		return pos + 8, nil
	case 2: // length-delimited
		ln, np, err := readProtoVarint(b, pos)
		if err != nil {
			return pos, err
		}
		if np+int(ln) > len(b) {
			return pos, io.ErrUnexpectedEOF
		}
		return np + int(ln), nil
	case 5: // 32-bit
		if pos+4 > len(b) {
			return pos, io.ErrUnexpectedEOF
		}
		return pos + 4, nil
	default:
		return pos, fmt.Errorf("unsupported protobuf wire type %d", wireType)
	}
}

func protoZigZag64(u uint64) int64 {
	return int64(u>>1) ^ -int64(u&1)
}

func readPackedVarints(data []byte) ([]uint64, error) {
	var out []uint64
	pos := 0
	for pos < len(data) {
		v, np, err := readProtoVarint(data, pos)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		pos = np
	}
	return out, nil
}

func decodePBFBlobHeader(b []byte) (blobType string, dataSize int32, err error) {
	pos := 0
	for pos < len(b) {
		tag, np, err := readProtoVarint(b, pos)
		if err != nil {
			return "", 0, err
		}
		pos = np
		fieldNum := tag >> 3
		wire := tag & 7
		switch {
		case fieldNum == 1 && wire == 2:
			ln, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return "", 0, err
			}
			pos = np2
			if pos+int(ln) > len(b) {
				return "", 0, io.ErrUnexpectedEOF
			}
			blobType = string(b[pos : pos+int(ln)])
			pos += int(ln)
		case fieldNum == 3 && wire == 0:
			v, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return "", 0, err
			}
			pos = np2
			dataSize = int32(v)
		default:
			pos, err = skipProtoField(b, pos, wire)
			if err != nil {
				return "", 0, err
			}
		}
	}
	return blobType, dataSize, nil
}

func decodePBFBlobPayload(b []byte) ([]byte, error) {
	var raw, zlibData []byte
	pos := 0
	for pos < len(b) {
		tag, np, err := readProtoVarint(b, pos)
		if err != nil {
			return nil, err
		}
		pos = np
		fieldNum := tag >> 3
		wire := tag & 7
		switch {
		case fieldNum == 1 && wire == 2:
			ln, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return nil, err
			}
			pos = np2
			if pos+int(ln) > len(b) {
				return nil, io.ErrUnexpectedEOF
			}
			raw = b[pos : pos+int(ln)]
			pos += int(ln)
		case fieldNum == 3 && wire == 2:
			ln, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return nil, err
			}
			pos = np2
			if pos+int(ln) > len(b) {
				return nil, io.ErrUnexpectedEOF
			}
			zlibData = b[pos : pos+int(ln)]
			pos += int(ln)
		default:
			pos, err = skipProtoField(b, pos, wire)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(raw) > 0 {
		return raw, nil
	}
	if len(zlibData) > 0 {
		zr, err := zlib.NewReader(bytes.NewReader(zlibData))
		if err != nil {
			return nil, fmt.Errorf("open zlib PBF blob: %w", err)
		}
		defer zr.Close()
		out, err := io.ReadAll(zr)
		if err != nil {
			return nil, fmt.Errorf("decompress zlib PBF blob: %w", err)
		}
		return out, nil
	}
	return nil, fmt.Errorf("PBF Blob contains neither raw nor zlib_data")
}

func decodePBFPrimitiveBlock(b []byte, ds *OSMDataset) error {
	var strTable []string
	var groups [][]byte
	granularity := int64(100)
	var latOffset, lonOffset int64

	pos := 0
	for pos < len(b) {
		tag, np, err := readProtoVarint(b, pos)
		if err != nil {
			return err
		}
		pos = np
		fieldNum := tag >> 3
		wire := tag & 7
		switch {
		case fieldNum == 1 && wire == 2:
			ln, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return err
			}
			pos = np2
			if pos+int(ln) > len(b) {
				return io.ErrUnexpectedEOF
			}
			st, err := decodePBFStringTable(b[pos : pos+int(ln)])
			if err != nil {
				return err
			}
			strTable = st
			pos += int(ln)
		case fieldNum == 2 && wire == 2:
			ln, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return err
			}
			pos = np2
			if pos+int(ln) > len(b) {
				return io.ErrUnexpectedEOF
			}
			groups = append(groups, b[pos:pos+int(ln)])
			pos += int(ln)
		case fieldNum == 17 && wire == 0:
			v, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return err
			}
			pos = np2
			granularity = int64(v)
		case fieldNum == 19 && wire == 0:
			v, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return err
			}
			pos = np2
			latOffset = int64(v)
		case fieldNum == 20 && wire == 0:
			v, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return err
			}
			pos = np2
			lonOffset = int64(v)
		default:
			pos, err = skipProtoField(b, pos, wire)
			if err != nil {
				return err
			}
		}
	}

	for _, g := range groups {
		if err := decodePBFPrimitiveGroup(g, strTable, granularity, latOffset, lonOffset, ds); err != nil {
			return err
		}
	}
	return nil
}

func decodePBFStringTable(b []byte) ([]string, error) {
	var out []string
	pos := 0
	for pos < len(b) {
		tag, np, err := readProtoVarint(b, pos)
		if err != nil {
			return nil, err
		}
		pos = np
		fieldNum := tag >> 3
		wire := tag & 7
		if fieldNum == 1 && wire == 2 {
			ln, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return nil, err
			}
			pos = np2
			if pos+int(ln) > len(b) {
				return nil, io.ErrUnexpectedEOF
			}
			out = append(out, string(b[pos:pos+int(ln)]))
			pos += int(ln)
		} else {
			pos, err = skipProtoField(b, pos, wire)
			if err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func decodePBFPrimitiveGroup(b []byte, strTable []string, gran, latOff, lonOff int64, ds *OSMDataset) error {
	pos := 0
	for pos < len(b) {
		tag, np, err := readProtoVarint(b, pos)
		if err != nil {
			return err
		}
		pos = np
		fieldNum := tag >> 3
		wire := tag & 7
		if wire != 2 {
			pos, err = skipProtoField(b, pos, wire)
			if err != nil {
				return err
			}
			continue
		}
		ln, np2, err := readProtoVarint(b, pos)
		if err != nil {
			return err
		}
		pos = np2
		if pos+int(ln) > len(b) {
			return io.ErrUnexpectedEOF
		}
		sub := b[pos : pos+int(ln)]
		pos += int(ln)

		switch fieldNum {
		case 1: // Node
			nd, err := decodePBFNode(sub, strTable, gran, latOff, lonOff)
			if err != nil {
				return err
			}
			ds.Nodes[nd.ID] = nd
		case 2: // DenseNodes
			if err := decodePBFDenseNodes(sub, strTable, gran, latOff, lonOff, ds); err != nil {
				return err
			}
		case 3: // Way
			w, err := decodePBFWay(sub, strTable)
			if err != nil {
				return err
			}
			ds.Ways = append(ds.Ways, w)
		case 4: // Relation
			rel, err := decodePBFRelation(sub, strTable)
			if err != nil {
				return err
			}
			ds.Relations = append(ds.Relations, rel)
		}
	}
	return nil
}

func pbfTagsFromPairs(keys, vals []uint64, strTable []string) map[string]string {
	if len(keys) == 0 || len(keys) != len(vals) {
		return nil
	}
	tags := make(map[string]string, len(keys))
	for i := range keys {
		ki, vi := int(keys[i]), int(vals[i])
		if ki < len(strTable) && vi < len(strTable) {
			tags[strTable[ki]] = strTable[vi]
		}
	}
	return tags
}

func decodeScalarOrPacked(b []byte, pos int, wire uint64, dst *[]uint64) (int, error) {
	if wire == 2 {
		ln, np, err := readProtoVarint(b, pos)
		if err != nil {
			return pos, err
		}
		if np+int(ln) > len(b) {
			return pos, io.ErrUnexpectedEOF
		}
		vals, err := readPackedVarints(b[np : np+int(ln)])
		if err != nil {
			return pos, err
		}
		*dst = append(*dst, vals...)
		return np + int(ln), nil
	}
	v, np, err := readProtoVarint(b, pos)
	if err != nil {
		return pos, err
	}
	*dst = append(*dst, v)
	return np, nil
}

func decodePBFNode(b []byte, strTable []string, gran, latOff, lonOff int64) (*OSMNode, error) {
	var id, latRaw, lonRaw int64
	var keys, vals []uint64
	pos := 0
	for pos < len(b) {
		tag, np, err := readProtoVarint(b, pos)
		if err != nil {
			return nil, err
		}
		pos = np
		fieldNum := tag >> 3
		wire := tag & 7
		switch fieldNum {
		case 1:
			v, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return nil, err
			}
			pos = np2
			id = protoZigZag64(v)
		case 2:
			pos, err = decodeScalarOrPacked(b, pos, wire, &keys)
			if err != nil {
				return nil, err
			}
		case 3:
			pos, err = decodeScalarOrPacked(b, pos, wire, &vals)
			if err != nil {
				return nil, err
			}
		case 8:
			v, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return nil, err
			}
			pos = np2
			latRaw = protoZigZag64(v)
		case 9:
			v, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return nil, err
			}
			pos = np2
			lonRaw = protoZigZag64(v)
		default:
			pos, err = skipProtoField(b, pos, wire)
			if err != nil {
				return nil, err
			}
		}
	}
	return &OSMNode{
		ID:   id,
		Lat:  1e-9 * float64(latOff+gran*latRaw),
		Lon:  1e-9 * float64(lonOff+gran*lonRaw),
		Tags: pbfTagsFromPairs(keys, vals, strTable),
	}, nil
}

func decodePBFDenseNodes(b []byte, strTable []string, gran, latOff, lonOff int64, ds *OSMDataset) error {
	var ids, lats, lons, keysVals []uint64
	pos := 0
	for pos < len(b) {
		tag, np, err := readProtoVarint(b, pos)
		if err != nil {
			return err
		}
		pos = np
		fieldNum := tag >> 3
		wire := tag & 7
		switch fieldNum {
		case 1:
			pos, err = decodeScalarOrPacked(b, pos, wire, &ids)
		case 8:
			pos, err = decodeScalarOrPacked(b, pos, wire, &lats)
		case 9:
			pos, err = decodeScalarOrPacked(b, pos, wire, &lons)
		case 10:
			pos, err = decodeScalarOrPacked(b, pos, wire, &keysVals)
		default:
			pos, err = skipProtoField(b, pos, wire)
		}
		if err != nil {
			return err
		}
	}

	var curID, curLat, curLon int64
	kvIdx := 0
	for i := 0; i < len(ids); i++ {
		curID += protoZigZag64(ids[i])
		if i < len(lats) {
			curLat += protoZigZag64(lats[i])
		}
		if i < len(lons) {
			curLon += protoZigZag64(lons[i])
		}
		var tags map[string]string
		for kvIdx < len(keysVals) {
			k := int(keysVals[kvIdx])
			kvIdx++
			if k == 0 {
				break
			}
			if kvIdx >= len(keysVals) {
				break
			}
			v := int(keysVals[kvIdx])
			kvIdx++
			if k < len(strTable) && v < len(strTable) {
				if tags == nil {
					tags = make(map[string]string)
				}
				tags[strTable[k]] = strTable[v]
			}
		}
		ds.Nodes[curID] = &OSMNode{
			ID:   curID,
			Lat:  1e-9 * float64(latOff+gran*curLat),
			Lon:  1e-9 * float64(lonOff+gran*curLon),
			Tags: tags,
		}
	}
	return nil
}

func decodePBFWay(b []byte, strTable []string) (*OSMWay, error) {
	var id uint64
	var keys, vals, refs []uint64
	pos := 0
	for pos < len(b) {
		tag, np, err := readProtoVarint(b, pos)
		if err != nil {
			return nil, err
		}
		pos = np
		fieldNum := tag >> 3
		wire := tag & 7
		switch fieldNum {
		case 1:
			v, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return nil, err
			}
			pos = np2
			id = v
		case 2:
			pos, err = decodeScalarOrPacked(b, pos, wire, &keys)
			if err != nil {
				return nil, err
			}
		case 3:
			pos, err = decodeScalarOrPacked(b, pos, wire, &vals)
			if err != nil {
				return nil, err
			}
		case 8:
			pos, err = decodeScalarOrPacked(b, pos, wire, &refs)
			if err != nil {
				return nil, err
			}
		default:
			pos, err = skipProtoField(b, pos, wire)
			if err != nil {
				return nil, err
			}
		}
	}

	nodeIDs := make([]int64, len(refs))
	var curRef int64
	for i, rv := range refs {
		curRef += protoZigZag64(rv)
		nodeIDs[i] = curRef
	}
	return &OSMWay{
		ID:      int64(id),
		NodeIDs: nodeIDs,
		Tags:    pbfTagsFromPairs(keys, vals, strTable),
	}, nil
}

func decodePBFRelation(b []byte, strTable []string) (*OSMRelation, error) {
	var id uint64
	var keys, vals, rolesSID, memIDs, types []uint64
	pos := 0
	for pos < len(b) {
		tag, np, err := readProtoVarint(b, pos)
		if err != nil {
			return nil, err
		}
		pos = np
		fieldNum := tag >> 3
		wire := tag & 7
		switch fieldNum {
		case 1:
			v, np2, err := readProtoVarint(b, pos)
			if err != nil {
				return nil, err
			}
			pos = np2
			id = v
		case 2:
			pos, err = decodeScalarOrPacked(b, pos, wire, &keys)
			if err != nil {
				return nil, err
			}
		case 3:
			pos, err = decodeScalarOrPacked(b, pos, wire, &vals)
			if err != nil {
				return nil, err
			}
		case 8:
			pos, err = decodeScalarOrPacked(b, pos, wire, &rolesSID)
			if err != nil {
				return nil, err
			}
		case 9:
			pos, err = decodeScalarOrPacked(b, pos, wire, &memIDs)
			if err != nil {
				return nil, err
			}
		case 10:
			pos, err = decodeScalarOrPacked(b, pos, wire, &types)
			if err != nil {
				return nil, err
			}
		default:
			pos, err = skipProtoField(b, pos, wire)
			if err != nil {
				return nil, err
			}
		}
	}

	members := make([]OSMRelMember, len(memIDs))
	var curMem int64
	for i, mv := range memIDs {
		curMem += protoZigZag64(mv)
		tStr := "node"
		if i < len(types) {
			switch types[i] {
			case 1:
				tStr = "way"
			case 2:
				tStr = "relation"
			}
		}
		var role string
		if i < len(rolesSID) && int(rolesSID[i]) < len(strTable) {
			role = strTable[int(rolesSID[i])]
		}
		members[i] = OSMRelMember{
			Type: tStr,
			Ref:  curMem,
			Role: role,
		}
	}
	return &OSMRelation{
		ID:      int64(id),
		Members: members,
		Tags:    pbfTagsFromPairs(keys, vals, strTable),
	}, nil
}
