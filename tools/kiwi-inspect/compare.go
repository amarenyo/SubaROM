package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ParcelProfile captures quantitative road, BDF, and NDF breakdown of one parsed KIWI parcel.
type ParcelProfile struct {
	Label           string  `json:"label"`
	OriginLat       float64 `json:"origin_lat"`
	OriginLon       float64 `json:"origin_lon"`
	TotalBytes      int64   `json:"total_bytes"`
	Frame0Bytes     int     `json:"frame0_bytes"`
	Frame1Bytes     int     `json:"frame1_bytes"`
	Frame2Bytes     int     `json:"frame2_bytes"`
	TotalRoads      int     `json:"total_roads"`
	NamedRoads      int     `json:"named_roads"`
	MotorwayRoads   int     `json:"motorway_roads"`
	PrimaryRoads    int     `json:"primary_roads"`
	SecondaryRoads  int     `json:"secondary_roads"`
	LocalRoads      int     `json:"local_roads"`
	UniqueStreets   int     `json:"unique_streets"`
	TotalBDF        int     `json:"total_bdf"`
	WaterPolygons   int     `json:"water_polygons"`
	Rivers          int     `json:"rivers"`
	Forests         int     `json:"forests"`
	Parks           int     `json:"parks"`
	Railways        int     `json:"railways"`
	UrbanPolygons   int     `json:"urban_polygons"`
	OtherBDF        int     `json:"other_bdf"`
	NDFLabels       int     `json:"ndf_labels"`
	MinX            int     `json:"min_x"`
	MaxX            int     `json:"max_x"`
	MinY            int     `json:"min_y"`
	MaxY            int     `json:"max_y"`
}

// ParcelComparison holds side-by-side metrics and street-name intersection results for two parcels.
type ParcelComparison struct {
	Original         ParcelProfile `json:"original_2005"`
	OSMReexport      ParcelProfile `json:"osm_kiwi_reexport"`
	CommonStreets    int           `json:"common_streets"`
	OverlapOrigPct   float64       `json:"overlap_pct_of_original"`
	OverlapOSMPct    float64       `json:"overlap_pct_of_osm"`
	MatchingSample   []string      `json:"matching_streets_sample"`
	OnlyOrigSample   []string      `json:"only_2005_streets_sample"`
	OnlyOSMSample    []string      `json:"only_osm_streets_sample"`
	OrigPNG          string        `json:"orig_png,omitempty"`
	OSMPNG           string        `json:"osm_png,omitempty"`
	SideBySidePNG    string        `json:"side_by_side_png,omitempty"`
}

func summarizeParcel(p *KiwiParcel, label string) (ParcelProfile, map[string]string) {
	prof := ParcelProfile{
		Label:       label,
		OriginLat:   p.Lat,
		OriginLon:   p.Lon,
		TotalBytes:  p.ByteLength,
		Frame0Bytes: int(p.Frames[0].SizeWords) * 2,
		Frame1Bytes: int(p.Frames[1].SizeWords) * 2,
		Frame2Bytes: int(p.Frames[2].SizeWords) * 2,
		TotalRoads:  len(p.Roads),
		MinX:        p.MinX,
		MaxX:        p.MaxX,
		MinY:        p.MinY,
		MaxY:        p.MaxY,
	}

	streets := make(map[string]string)
	for _, rd := range p.Roads {
		if rd.StreetName != "" {
			prof.NamedRoads++
			for _, part := range strings.Split(rd.StreetName, "\t") {
				clean := strings.TrimSpace(part)
				if clean == "" {
					continue
				}
				nk := NormalizeSearchKey(clean)
				if nk != "" {
					if _, exists := streets[nk]; !exists {
						streets[nk] = clean
					}
				}
			}
		}
		switch {
		case rd.LayerSlot >= 12:
			prof.MotorwayRoads++
		case rd.LayerSlot >= 9:
			prof.PrimaryRoads++
		case rd.LayerSlot >= 7:
			prof.SecondaryRoads++
		default:
			prof.LocalRoads++
		}
	}
	prof.UniqueStreets = len(streets)

	if p.Background != nil {
		prof.TotalBDF = len(p.Background.Features)
		for _, feat := range p.Background.Features {
			switch feat.FeatureCode {
			case 0x0121, 0x0122:
				if feat.IsPolygon {
					prof.WaterPolygons++
				} else {
					prof.Rivers++
				}
			case 0x0123:
				prof.Rivers++
			case 0x0141:
				prof.Forests++
			case 0x0522, 0x0480, 0x0464:
				prof.Parks++
			case 0x0242:
				prof.Railways++
			case 0x0131:
				prof.UrbanPolygons++
			default:
				prof.OtherBDF++
			}
		}
	}
	if p.Names != nil {
		for _, sl := range p.Names.Slots {
			prof.NDFLabels += len(sl.Records)
		}
	}
	return prof, streets
}

// CompareParcels computes structural + street-name overlap metrics and renders side-by-side 1024x1024 maps.
func CompareParcels(orig, reexp *KiwiParcel, outDir string) (*ParcelComparison, error) {
	if orig == nil || reexp == nil {
		return nil, fmt.Errorf("both original and re-exported parcels must be non-nil")
	}

	origProf, origStreets := summarizeParcel(orig, "Original 2005 DVD")
	osmProf, osmStreets := summarizeParcel(reexp, "OSM -> KIWI Re-Export")

	var commonKeys, onlyOrigKeys, onlyOSMKeys []string
	for k := range origStreets {
		if _, ok := osmStreets[k]; ok {
			commonKeys = append(commonKeys, k)
		} else {
			onlyOrigKeys = append(onlyOrigKeys, k)
		}
	}
	for k := range osmStreets {
		if _, ok := origStreets[k]; !ok {
			onlyOSMKeys = append(onlyOSMKeys, k)
		}
	}
	sort.Strings(commonKeys)
	sort.Strings(onlyOrigKeys)
	sort.Strings(onlyOSMKeys)

	pickSample := func(keys []string, dict map[string]string, limit int) []string {
		n := len(keys)
		if n > limit {
			n = limit
		}
		out := make([]string, n)
		for i := 0; i < n; i++ {
			out[i] = dict[keys[i]]
		}
		return out
	}

	var pctOrig, pctOSM float64
	if len(origStreets) > 0 {
		pctOrig = 100.0 * float64(len(commonKeys)) / float64(len(origStreets))
	}
	if len(osmStreets) > 0 {
		pctOSM = 100.0 * float64(len(commonKeys)) / float64(len(osmStreets))
	}

	comp := &ParcelComparison{
		Original:       origProf,
		OSMReexport:    osmProf,
		CommonStreets:  len(commonKeys),
		OverlapOrigPct: pctOrig,
		OverlapOSMPct:  pctOSM,
		MatchingSample: pickSample(commonKeys, osmStreets, 25),
		OnlyOrigSample: pickSample(onlyOrigKeys, origStreets, 25),
		OnlyOSMSample:  pickSample(onlyOSMKeys, osmStreets, 25),
	}

	if outDir != "" {
		if err := os.MkdirAll(outDir, 0755); err != nil {
			return nil, err
		}
		const (
			tileW      = 1024
			tileH      = 1024
			dividerPx  = 16
		)
		origPNG := filepath.Join(outDir, "orig_2005.png")
		origSVG := filepath.Join(outDir, "orig_2005.svg")
		osmPNG := filepath.Join(outDir, "osm_kiwi_reexport.png")
		osmSVG := filepath.Join(outDir, "osm_kiwi_reexport.svg")

		if _, err := RenderMap([]*KiwiParcel{orig}, tileW, tileH, origPNG, origSVG); err != nil {
			return nil, fmt.Errorf("render original parcel: %w", err)
		}
		if _, err := RenderMap([]*KiwiParcel{reexp}, tileW, tileH, osmPNG, osmSVG); err != nil {
			return nil, fmt.Errorf("render re-exported OSM parcel: %w", err)
		}

		sidePNG := filepath.Join(outDir, "compare_side_by_side.png")
		if err := composeSideBySidePNG(origPNG, osmPNG, sidePNG, tileW, tileH, dividerPx); err != nil {
			return nil, err
		}

		comp.OrigPNG = "orig_2005.png"
		comp.OSMPNG = "osm_kiwi_reexport.png"
		comp.SideBySidePNG = "compare_side_by_side.png"

		jBytes, err := json.MarshalIndent(comp, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(outDir, "comparison.json"), jBytes, 0644); err != nil {
			return nil, err
		}
	}

	return comp, nil
}

func composeSideBySidePNG(leftPath, rightPath, outPath string, w, h, divider int) error {
	decodePNG := func(path string) (image.Image, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return png.Decode(f)
	}
	leftImg, err := decodePNG(leftPath)
	if err != nil {
		return fmt.Errorf("decode %s: %w", leftPath, err)
	}
	rightImg, err := decodePNG(rightPath)
	if err != nil {
		return fmt.Errorf("decode %s: %w", rightPath, err)
	}

	totalW := w*2 + divider
	canvas := image.NewNRGBA(image.Rect(0, 0, totalW, h))
	divCol := image.NewUniform(color.NRGBA{203, 213, 225, 255}) // #CBD5E1
	draw.Draw(canvas, image.Rect(w, 0, w+divider, h), divCol, image.Point{}, draw.Src)
	draw.Draw(canvas, image.Rect(0, 0, w, h), leftImg, leftImg.Bounds().Min, draw.Src)
	draw.Draw(canvas, image.Rect(w+divider, 0, totalW, h), rightImg, rightImg.Bounds().Min, draw.Src)

	out, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer out.Close()
	return png.Encode(out, canvas)
}
