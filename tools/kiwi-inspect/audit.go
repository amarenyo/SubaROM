package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func exactRouting(raw []byte) (*RoutingBlock, error) {
	b, e := ParseRoutingBlock(raw)
	if e != nil {
		return nil, e
	}
	out, e := EncodeRoutingBlock(b)
	if e != nil {
		return nil, e
	}
	if !bytes.Equal(raw, out) {
		return nil, fmt.Errorf("routing roundtrip mismatch")
	}
	return b, nil
}

func auditRegion(img *UDFImage, dir string) error {
	raw, e := os.ReadFile(filepath.Join(dir, "routing", "stdkir_block.bin"))
	if e != nil {
		return e
	}
	osm, e := exactRouting(raw)
	if e != nil {
		return e
	}
	if len(osm.Nodes) == 0 {
		return fmt.Errorf("empty OSM graph")
	}
	f, e := img.OpenFile("STDKIR.KWI")
	if e != nil {
		return e
	}
	idx, e := ParseKIRIndex(f, f.Size())
	if e != nil {
		return e
	}
	targets := map[int]KIRDirEntry{}
	for _, n := range osm.Nodes {
		hits := idx.FindBlocksAt(n.Lat, n.Lon)
		if len(hits) == 0 {
			return fmt.Errorf("no original routing block for node %d", n.Index)
		}
		targets[hits[0].Index] = hits[0]
	}
	fmt.Printf("OSM nodes=%d links=%d boundary=%d, smallest covering blocks=%d\n", len(osm.Nodes), len(osm.Links), osm.BoundaryNodeCount, len(targets))
	var ids []int
	for id := range targets {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		raw, e := ReadKIRBlockRaw(f, targets[id])
		if e != nil {
			return e
		}
		old, e := exactRouting(raw)
		if e != nil {
			return e
		}
		external, near := 0, 0
		for _, n := range old.Nodes {
			for _, edge := range n.Edges {
				if edge.IsBoundary && edge.TargetBlockID != old.BlockID {
					external++
				}
			}
			if n.FlagsB0&2 == 0 {
				continue
			}
			for _, m := range osm.Nodes {
				if HaversineMeters(n.Lat, n.Lon, m.Lat, m.Lon) < 15 {
					near++
					break
				}
			}
		}
		fmt.Printf("KIR directory %d nodes=%d links=%d boundary=%d external edges=%d boundary within 15m of OSM node=%d\n", id, len(old.Nodes), len(old.Links), old.BoundaryNodeCount, external, near)
	}
	if e = auditAddress(img, dir); e != nil {
		return e
	}
	return auditZoom(img, osm.Nodes[0])
}

func auditAddress(img *UDFImage, dir string) error {
	f, e := img.OpenFile("IDX/SADSR107.IDX")
	if e != nil {
		return e
	}
	orig, e := OpenAddressIndex(f, f.Size())
	if e != nil {
		return e
	}
	cities, e := orig.LoadCities()
	if e != nil {
		return e
	}
	b, e := os.ReadFile(filepath.Join(dir, "address", "sadsr_custom.idx"))
	if e != nil {
		return e
	}
	custom, e := OpenAddressIndex(bytes.NewReader(b), int64(len(b)))
	if e != nil {
		return e
	}
	added, e := custom.LoadCities()
	if e != nil {
		return e
	}
	for i, c := range added {
		var matches []CityRecord
		for _, o := range cities {
			if NormalizeSearchKey(o.KeyName) == NormalizeSearchKey(c.KeyName) || strings.HasPrefix(NormalizeSearchKey(o.KeyName), NormalizeSearchKey(c.KeyName)+",") {
				matches = append(matches, o)
			}
		}
		streets, e := custom.LoadCityStreets(c)
		if e != nil {
			return e
		}
		existing := map[string]bool{}
		if len(matches) == 1 {
			old, e := orig.LoadCityStreets(matches[0])
			if e != nil {
				return e
			}
			for _, s := range old {
				existing[NormalizeSearchKey(s.KeyName)] = true
			}
		}
		overlap, ranges := 0, 0
		for _, s := range streets {
			if existing[NormalizeSearchKey(s.KeyName)] {
				overlap++
			}
			r, e := custom.LoadAddressRanges(s)
			if e != nil {
				return e
			}
			if len(r) != int(s.ARCount) {
				return fmt.Errorf("incomplete range list")
			}
			ranges += len(r)
		}
		fmt.Printf("OSM city %d original matches=%d streets=%d ranges=%d confirmed street key overlaps=%d\n", i, len(matches), len(streets), ranges, overlap)
	}
	return nil
}

func auditZoom(img *UDFImage, n KIRNode) error {
	f, e := img.OpenFile("ALLDATA.KWI")
	if e != nil {
		return e
	}
	for _, d := range []struct {
		name         string
		start, count int
	}{{"level 0", Level0DirStartSec, Level0DirSectors}, {"level 1", Level1DirStartSec, Level1DirSectors}, {"earlier sectors (unclassified)", 4, Level1DirStartSec - 4}} {
		hits, _, e := FindParcelsNear(f, f.Size(), d.start, d.count, n.Lat, n.Lon, 1)
		if e != nil {
			return e
		}
		fmt.Printf("%s nearby parcel candidates=%d", d.name, len(hits))
		if len(hits) == 0 {
			fmt.Println()
			continue
		}
		ptr := hits[0].Ptr
		raw, off, size, e := ReadParcelRaw(f, ptr.PackedAddr, ptr.Len32)
		if e != nil {
			return e
		}
		p, e := ParseParcelBytes(raw, ptr, off, size)
		if e != nil {
			return e
		}
		enc, e := EncodeParcel(p)
		if e != nil {
			return e
		}
		if !bytes.Equal(enc, raw) {
			i := 0
			for i < min(len(raw), len(enc)) && raw[i] == enc[i] {
				i++
			}
			return fmt.Errorf("parcel %08x/%04x header %x mismatch at %x lengths %d/%d frames %+v", ptr.PackedAddr, ptr.Len32, raw[10:14], i, len(raw), len(enc), p.Frames)
		}
		fmt.Printf(" nearest header[10:14]=%x roads=%d roundtrip OK\n", raw[10:14], len(p.Roads))
	}
	return nil
}
