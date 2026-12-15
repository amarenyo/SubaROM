package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	// Level0DLat and Level0DLon are the EU A-Format KIWI Level 0 grid dimensions (1/48° x 1/32°).
	Level0DLat = 1.0 / 48.0
	Level0DLon = 1.0 / 32.0

	// Level0LocalSpan is the parcel-local coordinate extent encoded per Level 0 cell.
	Level0LocalSpan = 4096.0
)

// Level0CellKey identifies one Level 0 KIWI parcel cell in `(latCell, lonCell)` coordinates.
type Level0CellKey struct {
	LatCell int
	LonCell int
}

// Origin returns the SW corner WGS84 coordinates `(originLat, originLon)` of the Level 0 cell.
func (k Level0CellKey) Origin() (lat, lon float64) {
	return float64(k.LatCell) * Level0DLat, float64(k.LonCell) * Level0DLon
}

// FileSlug returns a stable filesystem basename for the cell.
func (k Level0CellKey) FileSlug() string {
	return fmt.Sprintf("L0_%d_%d", k.LatCell, k.LonCell)
}

// CellForCoord maps any WGS84 coordinate to its enclosing Level 0 grid cell.
func CellForCoord(lat, lon float64) Level0CellKey {
	return Level0CellKey{
		LatCell: int(math.Floor(lat / Level0DLat)),
		LonCell: int(math.Floor(lon / Level0DLon)),
	}
}

// CompiledParcel holds one compiled KIWI Level 0 parcel and its metadata.
type CompiledParcel struct {
	Cell       Level0CellKey
	OriginLat  float64
	OriginLon  float64
	Data       []byte
	Parcel     *KiwiParcel
	Roads      int
	Polygons   int
	Labels     int
	OutPath    string
}

// OSMConvertOptions configures OSM -> KIWI compilation.
type OSMConvertOptions struct {
	SourceFile   string
	DefaultCity  string
	BaseLinkID   uint32
	RenderWidth  int
	RenderHeight int
	TestRoutePts [2][2]float64
	HasTestRoute bool
	PatchISOPath string
}

// OSMConvertManifest summarizes all compiled artifacts and optional ALLDATA patch targets.
type OSMConvertManifest struct {
	SourceFile        string           `json:"source_file"`
	DefaultCity       string           `json:"default_city"`
	ParcelCount       int              `json:"parcel_count"`
	RoadLinkCount     int              `json:"road_link_count"`
	BDFPolygons       int              `json:"bdf_feature_count"`
	NDFLabels         int              `json:"ndf_label_count"`
	RoutingNodes      int              `json:"routing_nodes"`
	RoutingLinks      int              `json:"routing_links"`
	OnewayLinks       int              `json:"oneway_links"`
	ProhibTurns       int              `json:"prohibited_turns"`
	AddressCities     int              `json:"address_cities"`
	AddressStreets    int              `json:"address_streets"`
	AddressRanges     int              `json:"address_ranges"`
	Parcels           []ManifestParcel `json:"parcels"`
	RoutingBlockFile  string           `json:"routing_block_file"`
	AddressIndexFile  string           `json:"address_index_file"`
	RenderPNG         string           `json:"render_png,omitempty"`
	RenderSVG         string           `json:"render_svg,omitempty"`
	PatchPlan         []PatchPlanEntry `json:"patch_plan,omitempty"`
	TestRouteMeters   float64          `json:"test_route_meters,omitempty"`
	TestRouteSeconds  float64          `json:"test_route_seconds,omitempty"`
	TestRouteBlocked  int              `json:"test_route_blocked_turns,omitempty"`
}

// ManifestParcel describes one output Level 0 parcel inside manifest.json.
type ManifestParcel struct {
	CellLat   int     `json:"cell_lat"`
	CellLon   int     `json:"cell_lon"`
	OriginLat float64 `json:"origin_lat"`
	OriginLon float64 `json:"origin_lon"`
	File      string  `json:"file"`
	ByteSize  int     `json:"byte_size"`
	Roads     int     `json:"roads"`
	Polygons  int     `json:"polygons"`
	Labels    int     `json:"labels"`
}

// OSMConvertResult holds all compiled in-memory KIWI artifacts and manifest metadata.
type OSMConvertResult struct {
	Parcels      []*CompiledParcel
	RoutingBlock *RoutingBlock
	RoutingBytes []byte
	AddressIndex *AddressIndex
	AddressBytes []byte
	RouteResult  *RouteResult
	Manifest     OSMConvertManifest
}

type roadClassProfile struct {
	LayerSlot      int
	Meta14Flags    uint16
	KIRRoadClass   uint16
	Attr           uint16
}

func classifyOSMHighway(hw string) (roadClassProfile, bool) {
	switch hw {
	case "motorway", "motorway_link":
		return roadClassProfile{LayerSlot: 12, Meta14Flags: 0x0DD0, KIRRoadClass: 0x0C00, Attr: 0x880D}, true
	case "trunk", "trunk_link":
		return roadClassProfile{LayerSlot: 10, Meta14Flags: 0x2C90, KIRRoadClass: 0x6800, Attr: 0x880D}, true
	case "primary", "primary_link":
		return roadClassProfile{LayerSlot: 10, Meta14Flags: 0x2C90, KIRRoadClass: 0x2800, Attr: 0x880D}, true
	case "secondary", "secondary_link":
		return roadClassProfile{LayerSlot: 9, Meta14Flags: 0x3890, KIRRoadClass: 0x2800, Attr: 0x880D}, true
	case "tertiary", "tertiary_link":
		return roadClassProfile{LayerSlot: 7, Meta14Flags: 0x5880, KIRRoadClass: 0x0800, Attr: 0x880D}, true
	case "residential", "unclassified", "living_street", "service", "road":
		return roadClassProfile{LayerSlot: 4, Meta14Flags: 0x7880, KIRRoadClass: 0x0800, Attr: 0x880D}, true
	default:
		return roadClassProfile{}, false
	}
}

type bdfProfile struct {
	Slot        int
	IsPolygon   bool
	FeatureCode uint16
	PtFlags     uint16
	SubHeader   uint16
	HasCountry  bool
	CountryID   uint16
}

func classifyOSMBDF(tags map[string]string, isClosed bool) (bdfProfile, bool) {
	if len(tags) == 0 {
		return bdfProfile{}, false
	}
	nat := tags["natural"]
	ww := tags["waterway"]
	lu := tags["landuse"]
	leis := tags["leisure"]
	rw := tags["railway"]

	if (nat == "water" || ww == "riverbank" || lu == "reservoir" || ww == "dock") && isClosed {
		return bdfProfile{Slot: 7, IsPolygon: true, FeatureCode: 0x0122, PtFlags: 0xE000}, true
	}
	if ww == "river" || ww == "stream" || ww == "canal" {
		return bdfProfile{Slot: 8, IsPolygon: false, FeatureCode: 0x0123, PtFlags: 0xE000}, true
	}
	if (lu == "forest" || nat == "wood") && isClosed {
		return bdfProfile{Slot: 2, IsPolygon: true, FeatureCode: 0x0141, PtFlags: 0xE000}, true
	}
	if (leis == "park" || lu == "grass" || lu == "meadow" || lu == "recreation_ground") && isClosed {
		return bdfProfile{Slot: 5, IsPolygon: true, FeatureCode: 0x0522, PtFlags: 0xE000}, true
	}
	if rw == "rail" || rw == "light_rail" || rw == "tram" {
		return bdfProfile{Slot: 9, IsPolygon: false, FeatureCode: 0x0242, PtFlags: 0xE000}, true
	}
	if (lu == "residential" || lu == "commercial" || lu == "industrial" || lu == "retail") && isClosed {
		return bdfProfile{
			Slot:        20,
			IsPolygon:   true,
			FeatureCode: 0x0131,
			PtFlags:     0xE000,
			HasCountry:  true,
			CountryID:   7,
		}, true
	}
	return bdfProfile{}, false
}

type osmRoadSeg struct {
	LinkIdx      int
	GlobalLinkID uint32
	WayID        int64
	Profile      roadClassProfile
	StreetName   string
	Municipality string
	Ref          string
	DirFlags     uint16 // 0x4000=fwd only, 0x8000=rev only, 0xD813=both
	LengthMeters uint16
	NodeIDs      []int64
	Coords       [][2]float64 // (Lat, Lon)
	StartNodeIdx int
	EndNodeIdx   int
}

type parcelBucket struct {
	Cell   Level0CellKey
	Roads  []SyntheticRoad
	Polys  []SyntheticPolygon
	Labels []SyntheticLabel
}

// ConvertOSMToKiwi compiles an OSMDataset into verified ALLDATA Level 0 parcels, an STDKIR RoutingBlock, and a SADSR AddressIndex.
func ConvertOSMToKiwi(ds *OSMDataset, outDir string, opts OSMConvertOptions) (*OSMConvertResult, error) {
	if ds == nil {
		return nil, fmt.Errorf("nil OSMDataset")
	}
	if opts.BaseLinkID == 0 {
		opts.BaseLinkID = 0x01000001
	}
	if opts.DefaultCity == "" {
		opts.DefaultCity = inferDefaultCity(ds)
	}
	if opts.RenderWidth <= 0 {
		opts.RenderWidth = 1200
	}
	if opts.RenderHeight <= 0 {
		opts.RenderHeight = 900
	}

	buckets := make(map[Level0CellKey]*parcelBucket)
	getBucket := func(cell Level0CellKey) *parcelBucket {
		b := buckets[cell]
		if b == nil {
			b = &parcelBucket{Cell: cell}
			buckets[cell] = b
		}
		return b
	}

	// 1. Identify junction nodes across all drivable ways and split ways into graph segments.
	nodeWayDeg := make(map[int64]int)
	var drivableWays []*OSMWay
	for _, w := range ds.Ways {
		if len(w.NodeIDs) < 2 {
			continue
		}
		hw := w.Tags["highway"]
		if _, ok := classifyOSMHighway(hw); !ok {
			continue
		}
		if hw == "service" && strings.TrimSpace(w.Tags["name"]) == "" {
			continue
		}
		if w.Tags["area"] == "yes" || w.Tags["access"] == "private" || w.Tags["access"] == "no" || w.Tags["motor_vehicle"] == "no" {
			continue
		}
		drivableWays = append(drivableWays, w)
		for i, nid := range w.NodeIDs {
			if i == 0 || i == len(w.NodeIDs)-1 {
				nodeWayDeg[nid] += 2 // force split at endpoints
			} else {
				nodeWayDeg[nid]++
			}
		}
	}

	graphNodeIdx := make(map[int64]int)
	var graphNodes []*OSMNode
	getGraphNode := func(nid int64) (int, bool) {
		if idx, ok := graphNodeIdx[nid]; ok {
			return idx, true
		}
		nd := ds.Nodes[nid]
		if nd == nil {
			return 0, false
		}
		idx := len(graphNodes)
		graphNodeIdx[nid] = idx
		graphNodes = append(graphNodes, nd)
		return idx, true
	}

	var segments []*osmRoadSeg
	nextLinkID := opts.BaseLinkID

	for _, w := range drivableWays {
		hw := w.Tags["highway"]
		prof, _ := classifyOSMHighway(hw)
		dirFlags := onewayDirFlags(w.Tags, hw)
		stName := strings.TrimSpace(w.Tags["name"])
		muni := strings.TrimSpace(w.Tags["addr:city"])
		if muni == "" {
			muni = opts.DefaultCity
		}
		ref := strings.TrimSpace(w.Tags["ref"])

		// Split way at shared junctions (nodeWayDeg >= 2) or max 64 vertices to keep node offsets compact.
		segStart := 0
		for i := 1; i < len(w.NodeIDs); i++ {
			isEnd := i == len(w.NodeIDs)-1
			isJunc := nodeWayDeg[w.NodeIDs[i]] > 1 && !(i == 0)
			if !isEnd && !isJunc && (i-segStart) < 64 {
				continue
			}
			subIDs := w.NodeIDs[segStart : i+1]
			if len(subIDs) >= 2 {
				coords := make([][2]float64, 0, len(subIDs))
				validIDs := make([]int64, 0, len(subIDs))
				for _, nid := range subIDs {
					nd := ds.Nodes[nid]
					if nd != nil {
						coords = append(coords, [2]float64{nd.Lat, nd.Lon})
						validIDs = append(validIDs, nid)
					}
				}
				if len(coords) >= 2 && validIDs[0] != validIDs[len(validIDs)-1] {
					sIdx, okS := getGraphNode(validIDs[0])
					eIdx, okE := getGraphNode(validIDs[len(validIDs)-1])
					if okS && okE && sIdx != eIdx {
						lenM := polylineMeters(coords)
						if lenM < 1 {
							lenM = 1
						}
						if lenM > 65535 {
							lenM = 65535
						}
						seg := &osmRoadSeg{
							LinkIdx:      len(segments),
							GlobalLinkID: nextLinkID,
							WayID:        w.ID,
							Profile:      prof,
							StreetName:   stName,
							Municipality: muni,
							Ref:          ref,
							DirFlags:     dirFlags,
							LengthMeters: uint16(lenM),
							NodeIDs:      validIDs,
							Coords:       coords,
							StartNodeIdx: sIdx,
							EndNodeIdx:   eIdx,
						}
						nextLinkID++
						segments = append(segments, seg)
					}
				}
			}
			segStart = i
		}
	}

	// 2. Clip road segments into ALLDATA Level 0 parcels + add highway shield labels.
	shieldsPlaced := make(map[string]bool)
	for _, seg := range segments {
		touched := touchedCellsForCoords(seg.Coords)
		for _, cell := range touched {
			clippedPolys := clipLatLonPolylineToCell(seg.Coords, cell)
			b := getBucket(cell)
			for _, pts := range clippedPolys {
				pts = simplifyPolylineRDP(pts, 1.5)
				if len(pts) < 2 {
					continue
				}
				b.Roads = append(b.Roads, SyntheticRoad{
					LayerSlot:      seg.Profile.LayerSlot,
					Attr:           seg.Profile.Attr,
					StreetName:     seg.StreetName,
					Municipality:   seg.Municipality,
					Points:         pts,
					GlobalLinkID:   seg.GlobalLinkID,
					RoadClassFlags: seg.Profile.Meta14Flags,
					LengthMeters:   seg.LengthMeters,
				})
			}
			if seg.Ref != "" && len(clippedPolys) > 0 {
				shieldKey := fmt.Sprintf("%d:%d:%s", cell.LatCell, cell.LonCell, seg.Ref)
				if !shieldsPlaced[shieldKey] {
					shieldsPlaced[shieldKey] = true
					mid := clippedPolys[0][len(clippedPolys[0])/2]
					code := "1011"
					if strings.HasPrefix(strings.ToUpper(seg.Ref), "E") {
						code = "1012"
					}
					b.Labels = append(b.Labels, SyntheticLabel{
						Slot:       10,
						X:          mid.X,
						Y:          mid.Y,
						ShieldCode: code,
						Text:       seg.Ref,
					})
				}
			}
		}
	}

	// 3. Compile BDF polygons/railways/waterways from OSM ways and multipolygon outer ways.
	totalBDF := 0
	wayByID := make(map[int64]*OSMWay, len(ds.Ways))
	directBDFWays := make(map[int64]bool)
	emitBDFWay := func(nodeIDs []int64, prof bdfProfile) {
		coords := make([][2]float64, 0, len(nodeIDs))
		for _, nid := range nodeIDs {
			if nd := ds.Nodes[nid]; nd != nil {
				coords = append(coords, [2]float64{nd.Lat, nd.Lon})
			}
		}
		if len(coords) < 2 {
			return
		}
		touched := touchedCellsForCoords(coords)
		for _, cell := range touched {
			b := getBucket(cell)
			if prof.IsPolygon {
				clipped := clipLatLonPolygonToCell(coords, cell)
				if len(clipped) < 4 {
					continue
				}
				clipped = simplifyPolygonRingRDP(clipped, 2.0)
				if len(clipped) < 4 {
					continue
				}
				subdiv := capBDFPoints(subdividePolygonDeltas(clipped), 3800)
				b.Polys = append(b.Polys, SyntheticPolygon{
					Slot:        prof.Slot,
					IsPolygon:   true,
					FeatureCode: prof.FeatureCode,
					SubHeader:   prof.SubHeader,
					PtFlags:     prof.PtFlags,
					CountryID:   prof.CountryID,
					HasCountry:  prof.HasCountry,
					Points:      subdiv,
				})
				totalBDF++
			} else {
				lines := clipLatLonPolylineToCell(coords, cell)
				for _, line := range lines {
					line = simplifyPolylineRDP(line, 2.0)
					if len(line) < 2 {
						continue
					}
					subdiv := capBDFPoints(subdividePolylineDeltas(line), 3800)
					b.Polys = append(b.Polys, SyntheticPolygon{
						Slot:        prof.Slot,
						IsPolygon:   false,
						FeatureCode: prof.FeatureCode,
						SubHeader:   prof.SubHeader,
						PtFlags:     prof.PtFlags,
						CountryID:   prof.CountryID,
						HasCountry:  prof.HasCountry,
						Points:      subdiv,
					})
					totalBDF++
				}
			}
		}
	}

	for _, w := range ds.Ways {
		wayByID[w.ID] = w
		if len(w.NodeIDs) < 2 {
			continue
		}
		isClosed := len(w.NodeIDs) >= 4 && w.NodeIDs[0] == w.NodeIDs[len(w.NodeIDs)-1]
		prof, ok := classifyOSMBDF(w.Tags, isClosed)
		if !ok {
			continue
		}
		directBDFWays[w.ID] = true
		emitBDFWay(w.NodeIDs, prof)
	}
	for _, rel := range ds.Relations {
		if rel.Tags["type"] != "multipolygon" {
			continue
		}
		prof, ok := classifyOSMBDF(rel.Tags, true)
		if !ok || !prof.IsPolygon {
			continue
		}
		for _, m := range rel.Members {
			if m.Type != "way" || (m.Role != "" && m.Role != "outer") || directBDFWays[m.Ref] {
				continue
			}
			w := wayByID[m.Ref]
			if w == nil || len(w.NodeIDs) < 4 || w.NodeIDs[0] != w.NodeIDs[len(w.NodeIDs)-1] {
				continue
			}
			directBDFWays[w.ID] = true
			emitBDFWay(w.NodeIDs, prof)
		}
	}

	// 4. Add area/place labels (Slot 7) from OSM place nodes.
	for _, nd := range ds.Nodes {
		place := nd.Tags["place"]
		name := strings.TrimSpace(nd.Tags["name"])
		if name == "" {
			continue
		}
		switch place {
		case "city", "town", "village", "suburb", "quarter", "neighbourhood", "hamlet":
			cell := CellForCoord(nd.Lat, nd.Lon)
			oLat, oLon := cell.Origin()
			px, py := latLonToParcelLocal(nd.Lat, nd.Lon, oLat, oLon)
			b := getBucket(cell)
			b.Labels = append(b.Labels, SyntheticLabel{
				Slot: 7,
				X:    px,
				Y:    py,
				Text: name,
			})
		}
	}

	// 5. Build and self-verify every Level 0 KIWI parcel.
	cellList := make([]Level0CellKey, 0, len(buckets))
	for cell := range buckets {
		cellList = append(cellList, cell)
	}
	sort.Slice(cellList, func(i, j int) bool {
		if cellList[i].LatCell != cellList[j].LatCell {
			return cellList[i].LatCell < cellList[j].LatCell
		}
		return cellList[i].LonCell < cellList[j].LonCell
	})

	compiled := make([]*CompiledParcel, 0, len(cellList))
	totalNDFLabels := 0
	for _, cell := range cellList {
		b := buckets[cell]
		if len(b.Roads) == 0 && len(b.Polys) == 0 && len(b.Labels) == 0 {
			continue
		}
		oLat, oLon := cell.Origin()
		raw, err := BuildSyntheticParcel(oLat, oLon, b.Roads, b.Polys, b.Labels)
		if err != nil {
			return nil, fmt.Errorf("build parcel %s: %w", cell.FileSlug(), err)
		}
		parsed, err := ParseParcelBytes(raw, PackedParcelPtr{}, 0, int64(len(raw)))
		if err != nil {
			return nil, fmt.Errorf("self-verify parse parcel %s: %w", cell.FileSlug(), err)
		}
		reenc, err := EncodeParcel(parsed)
		if err != nil {
			return nil, fmt.Errorf("self-verify encode parcel %s: %w", cell.FileSlug(), err)
		}
		if !bytes.Equal(raw, reenc) {
			return nil, fmt.Errorf("self-verify round-trip mismatch for parcel %s (%d vs %d B)", cell.FileSlug(), len(raw), len(reenc))
		}
		totalNDFLabels += len(b.Labels)
		compiled = append(compiled, &CompiledParcel{
			Cell:      cell,
			OriginLat: oLat,
			OriginLon: oLon,
			Data:      raw,
			Parcel:    parsed,
			Roads:     len(b.Roads),
			Polygons:  len(b.Polys),
			Labels:    len(b.Labels),
		})
	}
	if len(compiled) == 0 {
		return nil, fmt.Errorf("OSM extract produced zero mappable KIWI parcels")
	}

	// 6. Build and self-verify STDKIR RoutingBlock (SF0/SF1/SF2/SF7 + ProhibTurns).
	rb, rbBytes, onewayCnt, prohibCnt, err := buildRoutingBlockFromOSM(ds, graphNodes, graphNodeIdx, segments)
	if err != nil {
		return nil, fmt.Errorf("build routing block: %w", err)
	}
	rbParsed, err := ParseRoutingBlock(rbBytes)
	if err != nil {
		return nil, fmt.Errorf("self-verify ParseRoutingBlock: %w", err)
	}
	rbReenc, err := EncodeRoutingBlock(rbParsed)
	if err != nil {
		return nil, fmt.Errorf("self-verify EncodeRoutingBlock: %w", err)
	}
	if !bytes.Equal(rbBytes, rbReenc) {
		return nil, fmt.Errorf("self-verify routing block round-trip mismatch (%d vs %d B)", len(rbBytes), len(rbReenc))
	}

	// 7. Build and self-verify SADSR DFSR Address Index.
	ai, aiBytes, arCount, stCount, cityCount, err := buildAddressIndexFromOSM(ds, opts.DefaultCity, segments)
	if err != nil {
		return nil, fmt.Errorf("build address index: %w", err)
	}

	// 8. Optional test route verification & map rendering.
	parcels := make([]*KiwiParcel, 0, len(compiled))
	for _, cp := range compiled {
		parcels = append(parcels, cp.Parcel)
	}
	var routeRes *RouteResult
	if opts.HasTestRoute {
		graph := BuildRoutingGraph([]*RoutingBlock{rbParsed})
		routeRes, err = ComputeRoute(graph, opts.TestRoutePts[0][0], opts.TestRoutePts[0][1], opts.TestRoutePts[1][0], opts.TestRoutePts[1][1], "fastest")
		if err != nil {
			return nil, fmt.Errorf("test route failed: %w", err)
		}
		AttachStreetNames(routeRes, parcels)
	}

	// 9. Optional read-only ALLDATA.KWI patch plan against supplied ISO.
	var patchPlan []PatchPlanEntry
	if opts.PatchISOPath != "" {
		img, err := OpenUDF(opts.PatchISOPath)
		if err != nil {
			return nil, fmt.Errorf("open ISO for patch plan %s: %w", opts.PatchISOPath, err)
		}
		defer img.Close()
		adf, err := img.OpenFile("ALLDATA.KWI")
		if err != nil {
			return nil, fmt.Errorf("open ALLDATA.KWI in ISO: %w", err)
		}
		patchPlan, err = PlanAllDataPatch(adf, adf.Size(), compiled)
		if err != nil {
			return nil, fmt.Errorf("plan ALLDATA patch: %w", err)
		}
	}

	manifest := OSMConvertManifest{
		SourceFile:       opts.SourceFile,
		DefaultCity:      opts.DefaultCity,
		ParcelCount:      len(compiled),
		RoadLinkCount:    len(segments),
		BDFPolygons:      totalBDF,
		NDFLabels:        totalNDFLabels,
		RoutingNodes:     len(rbParsed.Nodes),
		RoutingLinks:     len(rbParsed.Links),
		OnewayLinks:      onewayCnt,
		ProhibTurns:      prohibCnt,
		AddressCities:    cityCount,
		AddressStreets:   stCount,
		AddressRanges:    arCount,
		RoutingBlockFile: "routing/stdkir_block.bin",
		AddressIndexFile: "address/sadsr_custom.idx",
		PatchPlan:        patchPlan,
	}
	if routeRes != nil {
		manifest.TestRouteMeters = routeRes.TotalMeters
		manifest.TestRouteSeconds = routeRes.TotalSeconds
		manifest.TestRouteBlocked = routeRes.BlockedTurnsSeen
	}

	// 10. Persist output bundle if outDir is provided.
	if outDir != "" {
		parcelsDir := filepath.Join(outDir, "parcels")
		routingDir := filepath.Join(outDir, "routing")
		addrDir := filepath.Join(outDir, "address")
		for _, d := range []string{parcelsDir, routingDir, addrDir} {
			if err := os.MkdirAll(d, 0755); err != nil {
				return nil, err
			}
		}
		for _, cp := range compiled {
			relPath := filepath.ToSlash(filepath.Join("parcels", cp.Cell.FileSlug()+".bin"))
			absPath := filepath.Join(outDir, filepath.FromSlash(relPath))
			if err := os.WriteFile(absPath, cp.Data, 0644); err != nil {
				return nil, err
			}
			cp.OutPath = absPath
			manifest.Parcels = append(manifest.Parcels, ManifestParcel{
				CellLat:   cp.Cell.LatCell,
				CellLon:   cp.Cell.LonCell,
				OriginLat: cp.OriginLat,
				OriginLon: cp.OriginLon,
				File:      relPath,
				ByteSize:  len(cp.Data),
				Roads:     cp.Roads,
				Polygons:  cp.Polygons,
				Labels:    cp.Labels,
			})
		}
		if err := os.WriteFile(filepath.Join(routingDir, "stdkir_block.bin"), rbBytes, 0644); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(addrDir, "sadsr_custom.idx"), aiBytes, 0644); err != nil {
			return nil, err
		}

		pngPath := filepath.Join(outDir, "map.png")
		svgPath := filepath.Join(outDir, "map.svg")
		if _, err := RenderRouteOverlay(parcels, routeRes, opts.RenderWidth, opts.RenderHeight, pngPath, svgPath); err != nil {
			return nil, fmt.Errorf("render OSM KIWI map: %w", err)
		}
		manifest.RenderPNG = "map.png"
		manifest.RenderSVG = "map.svg"

		mJSON, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(outDir, "manifest.json"), mJSON, 0644); err != nil {
			return nil, err
		}
	}

	return &OSMConvertResult{
		Parcels:      compiled,
		RoutingBlock: rb,
		RoutingBytes: rbBytes,
		AddressIndex: ai,
		AddressBytes: aiBytes,
		RouteResult:  routeRes,
		Manifest:     manifest,
	}, nil
}

func inferDefaultCity(ds *OSMDataset) string {
	counts := make(map[string]int)
	for _, nd := range ds.Nodes {
		if c := strings.TrimSpace(nd.Tags["addr:city"]); c != "" {
			counts[c]++
		}
	}
	for _, w := range ds.Ways {
		if c := strings.TrimSpace(w.Tags["addr:city"]); c != "" {
			counts[c]++
		}
	}
	best := "OSM City"
	bestN := 0
	for c, n := range counts {
		if n > bestN {
			best = c
			bestN = n
		}
	}
	return best
}

func onewayDirFlags(tags map[string]string, hw string) uint16 {
	ow := strings.ToLower(strings.TrimSpace(tags["oneway"]))
	junc := strings.ToLower(strings.TrimSpace(tags["junction"]))
	switch ow {
	case "yes", "1", "true":
		return 0x4000
	case "-1", "reverse":
		return 0x8000
	case "no", "0", "false":
		return 0xD813
	}
	if hw == "motorway" || hw == "motorway_link" || junc == "roundabout" {
		return 0x4000
	}
	return 0xD813
}

func polylineMeters(coords [][2]float64) float64 {
	var sum float64
	for i := 1; i < len(coords); i++ {
		sum += HaversineMeters(coords[i-1][0], coords[i-1][1], coords[i][0], coords[i][1])
	}
	return sum
}

func latLonToParcelLocal(lat, lon, originLat, originLon float64) (int, int) {
	x := int(math.Round((lon - originLon) / Level0DLon * Level0LocalSpan))
	y := int(math.Round((lat - originLat) / Level0DLat * Level0LocalSpan))
	if x < 0 {
		x = 0
	} else if x > 4096 {
		x = 4096
	}
	if y < 0 {
		y = 0
	} else if y > 4096 {
		y = 4096
	}
	return x, y
}

func touchedCellsForCoords(coords [][2]float64) []Level0CellKey {
	if len(coords) == 0 {
		return nil
	}
	minLat, maxLat := coords[0][0], coords[0][0]
	minLon, maxLon := coords[0][1], coords[0][1]
	for _, c := range coords[1:] {
		if c[0] < minLat {
			minLat = c[0]
		}
		if c[0] > maxLat {
			maxLat = c[0]
		}
		if c[1] < minLon {
			minLon = c[1]
		}
		if c[1] > maxLon {
			maxLon = c[1]
		}
	}
	cMin := CellForCoord(minLat, minLon)
	cMax := CellForCoord(maxLat, maxLon)
	// Avoid runaway loops on corrupt coordinates.
	if cMax.LatCell-cMin.LatCell > 64 || cMax.LonCell-cMin.LonCell > 64 {
		cMax = cMin
	}
	var out []Level0CellKey
	for la := cMin.LatCell; la <= cMax.LatCell; la++ {
		for lo := cMin.LonCell; lo <= cMax.LonCell; lo++ {
			out = append(out, Level0CellKey{LatCell: la, LonCell: lo})
		}
	}
	return out
}

// clipLatLonPolylineToCell clips a geographic polyline cleanly against [0..4096]x[0..4096] using Liang-Barsky.
func clipLatLonPolylineToCell(coords [][2]float64, cell Level0CellKey) [][]RoadPoint {
	oLat, oLon := cell.Origin()
	var runs [][]RoadPoint
	var cur []RoadPoint

	for i := 0; i+1 < len(coords); i++ {
		x0 := (coords[i][1] - oLon) / Level0DLon * Level0LocalSpan
		y0 := (coords[i][0] - oLat) / Level0DLat * Level0LocalSpan
		x1 := (coords[i+1][1] - oLon) / Level0DLon * Level0LocalSpan
		y1 := (coords[i+1][0] - oLat) / Level0DLat * Level0LocalSpan

		cx0, cy0, cx1, cy1, ok := liangBarskyClip(x0, y0, x1, y1, 0, 0, Level0LocalSpan, Level0LocalSpan)
		if !ok {
			if len(cur) >= 2 {
				runs = append(runs, cur)
			}
			cur = nil
			continue
		}
		p0 := RoadPoint{X: clampLocal(cx0), Y: clampLocal(cy0)}
		p1 := RoadPoint{X: clampLocal(cx1), Y: clampLocal(cy1)}
		if p0 == p1 {
			continue
		}
		if len(cur) == 0 {
			cur = append(cur, p0, p1)
		} else {
			last := cur[len(cur)-1]
			if last != p0 {
				if len(cur) >= 2 {
					runs = append(runs, cur)
				}
				cur = []RoadPoint{p0, p1}
			} else {
				cur = append(cur, p1)
			}
		}
	}
	if len(cur) >= 2 {
		runs = append(runs, cur)
	}
	return runs
}

func liangBarskyClip(x0, y0, x1, y1, xmin, ymin, xmax, ymax float64) (float64, float64, float64, float64, bool) {
	dx := x1 - x0
	dy := y1 - y0
	t0, t1 := 0.0, 1.0
	p := [4]float64{-dx, dx, -dy, dy}
	q := [4]float64{x0 - xmin, xmax - x0, y0 - ymin, ymax - y0}
	for i := 0; i < 4; i++ {
		if math.Abs(p[i]) < 1e-12 {
			if q[i] < 0 {
				return 0, 0, 0, 0, false
			}
			continue
		}
		r := q[i] / p[i]
		if p[i] < 0 {
			if r > t1 {
				return 0, 0, 0, 0, false
			}
			if r > t0 {
				t0 = r
			}
		} else {
			if r < t0 {
				return 0, 0, 0, 0, false
			}
			if r < t1 {
				t1 = r
			}
		}
	}
	return x0 + t0*dx, y0 + t0*dy, x0 + t1*dx, y0 + t1*dy, true
}

func clampLocal(v float64) int {
	iv := int(math.Round(v))
	if iv < 0 {
		return 0
	}
	if iv > 4096 {
		return 4096
	}
	return iv
}

// clipLatLonPolygonToCell clips a closed ring against [0..4096]x[0..4096] using Sutherland-Hodgman.
func clipLatLonPolygonToCell(coords [][2]float64, cell Level0CellKey) []RoadPoint {
	oLat, oLon := cell.Origin()
	type pt2 struct{ x, y float64 }

	poly := make([]pt2, 0, len(coords))
	for i, c := range coords {
		if i == len(coords)-1 && c == coords[0] {
			continue
		}
		poly = append(poly, pt2{
			x: (c[1] - oLon) / Level0DLon * Level0LocalSpan,
			y: (c[0] - oLat) / Level0DLat * Level0LocalSpan,
		})
	}
	if len(poly) < 3 {
		return nil
	}

	clipEdge := func(in []pt2, inside func(pt2) bool, intersect func(pt2, pt2) pt2) []pt2 {
		if len(in) == 0 {
			return nil
		}
		out := make([]pt2, 0, len(in)+2)
		s := in[len(in)-1]
		for _, e := range in {
			eIn := inside(e)
			sIn := inside(s)
			if eIn {
				if !sIn {
					out = append(out, intersect(s, e))
				}
				out = append(out, e)
			} else if sIn {
				out = append(out, intersect(s, e))
			}
			s = e
		}
		return out
	}

	poly = clipEdge(poly,
		func(p pt2) bool { return p.x >= 0 },
		func(a, b pt2) pt2 {
			t := (0 - a.x) / (b.x - a.x)
			return pt2{0, a.y + t*(b.y-a.y)}
		})
	poly = clipEdge(poly,
		func(p pt2) bool { return p.x <= Level0LocalSpan },
		func(a, b pt2) pt2 {
			t := (Level0LocalSpan - a.x) / (b.x - a.x)
			return pt2{Level0LocalSpan, a.y + t*(b.y-a.y)}
		})
	poly = clipEdge(poly,
		func(p pt2) bool { return p.y >= 0 },
		func(a, b pt2) pt2 {
			t := (0 - a.y) / (b.y - a.y)
			return pt2{a.x + t*(b.x-a.x), 0}
		})
	poly = clipEdge(poly,
		func(p pt2) bool { return p.y <= Level0LocalSpan },
		func(a, b pt2) pt2 {
			t := (Level0LocalSpan - a.y) / (b.y - a.y)
			return pt2{a.x + t*(b.x-a.x), Level0LocalSpan}
		})

	if len(poly) < 3 {
		return nil
	}
	pts := make([]RoadPoint, 0, len(poly)+1)
	for _, p := range poly {
		rp := RoadPoint{X: clampLocal(p.x), Y: clampLocal(p.y)}
		if len(pts) == 0 || pts[len(pts)-1] != rp {
			pts = append(pts, rp)
		}
	}
	if len(pts) < 3 {
		return nil
	}
	if pts[len(pts)-1] != pts[0] {
		pts = append(pts, pts[0])
	}
	return pts
}

// subdividePolygonDeltas splits edges whose |dx| or |dy| exceeds 127 so BDF int8 deltas never overflow.
func subdividePolygonDeltas(pts []RoadPoint) []RoadPoint {
	return subdividePolylineDeltas(pts)
}

func subdividePolylineDeltas(pts []RoadPoint) []RoadPoint {
	if len(pts) < 2 {
		return pts
	}
	out := make([]RoadPoint, 0, len(pts))
	out = append(out, pts[0])
	for i := 1; i < len(pts); i++ {
		prev := out[len(out)-1]
		dst := pts[i]
		dx := dst.X - prev.X
		dy := dst.Y - prev.Y
		steps := 1
		if adx := int(math.Abs(float64(dx))); adx > 120 {
			s := (adx + 119) / 120
			if s > steps {
				steps = s
			}
		}
		if ady := int(math.Abs(float64(dy))); ady > 120 {
			s := (ady + 119) / 120
			if s > steps {
				steps = s
			}
		}
		for s := 1; s <= steps; s++ {
			nx := prev.X + (dx*s)/steps
			ny := prev.Y + (dy*s)/steps
			np := RoadPoint{X: nx, Y: ny}
			if np != out[len(out)-1] {
				out = append(out, np)
			}
		}
	}
	return out
}

func capBDFPoints(pts []RoadPoint, limit int) []RoadPoint {
	if len(pts) <= limit || len(pts) < 3 {
		return pts
	}
	// Greedily merge consecutive vertices whenever the spanned step stays within [-120..120].
	out := make([]RoadPoint, 0, limit)
	out = append(out, pts[0])
	for i := 1; i < len(pts)-1; i++ {
		last := out[len(out)-1]
		next := pts[i+1]
		dx := next.X - last.X
		dy := next.Y - last.Y
		if dx >= -120 && dx <= 120 && dy >= -120 && dy <= 120 {
			continue
		}
		if pts[i] != last {
			out = append(out, pts[i])
		}
	}
	if last := pts[len(pts)-1]; out[len(out)-1] != last {
		out = append(out, last)
	}
	if len(out) > limit {
		return out[:limit]
	}
	return out
}

func pointLineDistSq(p, a, b RoadPoint) float64 {
	dx := float64(b.X - a.X)
	dy := float64(b.Y - a.Y)
	den := dx*dx + dy*dy
	if den < 1e-9 {
		ex := float64(p.X - a.X)
		ey := float64(p.Y - a.Y)
		return ex*ex + ey*ey
	}
	num := dy*float64(p.X) - dx*float64(p.Y) + float64(b.X)*float64(a.Y) - float64(b.Y)*float64(a.X)
	return (num * num) / den
}

// simplifyPolylineRDP applies Ramer-Douglas-Peucker simplification while preserving start and end points.
func simplifyPolylineRDP(pts []RoadPoint, epsilon float64) []RoadPoint {
	if len(pts) <= 2 || epsilon <= 0 {
		return pts
	}
	epsSq := epsilon * epsilon
	keep := make([]bool, len(pts))
	keep[0] = true
	keep[len(pts)-1] = true

	var recurse func(l, r int)
	recurse = func(l, r int) {
		if r-l <= 1 {
			return
		}
		maxDist := -1.0
		maxIdx := -1
		for i := l + 1; i < r; i++ {
			d := pointLineDistSq(pts[i], pts[l], pts[r])
			if d > maxDist {
				maxDist = d
				maxIdx = i
			}
		}
		if maxDist > epsSq && maxIdx > l {
			keep[maxIdx] = true
			recurse(l, maxIdx)
			recurse(maxIdx, r)
		}
	}
	recurse(0, len(pts)-1)

	out := make([]RoadPoint, 0, len(pts))
	for i, k := range keep {
		if k && (len(out) == 0 || pts[i] != out[len(out)-1]) {
			out = append(out, pts[i])
		}
	}
	return out
}

func simplifyPolygonRingRDP(pts []RoadPoint, epsilon float64) []RoadPoint {
	if len(pts) <= 5 {
		return pts
	}
	open := pts[:len(pts)-1]
	mid := len(open) / 2
	if mid < 1 || mid >= len(open)-1 {
		return pts
	}
	half1 := simplifyPolylineRDP(open[:mid+1], epsilon)
	half2 := simplifyPolylineRDP(append(append([]RoadPoint(nil), open[mid:]...), open[0]), epsilon)
	out := make([]RoadPoint, 0, len(half1)+len(half2))
	for _, p := range half1 {
		if len(out) == 0 || p != out[len(out)-1] {
			out = append(out, p)
		}
	}
	for _, p := range half2[1:] {
		if p != out[len(out)-1] {
			out = append(out, p)
		}
	}
	if len(out) >= 3 && out[len(out)-1] != out[0] {
		out = append(out, out[0])
	}
	return out
}

func bearingByte(lat1, lon1, lat2, lon2 float64) uint8 {
	y := math.Sin((lon2-lon1)*math.Pi/180.0) * math.Cos(lat2*math.Pi/180.0)
	x := math.Cos(lat1*math.Pi/180.0)*math.Sin(lat2*math.Pi/180.0) -
		math.Sin(lat1*math.Pi/180.0)*math.Cos(lat2*math.Pi/180.0)*math.Cos((lon2-lon1)*math.Pi/180.0)
	deg := math.Atan2(y, x) * 180.0 / math.Pi
	if deg < 0 {
		deg += 360.0
	}
	return uint8(math.Round(deg/360.0*255.0)) & 0xFF
}

type nodeEdgeTrack struct {
	Edge     KIREdge
	WayID    int64
	OtherNID int64
}

func buildRoutingBlockFromOSM(
	ds *OSMDataset,
	graphNodes []*OSMNode,
	graphNodeIdx map[int64]int,
	segments []*osmRoadSeg,
) (*RoutingBlock, []byte, int, int, error) {
	if len(graphNodes) == 0 || len(segments) == 0 {
		return nil, nil, 0, 0, fmt.Errorf("no drivable roads for STDKIR routing block")
	}

	// Build SF2 link table.
	links := make([]KIRLink, len(segments))
	onewayCnt := 0
	for i, seg := range segments {
		links[i] = KIRLink{
			Index:         i,
			AllDataLinkID: seg.GlobalLinkID,
			SubLinkCount:  1,
			RoadClass:     seg.Profile.KIRRoadClass,
			DirFlags:      seg.DirFlags,
			LengthMeters:  seg.LengthMeters,
		}
		if links[i].IsOneway() {
			onewayCnt++
		}
	}

	// Collect directed topological edges per node (capped at 8 to fit 3-bit SF0 degree field).
	nodeEdges := make([][]nodeEdgeTrack, len(graphNodes))
	for _, seg := range segments {
		u := seg.StartNodeIdx
		v := seg.EndNodeIdx
		uLat, uLon := graphNodes[u].Lat, graphNodes[u].Lon
		vLat, vLon := graphNodes[v].Lat, graphNodes[v].Lon
		bFwd := bearingByte(uLat, uLon, vLat, vLon)
		bRev := bearingByte(vLat, vLon, uLat, uLon)
		if len(nodeEdges[u]) < 8 {
			nodeEdges[u] = append(nodeEdges[u], nodeEdgeTrack{
				Edge: KIREdge{
					TargetNode:  uint16(v),
					LinkIdx:     uint16(seg.LinkIdx),
					CostAndDir:  uint16(bFwd), // DirBit = 0
					DirBit:      0,
					BearingByte: bFwd,
				},
				WayID:    seg.WayID,
				OtherNID: seg.NodeIDs[len(seg.NodeIDs)-1],
			})
		}
		if len(nodeEdges[v]) < 8 {
			nodeEdges[v] = append(nodeEdges[v], nodeEdgeTrack{
				Edge: KIREdge{
					TargetNode:  uint16(u),
					LinkIdx:     uint16(seg.LinkIdx),
					CostAndDir:  (1 << 13) | uint16(bRev), // DirBit = 1
					DirBit:      1,
					BearingByte: bRev,
				},
				WayID:    seg.WayID,
				OtherNID: seg.NodeIDs[0],
			})
		}
	}

	// Compile SF1 turn restrictions from OSM type=restriction relations.
	prohibPerNode := make([][]ProhibTurn, len(graphNodes))
	prohibCnt := 0
	for _, rel := range ds.Relations {
		if rel.Tags["type"] != "restriction" {
			continue
		}
		rst := rel.Tags["restriction"]
		if !strings.HasPrefix(rst, "no_") {
			continue
		}
		var fromWayID, viaNodeID, toWayID int64
		for _, m := range rel.Members {
			switch {
			case m.Role == "from" && m.Type == "way":
				fromWayID = m.Ref
			case m.Role == "via" && m.Type == "node":
				viaNodeID = m.Ref
			case m.Role == "to" && m.Type == "way":
				toWayID = m.Ref
			}
		}
		viaIdx, ok := graphNodeIdx[viaNodeID]
		if !ok || fromWayID == 0 || toWayID == 0 {
			continue
		}
		fromEdgeSlot, toEdgeSlot := -1, -1
		for ei, tr := range nodeEdges[viaIdx] {
			if tr.WayID == fromWayID && fromEdgeSlot < 0 {
				fromEdgeSlot = ei
			}
			if tr.WayID == toWayID && toEdgeSlot < 0 {
				toEdgeSlot = ei
			}
		}
		if fromEdgeSlot >= 0 && toEdgeSlot >= 0 {
			prohibPerNode[viaIdx] = append(prohibPerNode[viaIdx], ProhibTurn{
				FromEdge: fromEdgeSlot,
				ToEdge:   toEdgeSlot,
				RawByte0: byte(((fromEdgeSlot & 0x0F) << 4) | (toEdgeSlot & 0x0F)),
				RawByte1: 0xFF,
			})
			prohibCnt++
		}
	}

	// Compute SF7 tiles and node coordinates.
	minLat, maxLat := graphNodes[0].Lat, graphNodes[0].Lat
	minLon, maxLon := graphNodes[0].Lon, graphNodes[0].Lon
	for _, nd := range graphNodes[1:] {
		if nd.Lat < minLat {
			minLat = nd.Lat
		}
		if nd.Lat > maxLat {
			maxLat = nd.Lat
		}
		if nd.Lon < minLon {
			minLon = nd.Lon
		}
		if nd.Lon > maxLon {
			maxLon = nd.Lon
		}
	}

	dLatTarget := math.Max(Level0DLat, (maxLat-minLat+0.004)/12.0)
	dLonTarget := math.Max(Level0DLon, (maxLon-minLon+0.004)/12.0)
	rawDLat24 := EncodeKiwiCoord24(dLatTarget)
	rawDLon24 := EncodeKiwiCoord24(dLonTarget)
	dLat := DecodeKiwiCoord24(rawDLat24)
	dLon := DecodeKiwiCoord24(rawDLon24)
	baseLat := DecodeKiwiCoord24(EncodeKiwiCoord24(minLat - 0.001))
	baseLon := DecodeKiwiCoord24(EncodeKiwiCoord24(minLon - 0.001))

	type tileCell struct{ ty, tx int }
	tileIndexMap := make(map[tileCell]int)
	var tiles []KIRTileOrigin

	nodes := make([]KIRNode, len(graphNodes))
	for i, nd := range graphNodes {
		edges := make([]KIREdge, len(nodeEdges[i]))
		for ei, tr := range nodeEdges[i] {
			edges[ei] = tr.Edge
		}
		if len(edges) == 0 {
			continue
		}

		ty := int(math.Floor((nd.Lat - baseLat) / dLat))
		tx := int(math.Floor((nd.Lon - baseLon) / dLon))
		if ty < 0 {
			ty = 0
		}
		if tx < 0 {
			tx = 0
		}
		// Ensure tile origin <= nd coordinate after 24-bit quantization.
		for ty > 0 && DecodeKiwiCoord24(EncodeKiwiCoord24(baseLat+float64(ty)*dLat)) > nd.Lat {
			ty--
		}
		for tx > 0 && DecodeKiwiCoord24(EncodeKiwiCoord24(baseLon+float64(tx)*dLon)) > nd.Lon {
			tx--
		}

		tc := tileCell{ty: ty, tx: tx}
		ti, exists := tileIndexMap[tc]
		if !exists {
			if len(tiles) >= 255 {
				return nil, nil, 0, 0, fmt.Errorf("OSM area exceeds 255 SF7 tiles")
			}
			rLat := EncodeKiwiCoord24(baseLat + float64(ty)*dLat)
			rLon := EncodeKiwiCoord24(baseLon + float64(tx)*dLon)
			ti = len(tiles)
			tileIndexMap[tc] = ti
			tiles = append(tiles, KIRTileOrigin{
				RawLat24: rLat,
				RawLon24: rLon,
				Lat:      DecodeKiwiCoord24(rLat),
				Lon:      DecodeKiwiCoord24(rLon),
			})
		}

		lx := int(math.Round((nd.Lon - tiles[ti].Lon) / dLon * 4096.0))
		ly := int(math.Round((nd.Lat - tiles[ti].Lat) / dLat * 4096.0))
		if lx < 0 {
			lx = 0
		} else if lx > 4095 {
			lx = 4095
		}
		if ly < 0 {
			ly = 0
		} else if ly > 4095 {
			ly = 4095
		}
		rawWord := (uint32(ti) << 24) | (uint32(lx) << 12) | uint32(ly)

		nodes[i] = KIRNode{
			Index:           i,
			FlagsB0:         0x00,
			DegFlagsB1:      byte(((len(edges) - 1) & 7) << 5),
			ProhibTurnCount: uint8(len(prohibPerNode[i])),
			Edges:           edges,
			ProhibTurns:     prohibPerNode[i],
			RawCoordWord:    rawWord,
			Lat:             tiles[ti].Lat + (float64(ly)/4096.0)*dLat,
			Lon:             tiles[ti].Lon + (float64(lx)/4096.0)*dLon,
		}
	}

	rb := &RoutingBlock{
		BlockID:       1,
		HdrWords:      0x0037,
		SF7HdrWord0:   9,
		SF7RawDLat24:  rawDLat24,
		SF7RawDLon24:  rawDLon24,
		SF7DLat:       dLat,
		SF7DLon:       dLon,
		SF7GridDims:   [2]byte{1, 1},
		Tiles:         tiles,
		Nodes:         nodes,
		Links:         links,
	}
	rb.SF0Hdr[0] = 0x00
	rb.SF0Hdr[1] = 0x09
	rb.SF0Hdr[17] = 0x06
	rb.SF2Hdr[0] = 0x00
	rb.SF2Hdr[1] = 0x03

	raw, err := EncodeRoutingBlock(rb)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	return rb, raw, onewayCnt, prohibCnt, nil
}

type rawAddrEntry struct {
	City    string
	Street  string
	House   int
	HasNum  bool
	Zip     string
	Lat     float64
	Lon     float64
	LinkID  uint32
}

func buildAddressIndexFromOSM(ds *OSMDataset, defaultCity string, segments []*osmRoadSeg) (*AddressIndex, []byte, int, int, int, error) {
	// Index road segments by normalized street name for fast LinkID resolution.
	byStreet := make(map[string][]*osmRoadSeg)
	for _, seg := range segments {
		if seg.StreetName != "" {
			k := NormalizeSearchKey(seg.StreetName)
			byStreet[k] = append(byStreet[k], seg)
		}
	}

	resolveLinkID := func(street string, lat, lon float64) uint32 {
		cands := byStreet[NormalizeSearchKey(street)]
		if len(cands) == 0 {
			cands = segments
		}
		var bestID uint32
		bestDist := math.Inf(1)
		for _, s := range cands {
			mid := s.Coords[len(s.Coords)/2]
			d := HaversineMeters(lat, lon, mid[0], mid[1])
			if d < bestDist {
				bestDist = d
				bestID = s.GlobalLinkID
			}
		}
		return bestID
	}

	var entries []rawAddrEntry
	coveredStreets := make(map[string]bool)

	addAddr := func(tags map[string]string, lat, lon float64) {
		st := strings.TrimSpace(tags["addr:street"])
		if st == "" {
			return
		}
		city := strings.TrimSpace(tags["addr:city"])
		if city == "" {
			city = defaultCity
		}
		zip := strings.TrimSpace(tags["addr:postcode"])
		hn, hasNum := parseHouseNumberInt(tags["addr:housenumber"])
		lid := resolveLinkID(st, lat, lon)
		entries = append(entries, rawAddrEntry{
			City:   city,
			Street: st,
			House:  hn,
			HasNum: hasNum,
			Zip:    zip,
			Lat:    lat,
			Lon:    lon,
			LinkID: lid,
		})
		coveredStreets[NormalizeSearchKey(city)+"|"+NormalizeSearchKey(st)] = true
	}

	for _, nd := range ds.Nodes {
		if nd.Tags["addr:street"] != "" {
			addAddr(nd.Tags, nd.Lat, nd.Lon)
		}
	}
	for _, w := range ds.Ways {
		if w.Tags["addr:street"] == "" || len(w.NodeIDs) == 0 {
			continue
		}
		var sumLat, sumLon float64
		var cnt int
		for _, nid := range w.NodeIDs {
			if nd := ds.Nodes[nid]; nd != nil {
				sumLat += nd.Lat
				sumLon += nd.Lon
				cnt++
			}
		}
		if cnt > 0 {
			addAddr(w.Tags, sumLat/float64(cnt), sumLon/float64(cnt))
		}
	}

	// Ensure every named road segment is searchable even without explicit addr:housenumber nodes.
	for _, seg := range segments {
		if seg.StreetName == "" {
			continue
		}
		key := NormalizeSearchKey(seg.Municipality) + "|" + NormalizeSearchKey(seg.StreetName)
		if coveredStreets[key] {
			continue
		}
		coveredStreets[key] = true
		mid := seg.Coords[len(seg.Coords)/2]
		entries = append(entries, rawAddrEntry{
			City:   seg.Municipality,
			Street: seg.StreetName,
			Lat:    mid[0],
			Lon:    mid[1],
			LinkID: seg.GlobalLinkID,
		})
	}
	if len(entries) == 0 && len(segments) > 0 {
		mid := segments[0].Coords[0]
		entries = append(entries, rawAddrEntry{
			City:   defaultCity,
			Street: "Unnamed Road",
			Lat:    mid[0],
			Lon:    mid[1],
			LinkID: segments[0].GlobalLinkID,
		})
	}

	// Group by city -> street -> address ranges.
	type rangeKey struct {
		LinkID uint32
		Zip    string
	}
	type streetGroup struct {
		Display string
		Ranges  map[rangeKey]*AddressRangeRecord
	}
	type cityGroup struct {
		Display string
		SumLat  float64
		SumLon  float64
		Count   int
		Streets map[string]*streetGroup
	}
	citiesMap := make(map[string]*cityGroup)
	for _, e := range entries {
		ck := NormalizeSearchKey(e.City)
		cg := citiesMap[ck]
		if cg == nil {
			cg = &cityGroup{Display: e.City, Streets: make(map[string]*streetGroup)}
			citiesMap[ck] = cg
		}
		cg.SumLat += e.Lat
		cg.SumLon += e.Lon
		cg.Count++

		sk := NormalizeSearchKey(e.Street)
		sg := cg.Streets[sk]
		if sg == nil {
			sg = &streetGroup{Display: e.Street, Ranges: make(map[rangeKey]*AddressRangeRecord)}
			cg.Streets[sk] = sg
		}
		rk := rangeKey{LinkID: e.LinkID, Zip: e.Zip}
		ar := sg.Ranges[rk]
		if ar == nil {
			ar = &AddressRangeRecord{
				FGSA:      0x01,
				AreaCodes: []uint32{1},
				RawLat24:  EncodeKiwiCoord24(e.Lat),
				RawLon24:  EncodeKiwiCoord24(e.Lon),
				LinkID:    e.LinkID,
				STFG:      0x01,
				ZipCode:   e.Zip,
				HouseA:    0xFFFFFFFF,
				HouseB:    0xFFFFFFFF,
			}
			sg.Ranges[rk] = ar
		}
		if e.HasNum {
			u := uint32(e.House)
			if ar.HouseA == 0xFFFFFFFF || u < ar.HouseA {
				ar.HouseA = u
			}
			if ar.HouseB == 0xFFFFFFFF || u > ar.HouseB {
				ar.HouseB = u
			}
			ar.HasHouseNums = true
		}
	}

	// Sort cities, streets, ranges deterministically and assemble DFSR binary buffer.
	cityKeys := make([]string, 0, len(citiesMap))
	for k := range citiesMap {
		cityKeys = append(cityKeys, k)
	}
	sort.Strings(cityKeys)

	var arP4 bytes.Buffer
	type builtStreet struct {
		Key   string
		Disp  string
		AROff uint32
		ARCnt uint32
	}
	type builtCity struct {
		Code      uint32
		Key       string
		Disp      string
		Lat24     uint32
		Lon24     uint32
		SCTrieOff uint32
		FNST      uint32
		FNCT      uint32
	}

	var scP2 bytes.Buffer
	var scP4 bytes.Buffer
	var builtCities []builtCity
	totalAR := 0
	totalSt := 0
	var prevARW uint8

	for ci, ck := range cityKeys {
		cg := citiesMap[ck]
		stKeys := make([]string, 0, len(cg.Streets))
		for k := range cg.Streets {
			stKeys = append(stKeys, k)
		}
		sort.Strings(stKeys)

		fnst := uint32(scP4.Len() / 2)
		fnct := uint32(len(stKeys))
		scTrieOff := uint32(scP2.Len() / 2)
		var trieEntry [12]byte
		binary.BigEndian.PutUint32(trieEntry[0:4], fnst)
		binary.BigEndian.PutUint32(trieEntry[4:8], fnct)
		scP2.Write(trieEntry[:])

		var prevStW uint8
		for si, sk := range stKeys {
			sg := cg.Streets[sk]
			rKeys := make([]rangeKey, 0, len(sg.Ranges))
			for rk := range sg.Ranges {
				rKeys = append(rKeys, rk)
			}
			sort.Slice(rKeys, func(i, j int) bool {
				if rKeys[i].LinkID != rKeys[j].LinkID {
					return rKeys[i].LinkID < rKeys[j].LinkID
				}
				return rKeys[i].Zip < rKeys[j].Zip
			})

			arStartW := uint32(arP4.Len() / 2)
			for _, rk := range rKeys {
				ar := *sg.Ranges[rk]
				ar.AreaCodes = []uint32{uint32(ci + 1)}
				ar.PrevWords = prevARW
				b := EncodeAddressRangeRecord(ar)
				prevARW = uint8(len(b) / 2)
				arP4.Write(b)
				totalAR++
			}

			st := StreetRecord{
				PrevWords:       prevStW,
				FGFZ:            0x01,
				StreetID:        uint32(si + 1),
				NXKDFN:          1,
				ARWordOff:       arStartW,
				ARCount:         uint32(len(rKeys)),
				KeyName:         sk,
				DisplayName:     sg.Display,
				HasExplicitName: sg.Display != sk,
			}
			sb := EncodeStreetRecord(st)
			prevStW = uint8(len(sb) / 2)
			scP4.Write(sb)
			totalSt++
		}

		builtCities = append(builtCities, builtCity{
			Code:      uint32(ci + 1),
			Key:       ck,
			Disp:      cg.Display,
			Lat24:     EncodeKiwiCoord24(cg.SumLat / float64(cg.Count)),
			Lon24:     EncodeKiwiCoord24(cg.SumLon / float64(cg.Count)),
			SCTrieOff: scTrieOff,
			FNST:      fnst,
			FNCT:      fnct,
		})
	}

	var cityP4 bytes.Buffer
	var prevCityW uint8
	for _, bc := range builtCities {
		cr := CityRecord{
			PrevWords:       prevCityW,
			Tag4:            [4]byte{'A', 'R', 'C', 'D'},
			AreaCode:        bc.Code,
			FGFZ:            0x01,
			KeyName:         bc.Key,
			DisplayName:     bc.Disp,
			HasExplicitName: bc.Disp != bc.Key,
			STFG:            0x01,
			NXKDFN:          1,
			SCTrieWordOff:   bc.SCTrieOff,
			RLXYFlag:        0x01,
			RawLat24:        bc.Lat24,
			RawLon24:        bc.Lon24,
		}
		cb := EncodeCityRecord(cr)
		prevCityW = uint8(len(cb) / 2)
		cityP4.Write(cb)
	}

	// Layout offsets cleanly (aligned on even word boundaries, all headers well-spaced):
	// [0x000..0x040]: DFSR Root header (firstTblW = 0x18 -> 0x10 + 0x30 = 0x40)
	// [0x040..0x100]: CITY SRHA header (5 pointers * 16B)
	// [0x100..0x400]: CityP4 (padded up to at least 0x400 so OpenAddressIndex hdr[0:0x400] only sees CITY pointers)
	// [cityP5Off .. +0x80]: STREET/CITY header (5 pointers * 16B)
	// [scP2Off]: SCP2
	// [scP4Off]: SCP4
	// [arHdrOff .. +0x40]: ADDRESS RANGE header (2 pointers * 16B)
	// [arP4Off ..]: ARP4 (padded to >= 0x300 tail)
	const (
		cityTblOff = 0x40
		cityP4Off  = 0x400
	)
	cityP4Bytes := cityP4.Bytes()
	if len(cityP4Bytes)%2 != 0 {
		cityP4Bytes = append(cityP4Bytes, 0)
	}
	cityP5Off := cityP4Off + len(cityP4Bytes)
	const scHdrLen = 0x80
	scP2Off := cityP5Off + scHdrLen
	scP3Off := scP2Off + scP2.Len()
	scP4Off := scP3Off + 4 // minimal 4-byte placeholder
	scP4Bytes := scP4.Bytes()
	if len(scP4Bytes)%2 != 0 {
		scP4Bytes = append(scP4Bytes, 0)
	}
	arHdrOff := scP4Off + len(scP4Bytes)
	const arHdrLen = 0x40
	arP3Off := arHdrOff + arHdrLen
	arP4Off := arP3Off + 4
	arP4Bytes := arP4.Bytes()
	if len(arP4Bytes)%2 != 0 {
		arP4Bytes = append(arP4Bytes, 0)
	}
	totalSize := arP4Off + len(arP4Bytes)
	if totalSize < 0x300 {
		totalSize = 0x300
	}

	buf := make([]byte, totalSize)
	copy(buf[0:4], "DFSR")
	binary.BigEndian.PutUint32(buf[8:12], 0x18) // table1Off = 0x10 + 0x18*2 = 0x40

	writeDFSRPtr := func(base, slot int, wordOff uint32) {
		p := base + 6 + slot*16
		binary.BigEndian.PutUint32(buf[p:p+4], wordOff)
		binary.BigEndian.PutUint16(buf[p+4:p+6], 0x0001)
		copy(buf[p+6:p+15], "IDX/SADSR")
	}

	copy(buf[cityTblOff:cityTblOff+4], "SRHA")
	writeDFSRPtr(cityTblOff, 0, uint32(cityTblOff/2))
	writeDFSRPtr(cityTblOff, 1, uint32(cityTblOff/2))
	writeDFSRPtr(cityTblOff, 2, uint32(cityTblOff/2))
	writeDFSRPtr(cityTblOff, 3, uint32(cityP4Off/2))
	writeDFSRPtr(cityTblOff, 4, uint32(cityP5Off/2))

	copy(buf[cityP4Off:], cityP4Bytes)

	copy(buf[cityP5Off:cityP5Off+4], "DFSR")
	writeDFSRPtr(cityP5Off, 0, uint32(cityP5Off/2))
	writeDFSRPtr(cityP5Off, 1, uint32(scP2Off/2))
	writeDFSRPtr(cityP5Off, 2, uint32(scP3Off/2))
	writeDFSRPtr(cityP5Off, 3, uint32(scP4Off/2))
	writeDFSRPtr(cityP5Off, 4, uint32(arHdrOff/2))

	copy(buf[scP2Off:], scP2.Bytes())
	copy(buf[scP4Off:], scP4Bytes)

	copy(buf[arHdrOff:arHdrOff+4], "SRT1")
	writeDFSRPtr(arHdrOff, 0, uint32(arP3Off/2))
	writeDFSRPtr(arHdrOff, 1, uint32(arP4Off/2))

	copy(buf[arP4Off:], arP4Bytes)

	ai, err := OpenAddressIndex(bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		return nil, nil, 0, 0, 0, fmt.Errorf("self-verify OpenAddressIndex: %w", err)
	}
	if _, err := ai.LoadCities(); err != nil {
		return nil, nil, 0, 0, 0, fmt.Errorf("self-verify LoadCities: %w", err)
	}
	return ai, buf, totalAR, totalSt, len(builtCities), nil
}

func parseHouseNumberInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	var digits strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		} else if digits.Len() > 0 {
			break
		}
	}
	if digits.Len() == 0 {
		return 0, false
	}
	v, err := strconv.Atoi(digits.String())
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}
