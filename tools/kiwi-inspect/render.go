package main

import (
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RenderStats summarizes a rendered PNG+SVG map output.
type RenderStats struct {
	Parcels     int
	Roads       int
	NamedRoads  int
	Polygons    int
	Labels      int
	Vertices    int
	MinLat      float64
	MaxLat      float64
	MinLon      float64
	MaxLon      float64
	ParcelSpanX int
	ParcelSpanY int
}

type layerStyle struct {
	Col       color.NRGBA
	Hex       string
	WidthPNG  int
	WidthSVG  float64
	ZPriority int
}

// styleForRoad assigns visual styling based on KIWI Frame 0 hierarchy (lower slots = local streets, higher = motorways).
func styleForRoad(slot int) layerStyle {
	switch {
	case slot >= 12: // Motorway / Autobahn (e.g. A3 / E41)
		return layerStyle{color.NRGBA{249, 115, 22, 255}, "#F97316", 3, 2.8, 4}
	case slot >= 9: // Primary / trunk arteries (e.g. Seestrasse, Alte Landstrasse)
		return layerStyle{color.NRGBA{253, 224, 71, 240}, "#FDE047", 2, 1.9, 3}
	case slot >= 7: // Secondary / collector roads
		return layerStyle{color.NRGBA{224, 242, 254, 225}, "#E0F2FE", 2, 1.2, 2}
	default: // Local residential streets (Slots 0..6)
		return layerStyle{color.NRGBA{148, 163, 184, 195}, "#94A3B8", 1, 0.7, 1}
	}
}

type bgStyle struct {
	Col       color.NRGBA
	Hex       string
	ZPriority int
}

func styleForBackground(feat BDFFeature) bgStyle {
	switch feat.FeatureCode {
	case 0x0131: // Urban / built-up area
		return bgStyle{color.NRGBA{30, 41, 59, 255}, "#1E293B", 1}
	case 0x0141: // Forest / woods
		return bgStyle{color.NRGBA{20, 83, 45, 220}, "#14532D", 2}
	case 0x0522, 0x0480, 0x0464: // Park / open space / campus
		return bgStyle{color.NRGBA{27, 67, 50, 220}, "#1B4332", 3}
	case 0x0121, 0x0122, 0x0123: // Water (lakes, rivers, streams)
		if feat.IsPolygon {
			return bgStyle{color.NRGBA{3, 105, 161, 245}, "#0369A1", 4}
		}
		return bgStyle{color.NRGBA{56, 189, 248, 220}, "#38BDF8", 5}
	case 0x0242: // Railway
		return bgStyle{color.NRGBA{148, 163, 184, 180}, "#94A3B8", 6}
	default:
		return bgStyle{color.NRGBA{51, 65, 85, 140}, "#334155", 0}
	}
}

// inferParcelGeoSpan determines the lat/lon height and width of parcels in degrees.
func inferParcelGeoSpan(parcels []*KiwiParcel) (dLat, dLon float64) {
	dLat = 1.0 / 48.0 // Level 0 EU A-Format mesh
	dLon = 1.0 / 32.0

	lats := make([]float64, 0, len(parcels))
	lons := make([]float64, 0, len(parcels))
	for _, p := range parcels {
		lats = append(lats, p.Lat)
		lons = append(lons, p.Lon)
	}
	sort.Float64s(lats)
	sort.Float64s(lons)

	minDLat := math.Inf(1)
	for i := 1; i < len(lats); i++ {
		diff := lats[i] - lats[i-1]
		if diff > 0.001 && diff < minDLat {
			minDLat = diff
		}
	}
	minDLon := math.Inf(1)
	for i := 1; i < len(lons); i++ {
		diff := lons[i] - lons[i-1]
		if diff > 0.001 && diff < minDLon {
			minDLon = diff
		}
	}
	if !math.IsInf(minDLat, 1) {
		dLat = minDLat
	}
	if !math.IsInf(minDLon, 1) {
		dLon = minDLon
	}
	return dLat, dLon
}

// inferLocalExtent estimates the parcel-local coordinate scale (e.g. 0x1000, 0x4000, 0x8000, or 0x10000).
func inferLocalExtent(parcels []*KiwiParcel) (spanX, spanY int) {
	maxX, maxY := 0, 0
	for _, p := range parcels {
		if p.MaxX > maxX {
			maxX = p.MaxX
		}
		if p.MaxY > maxY {
			maxY = p.MaxY
		}
	}
	snap := func(v int) int {
		switch {
		case v <= 0:
			return 0x1000
		case v <= 0x1000:
			return 0x1000
		case v <= 0x4000:
			return 0x4000
		case v <= 0x8000:
			return 0x8000
		default:
			return 0x10000
		}
	}
	return snap(maxX), snap(maxY)
}

// RenderMap renders decoded Frame 1 background polygons, Frame 0 roads, and Frame 2 labels to PNG and SVG.
func RenderMap(parcels []*KiwiParcel, width, height int, pngPath, svgPath string) (*RenderStats, error) {
	return renderMapInternal(parcels, nil, width, height, pngPath, svgPath)
}

// RenderRouteOverlay renders decoded KIWI parcels together with a cyan route overlay and start/end markers.
func RenderRouteOverlay(parcels []*KiwiParcel, route *RouteResult, width, height int, pngPath, svgPath string) (*RenderStats, error) {
	return renderMapInternal(parcels, route, width, height, pngPath, svgPath)
}

func renderMapInternal(parcels []*KiwiParcel, route *RouteResult, width, height int, pngPath, svgPath string) (*RenderStats, error) {
	if len(parcels) == 0 {
		return nil, fmt.Errorf("no parcels to render")
	}
	dLat, dLon := inferParcelGeoSpan(parcels)
	spanX, spanY := inferLocalExtent(parcels)

	minLat, maxLat := math.Inf(1), math.Inf(-1)
	minLon, maxLon := math.Inf(1), math.Inf(-1)
	for _, p := range parcels {
		if p.Lat < minLat {
			minLat = p.Lat
		}
		if p.Lat+dLat > maxLat {
			maxLat = p.Lat + dLat
		}
		if p.Lon < minLon {
			minLon = p.Lon
		}
		if p.Lon+dLon > maxLon {
			maxLon = p.Lon + dLon
		}
	}
	if route != nil {
		for _, pt := range route.Points {
			if pt[0] < minLat {
				minLat = pt[0]
			}
			if pt[0] > maxLat {
				maxLat = pt[0]
			}
			if pt[1] < minLon {
				minLon = pt[1]
			}
			if pt[1] > maxLon {
				maxLon = pt[1]
			}
		}
	}

	midLat := (minLat + maxLat) * 0.5
	geoW := (maxLon - minLon) * math.Cos(midLat*math.Pi/180.0)
	geoH := maxLat - minLat
	if geoW > 0 && geoH > 0 {
		height = int(math.Round(float64(width) * (geoH / geoW)))
		if height < 200 {
			height = 200
		}
		if height > 4096 {
			height = 4096
		}
	}

	pad := 24.0
	drawW := float64(width) - 2*pad
	drawH := float64(height) - 2*pad

	toScreenGeo := func(lat, lon float64) (float64, float64) {
		sx := pad + ((lon-minLon)/(maxLon-minLon))*drawW
		sy := pad + ((maxLat-lat)/(maxLat-minLat))*drawH
		return sx, sy
	}
	toScreen := func(p *KiwiParcel, pt RoadPoint) (float64, float64) {
		lon := p.Lon + (float64(pt.X)/float64(spanX))*dLon
		lat := p.Lat + (float64(pt.Y)/float64(spanY))*dLat
		return toScreenGeo(lat, lon)
	}

	type styledBG struct {
		parcel *KiwiParcel
		feat   BDFFeature
		style  bgStyle
	}
	var allBG []styledBG
	for _, p := range parcels {
		if p.Background == nil {
			continue
		}
		for _, feat := range p.Background.Features {
			if len(feat.Points) < 2 {
				continue
			}
			allBG = append(allBG, styledBG{parcel: p, feat: feat, style: styleForBackground(feat)})
		}
	}
	sort.SliceStable(allBG, func(i, j int) bool {
		return allBG[i].style.ZPriority < allBG[j].style.ZPriority
	})

	type styledRoad struct {
		parcel *KiwiParcel
		road   RoadPolyline
		style  layerStyle
	}
	var allRoads []styledRoad
	totalVerts := 0
	namedRoads := 0
	for _, p := range parcels {
		for _, rd := range p.Roads {
			allRoads = append(allRoads, styledRoad{parcel: p, road: rd, style: styleForRoad(rd.LayerSlot)})
			totalVerts += len(rd.Points)
			if rd.StreetName != "" {
				namedRoads++
			}
		}
	}
	sort.SliceStable(allRoads, func(i, j int) bool {
		return allRoads[i].style.ZPriority < allRoads[j].style.ZPriority
	})

	// 1. Render PNG
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	bg := color.NRGBA{15, 23, 42, 255} // #0F172A
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetNRGBA(x, y, bg)
		}
	}

	for _, item := range allBG {
		screenPts := make([][2]float64, len(item.feat.Points))
		for i, pt := range item.feat.Points {
			sx, sy := toScreen(item.parcel, pt)
			screenPts[i] = [2]float64{sx, sy}
		}
		if item.feat.IsPolygon && len(screenPts) >= 3 {
			fillPolygon(img, screenPts, item.style.Col)
		} else {
			for k := 1; k < len(screenPts); k++ {
				drawThickLine(img, screenPts[k-1][0], screenPts[k-1][1], screenPts[k][0], screenPts[k][1], 1, item.style.Col)
			}
		}
	}

	gridCol := color.NRGBA{51, 65, 85, 90}
	for _, p := range parcels {
		x0, y0 := toScreen(p, RoadPoint{0, spanY})
		x1, y1 := toScreen(p, RoadPoint{spanX, 0})
		drawThickLine(img, x0, y0, x1, y0, 1, gridCol)
		drawThickLine(img, x1, y0, x1, y1, 1, gridCol)
		drawThickLine(img, x1, y1, x0, y1, 1, gridCol)
		drawThickLine(img, x0, y1, x0, y0, 1, gridCol)
	}

	for _, item := range allRoads {
		pts := item.road.Points
		for k := 1; k < len(pts); k++ {
			x0, y0 := toScreen(item.parcel, pts[k-1])
			x1, y1 := toScreen(item.parcel, pts[k])
			drawThickLine(img, x0, y0, x1, y1, item.style.WidthPNG, item.style.Col)
		}
	}

	if route != nil && len(route.Points) >= 2 {
		haloCol := color.NRGBA{8, 51, 68, 220}
		routeCol := color.NRGBA{34, 211, 238, 255} // #22D3EE
		for k := 1; k < len(route.Points); k++ {
			x0, y0 := toScreenGeo(route.Points[k-1][0], route.Points[k-1][1])
			x1, y1 := toScreenGeo(route.Points[k][0], route.Points[k][1])
			drawThickLine(img, x0, y0, x1, y1, 7, haloCol)
		}
		for k := 1; k < len(route.Points); k++ {
			x0, y0 := toScreenGeo(route.Points[k-1][0], route.Points[k-1][1])
			x1, y1 := toScreenGeo(route.Points[k][0], route.Points[k][1])
			drawThickLine(img, x0, y0, x1, y1, 4, routeCol)
		}
		sx, sy := toScreenGeo(route.Points[0][0], route.Points[0][1])
		ex, ey := toScreenGeo(route.Points[len(route.Points)-1][0], route.Points[len(route.Points)-1][1])
		fillCircle(img, sx, sy, 8, color.NRGBA{34, 197, 94, 255}) // green start
		fillCircle(img, ex, ey, 8, color.NRGBA{239, 68, 68, 255}) // red end
	}

	if err := os.MkdirAll(filepath.Dir(pngPath), 0o755); err != nil {
		return nil, err
	}
	pf, err := os.Create(pngPath)
	if err != nil {
		return nil, err
	}
	if err := png.Encode(pf, img); err != nil {
		pf.Close()
		return nil, err
	}
	pf.Close()

	// 2. Render SVG
	if err := os.MkdirAll(filepath.Dir(svgPath), 0o755); err != nil {
		return nil, err
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`+"\n", width, height, width, height)
	fmt.Fprintf(&sb, `<rect width="%d" height="%d" fill="#0F172A"/>`+"\n", width, height)

	for _, item := range allBG {
		tag := "polyline"
		extra := fmt.Sprintf(`fill="none" stroke="%s" stroke-width="1.2"`, item.style.Hex)
		if item.feat.FeatureCode == 0x0242 {
			extra += ` stroke-dasharray="4,3"`
		}
		if item.feat.IsPolygon && len(item.feat.Points) >= 3 {
			tag = "polygon"
			extra = fmt.Sprintf(`fill="%s" fill-opacity="0.88" stroke="none"`, item.style.Hex)
		}
		fmt.Fprintf(&sb, `<%s %s points="`, tag, extra)
		for idx, pt := range item.feat.Points {
			sx, sy := toScreen(item.parcel, pt)
			if idx > 0 {
				sb.WriteByte(' ')
			}
			fmt.Fprintf(&sb, "%.1f,%.1f", sx, sy)
		}
		fmt.Fprintf(&sb, `"><title>%s (0x%04X)</title></%s>`+"\n", html.EscapeString(item.feat.Category()), item.feat.FeatureCode, tag)
	}

	for _, p := range parcels {
		x0, y0 := toScreen(p, RoadPoint{0, spanY})
		x1, y1 := toScreen(p, RoadPoint{spanX, 0})
		fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="none" stroke="#334155" stroke-opacity="0.35" stroke-width="1"/>`+"\n",
			x0, y0, x1-x0, y1-y0)
	}

	for _, item := range allRoads {
		fmt.Fprintf(&sb, `<polyline fill="none" stroke="%s" stroke-width="%.1f" stroke-linecap="round" stroke-linejoin="round" points="`,
			item.style.Hex, item.style.WidthSVG)
		for idx, pt := range item.road.Points {
			sx, sy := toScreen(item.parcel, pt)
			if idx > 0 {
				sb.WriteByte(' ')
			}
			fmt.Fprintf(&sb, "%.1f,%.1f", sx, sy)
		}
		if item.road.StreetName != "" {
			fmt.Fprintf(&sb, `"><title>%s</title></polyline>`+"\n", html.EscapeString(item.road.StreetName))
		} else {
			sb.WriteString(`"/>` + "\n")
		}
	}

	if route != nil && len(route.Points) >= 2 {
		fmt.Fprintf(&sb, `<polyline fill="none" stroke="#083344" stroke-width="7.5" stroke-linecap="round" stroke-linejoin="round" stroke-opacity="0.85" points="`)
		var ptsStr strings.Builder
		for idx, pt := range route.Points {
			sx, sy := toScreenGeo(pt[0], pt[1])
			if idx > 0 {
				ptsStr.WriteByte(' ')
			}
			fmt.Fprintf(&ptsStr, "%.1f,%.1f", sx, sy)
		}
		sb.WriteString(ptsStr.String())
		sb.WriteString(`"/>` + "\n")
		fmt.Fprintf(&sb, `<polyline fill="none" stroke="#22D3EE" stroke-width="4.5" stroke-linecap="round" stroke-linejoin="round" stroke-opacity="0.95" points="%s"><title>STDKIR Route: %.2f km, %.1f min</title></polyline>`+"\n",
			ptsStr.String(), route.TotalMeters/1000.0, route.TotalSeconds/60.0)
		sx, sy := toScreenGeo(route.Points[0][0], route.Points[0][1])
		ex, ey := toScreenGeo(route.Points[len(route.Points)-1][0], route.Points[len(route.Points)-1][1])
		fmt.Fprintf(&sb, `<circle cx="%.1f" cy="%.1f" r="7" fill="#22C55E" stroke="#FFFFFF" stroke-width="2"><title>Start</title></circle>`+"\n", sx, sy)
		fmt.Fprintf(&sb, `<circle cx="%.1f" cy="%.1f" r="7" fill="#EF4444" stroke="#FFFFFF" stroke-width="2"><title>Destination</title></circle>`+"\n", ex, ey)
	}

	// Collect and place deduplicated SVG text labels (shields -> areas -> major streets)
	type placedLabel struct {
		x, y float64
	}
	var placed []placedLabel
	canPlace := func(x, y, minDist float64) bool {
		if x < pad || x > float64(width)-pad || y < pad || y > float64(height)-pad {
			return false
		}
		for _, pl := range placed {
			if math.Hypot(x-pl.x, y-pl.y) < minDist {
				return false
			}
		}
		placed = append(placed, placedLabel{x: x, y: y})
		return true
	}

	labelCount := 0
	for _, p := range parcels {
		if p.Names == nil {
			continue
		}
		for _, rec := range p.Names.Slots[10].Records {
			if !rec.HasCoord || rec.Text == "" {
				continue
			}
			sx, sy := toScreen(p, RoadPoint{X: rec.X, Y: rec.Y})
			if canPlace(sx, sy, 75.0) {
				txt := html.EscapeString(rec.Text)
				bw := float64(len(rec.Text))*7.5 + 10
				fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="15" rx="3" fill="#EA580C" stroke="#FED7AA" stroke-width="0.8"/>`+"\n",
					sx-bw/2, sy-11, bw)
				fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" text-anchor="middle" fill="#FFFFFF" font-family="sans-serif" font-weight="bold" font-size="10">%s</text>`+"\n",
					sx, sy, txt)
				labelCount++
			}
		}
		for _, rec := range p.Names.Slots[7].Records {
			if !rec.HasCoord || rec.Text == "" {
				continue
			}
			sx, sy := toScreen(p, RoadPoint{X: rec.X, Y: rec.Y})
			if canPlace(sx, sy, 85.0) {
				fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" text-anchor="middle" fill="#CBD5E1" font-family="sans-serif" font-weight="600" font-size="11" opacity="0.85">%s</text>`+"\n",
					sx, sy, html.EscapeString(rec.Text))
				labelCount++
			}
		}
	}

	seenStreet := make(map[string]struct{})
	for i := len(allRoads) - 1; i >= 0; i-- {
		item := allRoads[i]
		if item.road.LayerSlot < 9 || item.road.StreetName == "" {
			continue
		}
		if _, dup := seenStreet[item.road.StreetName]; dup {
			continue
		}
		mid := item.road.Points[len(item.road.Points)/2]
		sx, sy := toScreen(item.parcel, mid)
		if canPlace(sx, sy, 95.0) {
			seenStreet[item.road.StreetName] = struct{}{}
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" fill="#FEF08A" stroke="#0F172A" stroke-width="2.5" paint-order="stroke" font-family="sans-serif" font-size="9">%s</text>`+"\n",
				sx+3, sy-3, html.EscapeString(item.road.StreetName))
			labelCount++
		}
	}

	sb.WriteString("</svg>\n")
	if err := os.WriteFile(svgPath, []byte(sb.String()), 0o644); err != nil {
		return nil, err
	}

	return &RenderStats{
		Parcels:     len(parcels),
		Roads:       len(allRoads),
		NamedRoads:  namedRoads,
		Polygons:    len(allBG),
		Labels:      labelCount,
		Vertices:    totalVerts,
		MinLat:      minLat,
		MaxLat:      maxLat,
		MinLon:      minLon,
		MaxLon:      maxLon,
		ParcelSpanX: spanX,
		ParcelSpanY: spanY,
	}, nil
}

func fillCircle(img *image.NRGBA, cx, cy float64, radius int, col color.NRGBA) {
	bounds := img.Bounds()
	ix := int(math.Round(cx))
	iy := int(math.Round(cy))
	r2 := radius * radius
	for oy := -radius; oy <= radius; oy++ {
		for ox := -radius; ox <= radius; ox++ {
			if ox*ox+oy*oy > r2 {
				continue
			}
			px, py := ix+ox, iy+oy
			if px >= bounds.Min.X && px < bounds.Max.X && py >= bounds.Min.Y && py < bounds.Max.Y {
				blendPixel(img, px, py, col)
			}
		}
	}
}

// fillPolygon rasterizes a closed polygon onto img using even-odd scanline fill with alpha blending.
func fillPolygon(img *image.NRGBA, pts [][2]float64, col color.NRGBA) {
	if len(pts) < 3 {
		return
	}
	bounds := img.Bounds()
	minY, maxY := pts[0][1], pts[0][1]
	for _, pt := range pts[1:] {
		if pt[1] < minY {
			minY = pt[1]
		}
		if pt[1] > maxY {
			maxY = pt[1]
		}
	}

	yStart := int(math.Floor(minY))
	if yStart < bounds.Min.Y {
		yStart = bounds.Min.Y
	}
	yEnd := int(math.Ceil(maxY))
	if yEnd >= bounds.Max.Y {
		yEnd = bounds.Max.Y - 1
	}

	xs := make([]float64, 0, 16)
	for y := yStart; y <= yEnd; y++ {
		cy := float64(y) + 0.5
		xs = xs[:0]
		j := len(pts) - 1
		for i := 0; i < len(pts); i++ {
			xi, yi := pts[i][0], pts[i][1]
			xj, yj := pts[j][0], pts[j][1]
			if (yi <= cy && yj > cy) || (yj <= cy && yi > cy) {
				xInt := xi + (cy-yi)*(xj-xi)/(yj-yi)
				xs = append(xs, xInt)
			}
			j = i
		}
		sort.Float64s(xs)
		for k := 0; k+1 < len(xs); k += 2 {
			sx := int(math.Ceil(xs[k]))
			ex := int(math.Floor(xs[k+1]))
			if sx < bounds.Min.X {
				sx = bounds.Min.X
			}
			if ex >= bounds.Max.X {
				ex = bounds.Max.X - 1
			}
			for x := sx; x <= ex; x++ {
				blendPixel(img, x, y, col)
			}
		}
	}
}

func blendPixel(img *image.NRGBA, x, y int, c color.NRGBA) {
	if c.A == 255 {
		img.SetNRGBA(x, y, c)
		return
	}
	if c.A == 0 {
		return
	}
	dst := img.NRGBAAt(x, y)
	a := uint32(c.A)
	inv := 255 - a
	r := uint8((uint32(c.R)*a + uint32(dst.R)*inv) / 255)
	g := uint8((uint32(c.G)*a + uint32(dst.G)*inv) / 255)
	b := uint8((uint32(c.B)*a + uint32(dst.B)*inv) / 255)
	img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
}

func drawThickLine(img *image.NRGBA, x0f, y0f, x1f, y1f float64, thickness int, c color.NRGBA) {
	x0 := int(math.Round(x0f))
	y0 := int(math.Round(y0f))
	x1 := int(math.Round(x1f))
	y1 := int(math.Round(y1f))

	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}
	sx := -1
	if x0 < x1 {
		sx = 1
	}
	sy := -1
	if y0 < y1 {
		sy = 1
	}
	err := dx - dy
	r := thickness / 2
	bounds := img.Bounds()

	for {
		for oy := -r; oy <= r; oy++ {
			for ox := -r; ox <= r; ox++ {
				px, py := x0+ox, y0+oy
				if px >= bounds.Min.X && px < bounds.Max.X && py >= bounds.Min.Y && py < bounds.Max.Y {
					blendPixel(img, px, py, c)
				}
			}
		}
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}
