package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func main() {
	if len(os.Args) < 3 {
		printUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	switch cmd {
	case "build-dvd-root":
		if err := dvdCommand(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	case "osm2kiwi":
		runOSM2Kiwi(os.Args[2:])
		return
	case "patch-alldata":
		runPatchAllData(os.Args[2:])
		return
	}

	isoPath := os.Args[2]

	img, err := OpenUDF(isoPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error opening UDF %s: %v\n", isoPath, err)
		os.Exit(1)
	}
	defer img.Close()

	switch cmd {
	case "build-test-cd":
		if err := buildTestCD(img, os.Args[3:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "build-test-dvdr":
		if len(os.Args) != 5 {
			fmt.Fprintln(os.Stderr, "usage: kiwi-inspect build-test-dvdr <original.iso> <patched LOADING.KWI> <out.iso>")
			os.Exit(2)
		}
		if err := buildTestDVDR(img, os.Args[2], os.Args[3], os.Args[4]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "audit-region":
		if len(os.Args) != 4 {
			fmt.Fprintln(os.Stderr, "expected ISO and osm2kiwi output directory")
			os.Exit(2)
		}
		if err := auditRegion(img, os.Args[3]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "poi":
		if err := runPOI(img, os.Args[3:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "udf":
		runUDF(img)
	case "alldata":
		runAllData(img)
	case "parcels":
		runParcels(img)
	case "index":
		runIndex(img)
	case "find":
		runFind(img, os.Args[3:])
	case "render":
		runRender(img, os.Args[3:])
	case "roundtrip":
		runRoundTrip(img, os.Args[3:])
	case "kir":
		runKIR(img, os.Args[3:])
	case "route":
		runRoute(img, os.Args[3:])
	case "search":
		runSearch(img, os.Args[3:])
	case "nav":
		runNav(img, os.Args[3:])
	case "compare":
		runCompare(img, os.Args[3:])
	case "extract":
		runExtract(img, os.Args[3:])
	default:
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "kiwi-inspect build-test-cd <original.iso> [--verify]")
	fmt.Fprintln(os.Stderr, "kiwi-inspect build-test-dvdr <original.iso> <patched LOADING.KWI> <out.iso>")
	fmt.Fprintln(os.Stderr, "kiwi-inspect build-dvd-root <iso> <patched ALLDATA.KWI> <new-folder-name> [--verify|--plan|--image]")
	fmt.Fprintln(os.Stderr, "Usage: kiwi-inspect <audit-region|poi|udf|alldata|parcels|index|find|render|roundtrip|kir|route|search|nav|compare|extract> <subaru-navi.iso> [args...]")
	fmt.Fprintln(os.Stderr, "       kiwi-inspect osm2kiwi <input.osm|input.osm.gz|input.osm.pbf> <outDir> [--city NAME] [--iso subaru-navi.iso] [--route lat1,lon1,lat2,lon2]")
	fmt.Fprintln(os.Stderr, "       kiwi-inspect patch-alldata <ALLDATA.KWI> <parcel1.bin> [...] [--verify-render outBase]")
}

func runOSM2Kiwi(args []string) {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: kiwi-inspect osm2kiwi <input.osm|input.osm.gz|input.osm.pbf> <outDir> [--city NAME] [--iso subaru-navi.iso] [--route lat1,lon1,lat2,lon2]")
		os.Exit(2)
	}
	osmPath := args[0]
	outDir := args[1]

	var opts OSMConvertOptions
	for i := 2; i < len(args); i++ {
		switch args[i] {
		case "--city":
			if i+1 < len(args) {
				i++
				opts.DefaultCity = args[i]
			}
		case "--iso":
			if i+1 < len(args) {
				i++
				opts.PatchISOPath = args[i]
			}
		case "--route":
			if i+1 < len(args) {
				i++
				parts := strings.Split(args[i], ",")
				if len(parts) != 4 {
					fmt.Fprintf(os.Stderr, "invalid --route %q (expected lat1,lon1,lat2,lon2)\n", args[i])
					os.Exit(2)
				}
				lat1, e1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
				lon1, e2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
				lat2, e3 := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
				lon2, e4 := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
				if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
					fmt.Fprintf(os.Stderr, "invalid coordinates in --route %q\n", args[i])
					os.Exit(2)
				}
				opts.TestRoutePts = [2][2]float64{{lat1, lon1}, {lat2, lon2}}
				opts.HasTestRoute = true
			}
		}
	}

	ds, err := LoadOSMFile(osmPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load OSM %s: %v\n", osmPath, err)
		os.Exit(1)
	}
	opts.SourceFile = osmPath
	res, err := ConvertOSMToKiwi(ds, outDir, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "convert OSM to KIWI: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("OSM -> KIWI Conversion Complete (%s)\n", osmPath)
	fmt.Printf("  Input:          %d nodes, %d ways, %d relations\n", len(ds.Nodes), len(ds.Ways), len(ds.Relations))
	fmt.Printf("  Default City:   %s\n", res.Manifest.DefaultCity)
	fmt.Printf("  Level 0 Parcels:%d (%d road segments, %d BDF features, %d NDF labels)\n",
		res.Manifest.ParcelCount, res.Manifest.RoadLinkCount, res.Manifest.BDFPolygons, res.Manifest.NDFLabels)
	fmt.Printf("  STDKIR Block:   %d nodes, %d links (%d one-way), %d prohibited turns (%d bytes, roundtrip OK)\n",
		res.Manifest.RoutingNodes, res.Manifest.RoutingLinks, res.Manifest.OnewayLinks, res.Manifest.ProhibTurns, len(res.RoutingBytes))
	fmt.Printf("  SADSR Address:  %d cities, %d streets, %d address ranges (%d bytes, DFSR OK)\n",
		res.Manifest.AddressCities, res.Manifest.AddressStreets, res.Manifest.AddressRanges, len(res.AddressBytes))
	for _, mp := range res.Manifest.Parcels {
		fmt.Printf("    -> %s (origin=%.5f,%.5f  size=%d B  roads=%d  bdf=%d  ndf=%d)\n",
			mp.File, mp.OriginLat, mp.OriginLon, mp.ByteSize, mp.Roads, mp.Polygons, mp.Labels)
	}
	if res.RouteResult != nil {
		fmt.Printf("  Test Route:     %.2f m, %.1f s, %d steps, %d blocked turns avoided\n",
			res.RouteResult.TotalMeters, res.RouteResult.TotalSeconds, len(res.RouteResult.Steps), res.RouteResult.BlockedTurnsSeen)
	}
	if len(res.Manifest.PatchPlan) > 0 {
		fmt.Printf("  ALLDATA Patch Plan (%s):\n", opts.PatchISOPath)
		for _, pp := range res.Manifest.PatchPlan {
			if pp.FoundExisting {
				fmt.Printf("    [MATCH] cell (%d,%d) %.5f,%.5f: Dir+0x%07X Old+0x%08X (%d B -> %d B) refs=%d\n",
					pp.CellLat, pp.CellLon, pp.OriginLat, pp.OriginLon, pp.DirByteOffset, pp.OldByteOffset, pp.OldByteLength, pp.NewByteSize, pp.NeighborRefs)
			} else {
				fmt.Printf("    [MISS]  cell (%d,%d) %.5f,%.5f: %s\n",
					pp.CellLat, pp.CellLon, pp.OriginLat, pp.OriginLon, pp.Note)
			}
		}
	}
	fmt.Printf("  Output Bundle:  %s (manifest.json, map.png, map.svg)\n", outDir)
}

func runCompare(img *UDFImage, args []string) {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: kiwi-inspect compare <subaru-navi.iso> <osm-parcel.bin> <outDir>")
		os.Exit(2)
	}
	osmBinPath := args[0]
	outDir := args[1]

	rawOSM, err := os.ReadFile(osmBinPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read %s: %v\n", osmBinPath, err)
		os.Exit(1)
	}
	osmParcel, err := ParseParcelBytes(rawOSM, PackedParcelPtr{}, 0, int64(len(rawOSM)))
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse re-exported OSM KIWI parcel %s: %v\n", osmBinPath, err)
		os.Exit(1)
	}

	adf, err := img.OpenFile("ALLDATA.KWI")
	if err != nil {
		fmt.Fprintf(os.Stderr, "open ALLDATA.KWI: %v\n", err)
		os.Exit(1)
	}
	slot, err := LocateLevel0ParcelSlot(adf, adf.Size(), osmParcel.Lat, osmParcel.Lon)
	if err != nil {
		fmt.Fprintf(os.Stderr, "locate original 2005 parcel near (%.5f, %.5f): %v\n", osmParcel.Lat, osmParcel.Lon, err)
		os.Exit(1)
	}
	origParcel, err := ParseParcel(adf, slot.OldPtr.PackedAddr, slot.OldPtr.Len32)
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse original 2005 parcel: %v\n", err)
		os.Exit(1)
	}

	comp, err := CompareParcels(origParcel, osmParcel, outDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "compare parcels: %v\n", err)
		os.Exit(1)
	}

	o, m := comp.Original, comp.OSMReexport
	fmt.Printf("KIWI Parcel Comparison at (%.5f, %.5f)\n", origParcel.Lat, origParcel.Lon)
	fmt.Printf("  %-22s %-18s %-18s\n", "Metric", "Original 2005 DVD", "OSM -> KIWI Re-Export")
	fmt.Printf("  %-22s %-18d %-18d\n", "Parcel Bytes", o.TotalBytes, m.TotalBytes)
	fmt.Printf("  %-22s %-18d %-18d\n", "Frame 0 (RDF) Bytes", o.Frame0Bytes, m.Frame0Bytes)
	fmt.Printf("  %-22s %-18d %-18d\n", "Frame 1 (BDF) Bytes", o.Frame1Bytes, m.Frame1Bytes)
	fmt.Printf("  %-22s %-18d %-18d\n", "Frame 2 (NDF) Bytes", o.Frame2Bytes, m.Frame2Bytes)
	fmt.Printf("  %-22s %-18d %-18d\n", "Road Polylines", o.TotalRoads, m.TotalRoads)
	fmt.Printf("  %-22s %-18d %-18d\n", "Named Polylines", o.NamedRoads, m.NamedRoads)
	fmt.Printf("  %-22s %-18d %-18d\n", "Unique Street Names", o.UniqueStreets, m.UniqueStreets)
	fmt.Printf("  %-22s %d/%d/%d/%d       %d/%d/%d/%d\n", "Hierarchy MW/Pri/Sec/Loc",
		o.MotorwayRoads, o.PrimaryRoads, o.SecondaryRoads, o.LocalRoads,
		m.MotorwayRoads, m.PrimaryRoads, m.SecondaryRoads, m.LocalRoads)
	fmt.Printf("  %-22s %-18d %-18d\n", "BDF Features Total", o.TotalBDF, m.TotalBDF)
	fmt.Printf("  %-22s %d/%d/%d/%d/%d/%d    %d/%d/%d/%d/%d/%d\n", "BDF Wat/Riv/For/Prk/Rl/Urb",
		o.WaterPolygons, o.Rivers, o.Forests, o.Parks, o.Railways, o.UrbanPolygons,
		m.WaterPolygons, m.Rivers, m.Forests, m.Parks, m.Railways, m.UrbanPolygons)
	fmt.Printf("  %-22s %-18d %-18d\n", "NDF Labels Total", o.NDFLabels, m.NDFLabels)
	fmt.Printf("  Street Name Overlap:   %d common streets (%.1f%% of 2005, %.1f%% of OSM)\n",
		comp.CommonStreets, comp.OverlapOrigPct, comp.OverlapOSMPct)
	fmt.Printf("  Sample Common:         %s\n", strings.Join(comp.MatchingSample, ", "))
	fmt.Printf("  Sample 2005-Only:      %s\n", strings.Join(comp.OnlyOrigSample, ", "))
	fmt.Printf("  Sample OSM-Only:       %s\n", strings.Join(comp.OnlyOSMSample, ", "))
	fmt.Printf("  Outputs written:       %s (orig_2005.png, osm_kiwi_reexport.png, compare_side_by_side.png, comparison.json)\n", outDir)
}

func runPatchAllData(args []string) {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: kiwi-inspect patch-alldata <ALLDATA.KWI> <parcel1.bin> [...] [--verify-render outBase]")
		os.Exit(2)
	}
	alldataPath := args[0]
	var parcelPaths []string
	var verifyRenderBase string
	for i := 1; i < len(args); i++ {
		if args[i] == "--verify-render" && i+1 < len(args) {
			i++
			verifyRenderBase = args[i]
			continue
		}
		parcelPaths = append(parcelPaths, args[i])
	}
	if len(parcelPaths) == 0 {
		fmt.Fprintln(os.Stderr, "patch-alldata: specify at least one replacement .bin parcel")
		os.Exit(2)
	}

	patches := make([]ParcelPatchInput, 0, len(parcelPaths))
	for _, pp := range parcelPaths {
		raw, err := os.ReadFile(pp)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read parcel %s: %v\n", pp, err)
			os.Exit(1)
		}
		parsed, err := ParseParcelBytes(raw, PackedParcelPtr{}, 0, int64(len(raw)))
		if err != nil {
			fmt.Fprintf(os.Stderr, "parse parcel %s: %v\n", pp, err)
			os.Exit(1)
		}
		patches = append(patches, ParcelPatchInput{
			OriginLat: parsed.Lat,
			OriginLon: parsed.Lon,
			Data:      raw,
		})
	}

	rep, err := PatchAllDataFile(alldataPath, patches)
	if err != nil {
		fmt.Fprintf(os.Stderr, "patch ALLDATA failed: %v\n", err)
		os.Exit(1)
	}

	f, err := os.Open(alldataPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "re-open patched ALLDATA: %v\n", err)
		os.Exit(1)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		fmt.Fprintf(os.Stderr, "stat patched ALLDATA: %v\n", err)
		os.Exit(1)
	}
	nbChecked, stitchedCnt, err := VerifyPatchedAllData(f, st.Size(), rep.Patched, verifyRenderBase)
	if err != nil {
		fmt.Fprintf(os.Stderr, "post-patch verification FAILED: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Patched ALLDATA.KWI: %s (%d -> %d bytes, +%d bytes)\n",
		rep.TargetPath, rep.OriginalSize, rep.NewSize, rep.NewSize-rep.OriginalSize)
	for _, pr := range rep.Patched {
		fmt.Printf("  [OK] (%.5f, %.5f) -> +0x%08X (%d B, ptr=0x%08X/%d) | dirPtrs=%d neighborBackRefs=%d\n",
			pr.OriginLat, pr.OriginLon, pr.NewByteOffset, pr.NewByteLength, pr.NewPtr.PackedAddr, pr.NewPtr.Len32,
			len(pr.UpdatedDirOffsets), pr.UpdatedBackRefCnt)
	}
	fmt.Printf("  Post-patch verification: PASS (neighbors verified=%d", nbChecked)
	if verifyRenderBase != "" {
		fmt.Printf(", stitched=%d, render=%s.png/.svg", stitchedCnt, verifyRenderBase)
	}
	fmt.Println(")")
}

func runExtract(img *UDFImage, args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: kiwi-inspect extract <subaru-navi.iso> <outDir> [--only relPath]")
		os.Exit(2)
	}
	outDir := args[0]
	var onlyPath string
	for i := 1; i < len(args); i++ {
		if args[i] == "--only" && i+1 < len(args) {
			i++
			onlyPath = strings.ToUpper(strings.TrimLeft(filepath.ToSlash(args[i]), "/"))
		}
	}

	buf := make([]byte, 4*1024*1024)
	var extractedFiles int
	var extractedBytes int64
	for _, e := range img.Entries() {
		if e.IsDir {
			continue
		}
		norm := strings.ToUpper(strings.TrimLeft(e.Path, "/"))
		if onlyPath != "" && norm != onlyPath {
			continue
		}
		uf, err := img.OpenFile(e.Path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open UDF entry %s: %v\n", e.Path, err)
			os.Exit(1)
		}
		dstPath := filepath.Join(outDir, filepath.FromSlash(strings.TrimLeft(e.Path, "/")))
		if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
			fmt.Fprintf(os.Stderr, "mkdir %s: %v\n", filepath.Dir(dstPath), err)
			os.Exit(1)
		}
		outF, err := os.Create(dstPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "create %s: %v\n", dstPath, err)
			os.Exit(1)
		}

		var off int64
		for off < uf.Size() {
			n, rerr := uf.ReadAt(buf, off)
			if n > 0 {
				if _, werr := outF.Write(buf[:n]); werr != nil {
					outF.Close()
					fmt.Fprintf(os.Stderr, "write %s: %v\n", dstPath, werr)
					os.Exit(1)
				}
				off += int64(n)
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				outF.Close()
				fmt.Fprintf(os.Stderr, "read %s at 0x%X: %v\n", e.Path, off, rerr)
				os.Exit(1)
			}
		}
		if err := outF.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "close %s: %v\n", dstPath, err)
			os.Exit(1)
		}
		if off != uf.Size() {
			fmt.Fprintf(os.Stderr, "size mismatch extracting %s: wrote %d, want %d\n", e.Path, off, uf.Size())
			os.Exit(1)
		}
		extractedFiles++
		extractedBytes += off
		fmt.Printf("  [OK] %-24s %12d bytes\n", e.Path, off)
	}
	if extractedFiles == 0 {
		fmt.Fprintf(os.Stderr, "no matching UDF files found (only=%q)\n", onlyPath)
		os.Exit(1)
	}
	fmt.Printf("Extracted %d file(s), %d bytes total -> %s\n", extractedFiles, extractedBytes, outDir)
}

func runUDF(img *UDFImage) {
	fmt.Printf("Partition [%d,%d), image sectors %d\n", img.partStart, img.partStart+img.partLen, img.isoSize/2048)
	var last int64
	for _, f := range img.Entries() {
		for _, x := range f.Extents {
			last = max(last, (x.ISOOffset+x.Length+2047)/2048)
			if f.Path == "ALLDATA.KWI" {
				fmt.Printf("ALLDATA extent sector %d bytes %d\n", x.ISOOffset/2048, x.Length)
			}
		}
	}
	fmt.Printf("Last data sector %d\n", last-1)
	for i := int64(16); i < 22; i++ {
		b, e := img.readSector(uint32(i))
		if e == nil && !bytes.Equal(b, make([]byte, 2048)) {
			fmt.Printf("%d %q\n", i, b[1:6])
		}
	}
	entries := img.Entries()
	fileCount := 0
	dirCount := 0
	var totalBytes int64
	for _, e := range entries {
		if e.IsDir {
			dirCount++
		} else {
			fileCount++
			totalBytes += e.Size
		}
	}
	fmt.Printf("VolumeID:    %s\n", img.VolumeID())
	fmt.Printf("TotalFiles:  %d\n", fileCount)
	fmt.Printf("TotalDirs:   %d\n", dirCount)
	fmt.Printf("TotalBytes:  %d\n\n", totalBytes)

	fmt.Println("Root files:")
	for _, e := range entries {
		if !e.IsDir && !strings.Contains(e.Path, "/") {
			fmt.Printf("  %-14s %12d bytes (extents=%d)\n", e.Path, e.Size, len(e.Extents))
		}
	}
}

func runAllData(img *UDFImage) {
	f, err := img.OpenFile("ALLDATA.KWI")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	info, err := ParseAllDataHeader(f, f.Size())
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse ALLDATA.KWI: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("FileSize:       %d bytes\n", info.FileSize)
	fmt.Printf("Spec:           %s\n", info.SpecString)
	fmt.Printf("FormatVersion:  %s\n", info.FormatVersion)
	fmt.Printf("DataVersion:    %s\n", info.DataVersion)
	fmt.Printf("FormatTitle:    %s\n", info.FormatTitle)
	fmt.Printf("InternalVer:    %s\n", info.InternalVer)
	fmt.Printf("LanguagesRaw:   %s\n", info.LanguagesRaw)
	fmt.Printf("GridBounds:     0x%04X 0x%04X 0x%04X 0x%04X\n", info.GridBounds[0], info.GridBounds[1], info.GridBounds[2], info.GridBounds[3])
	fmt.Printf("SectorSize:     %d\n", info.SectorSize)
	fmt.Printf("ExternalKWIs:   %s\n\n", strings.Join(info.ExternalKWIs, ", "))

	fmt.Printf("Countries (%d entries):\n", len(info.Countries))
	for _, c := range info.Countries {
		fmt.Printf("  ID=%2d (0x%02X)  ISO3=%s  Lang=%-3s  Side=%s\n", c.ID, c.ID, c.ISO3, c.DefaultLang, c.DrivingSide)
	}

	fmt.Printf("\nMap Levels (%d entries):\n", len(info.Levels))
	for _, lv := range info.Levels {
		fmt.Printf("  Level %d: byte=0x%02X sub=0x%02X off=0x%04X scale=1:%d..1:%d\n",
			lv.Index, lv.LevelByte, lv.SubFlag, lv.HeaderOffset, lv.MinScale, lv.MaxScale)
	}
}

func runParcels(img *UDFImage) {
	f, err := img.OpenFile("ALLDATA.KWI")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	survey, err := InspectParcels(f, f.Size())
	if err != nil {
		fmt.Fprintf(os.Stderr, "inspect parcels: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("SampledDirSectors: %d, NonEmptyEntries: %d, EmptyEntries: %d\n\n",
		survey.SampledDirSectors, survey.NonEmptyEntries, survey.EmptyEntries)
	for _, s := range survey.Samples {
		fmt.Printf("[DirSec %d @ 0x%X] id=0x%04X sectorOff=0x%08X sectors=%d (byteOff=0x%X)\n",
			s.DirSector, s.DirOffset, s.ParcelID, s.SectorOff, s.SectorCount, s.ByteOffset)
		fmt.Printf("  hex:  %s\n", s.HeaderHex)
		for idx, sub := range s.SubEntries {
			fmt.Printf("  sub[%d]: key=0x%08X len=0x%04X\n", idx, sub.Key, sub.Length)
		}
	}
}

func runIndex(img *UDFImage) {
	idf, err := img.OpenFile("INDEXDAT.KWI")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	idInfo, err := ParseIndexDat(idf, idf.Size())
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse INDEXDAT.KWI: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("INDEXDAT.KWI: size=%d header=%q vendor=%q label=%q\n\n",
		idInfo.FileSize, idInfo.HeaderID, idInfo.Vendor, idInfo.IndexLabel)

	zones, err := ParseZoneMappings(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse zone mappings: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Search Zones (%d entries -> IDX/SADSR1xx.IDX):\n", len(zones))
	for _, z := range zones {
		extra := ""
		if len(z.SampleText) > 0 {
			extra = " | samples: " + strings.Join(z.SampleText, ", ")
		}
		fmt.Printf("  SZCD=0x%08X  Code=%-3s  Region=%-3s  SADSR=%10d B  EN=%-28s  DE=%s%s\n",
			z.SZCD, z.ShortCode, z.RegionID, z.SADSRSize, z.NameEN, z.NameDE, extra)
	}
}

func runFind(img *UDFImage, args []string) {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: kiwi-inspect find <iso> <lat> <lon> [level0|level1]")
		os.Exit(2)
	}
	lat, err1 := strconv.ParseFloat(args[0], 64)
	lon, err2 := strconv.ParseFloat(args[1], 64)
	if err1 != nil || err2 != nil {
		fmt.Fprintln(os.Stderr, "invalid lat/lon")
		os.Exit(2)
	}
	dirStart, dirSecs, lvlName := Level0DirStartSec, Level0DirSectors, "level0"
	if len(args) >= 3 && strings.EqualFold(args[2], "level1") {
		dirStart, dirSecs, lvlName = Level1DirStartSec, Level1DirSectors, "level1"
	}

	f, err := img.OpenFile("ALLDATA.KWI")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	hits, totalUnique, err := FindParcelsNear(f, f.Size(), dirStart, dirSecs, lat, lon, 0.20)
	if err != nil {
		fmt.Fprintf(os.Stderr, "find error: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Indexed %d unique non-empty %s parcels; found %d within 0.20 deg of (%.4f, %.4f):\n",
		totalUnique, lvlName, len(hits), lat, lon)
	limit := 10
	if len(hits) < limit {
		limit = len(hits)
	}
	for i := 0; i < limit; i++ {
		h := hits[i]
		p, err := ParseParcel(f, h.Ptr.PackedAddr, h.Ptr.Len32)
		if err != nil {
			fmt.Printf("  [%d] addr=0x%08X len32=0x%04X err=%v\n", i, h.Ptr.PackedAddr, h.Ptr.Len32, err)
			continue
		}
		verts := 0
		named := 0
		var sampleRoads []string
		seenName := make(map[string]struct{})
		for _, rd := range p.Roads {
			verts += len(rd.Points)
			if rd.StreetName != "" {
				named++
				if _, dup := seenName[rd.StreetName]; !dup && len(sampleRoads) < 4 {
					seenName[rd.StreetName] = struct{}{}
					sampleRoads = append(sampleRoads, rd.StreetName)
				}
			}
		}
		bdfCount := 0
		if p.Background != nil {
			bdfCount = len(p.Background.Features)
		}
		fmt.Printf("  [%d] (%.6f, %.6f) dist=%.4f addr=0x%08X len=%d B roads=%d (named=%d) bdf=%d verts=%d x=[%d..%d] y=[%d..%d] sample=%q\n",
			i, p.Lat, p.Lon, h.DistDeg, h.Ptr.PackedAddr, h.ByteLength, len(p.Roads), named, bdfCount, verts, p.MinX, p.MaxX, p.MinY, p.MaxY, strings.Join(sampleRoads, ", "))
	}
}

func runRender(img *UDFImage, args []string) {
	if len(args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: kiwi-inspect render <iso> <lat> <lon> <outBase> [radiusDeg]")
		os.Exit(2)
	}
	lat, err1 := strconv.ParseFloat(args[0], 64)
	lon, err2 := strconv.ParseFloat(args[1], 64)
	if err1 != nil || err2 != nil {
		fmt.Fprintln(os.Stderr, "invalid lat/lon")
		os.Exit(2)
	}
	outBase := args[2]
	radius := 0.08
	if len(args) >= 4 {
		if rVal, err := strconv.ParseFloat(args[3], 64); err == nil {
			radius = rVal
		}
	}

	f, err := img.OpenFile("ALLDATA.KWI")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	searchR := radius
	if searchR < 0.05 {
		searchR = 0.05
	}
	hits, _, err := FindParcelsNear(f, f.Size(), Level0DirStartSec, Level0DirSectors, lat, lon, searchR)
	if err != nil {
		fmt.Fprintf(os.Stderr, "find error: %v\n", err)
		os.Exit(1)
	}
	if len(hits) == 0 {
		fmt.Fprintf(os.Stderr, "no parcels found near (%.4f, %.4f)\n", lat, lon)
		os.Exit(1)
	}

	var seeds []*KiwiParcel
	for _, h := range hits {
		if radius <= 0.0 && len(seeds) >= 1 {
			break
		}
		if h.DistDeg > radius && len(seeds) >= 1 {
			break
		}
		p, err := ParseParcel(f, h.Ptr.PackedAddr, h.Ptr.Len32)
		if err != nil {
			continue
		}
		seeds = append(seeds, p)
	}
	parcels := seeds
	if radius > 0.0 {
		parcels = ExpandNeighborsBFS(f, seeds, lat, lon, radius, 64)
	}

	stats, err := RenderMap(parcels, 1400, 1000, outBase+".png", outBase+".svg")
	if err != nil {
		fmt.Fprintf(os.Stderr, "render error: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Rendered %d parcel(s), %d roads (%d named), %d BDF features, %d labels, %d vertices -> %s.png & %s.svg\n",
		stats.Parcels, stats.Roads, stats.NamedRoads, stats.Polygons, stats.Labels, stats.Vertices, outBase, outBase)
	fmt.Printf("  Bounds: lat=[%.6f..%.6f] lon=[%.6f..%.6f] localSpan=(%d x %d)\n",
		stats.MinLat, stats.MaxLat, stats.MinLon, stats.MaxLon, stats.ParcelSpanX, stats.ParcelSpanY)
}

func runRoundTrip(img *UDFImage, args []string) {
	type target struct {
		Name   string
		Packed uint32
		Len32  uint16
	}
	targets := []target{
		{Name: "Kilchberg/Lake", Packed: 0x083EC12E, Len32: 0x04A7},
		{Name: "ZurichHB", Packed: 0x08F54C12, Len32: 0x0BF7},
		{Name: "Zurichberg", Packed: 0x08F5D720, Len32: 0x0331},
	}
	if len(args) >= 2 {
		p64, err1 := strconv.ParseUint(strings.TrimPrefix(strings.TrimPrefix(args[0], "0x"), "0X"), 16, 32)
		l64, err2 := strconv.ParseUint(strings.TrimPrefix(strings.TrimPrefix(args[1], "0x"), "0X"), 16, 16)
		if err1 != nil || err2 != nil {
			fmt.Fprintln(os.Stderr, "usage: kiwi-inspect roundtrip <iso> [<packedHex> <len32Hex>]")
			os.Exit(2)
		}
		targets = []target{{Name: "Custom", Packed: uint32(p64), Len32: uint16(l64)}}
	}

	f, err := img.OpenFile("ALLDATA.KWI")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}

	allPass := true
	for _, tg := range targets {
		raw, byteOff, byteLen, err := ReadParcelRaw(f, tg.Packed, tg.Len32)
		if err != nil {
			fmt.Printf("[%s] read error: %v\n", tg.Name, err)
			allPass = false
			continue
		}
		p, err := ParseParcelBytes(raw, PackedParcelPtr{PackedAddr: tg.Packed, Len32: tg.Len32}, byteOff, byteLen)
		if err != nil {
			fmt.Printf("[%s] parse error: %v\n", tg.Name, err)
			allPass = false
			continue
		}

		named := 0
		var samples []string
		seen := make(map[string]struct{})
		for _, rd := range p.Roads {
			if rd.StreetName != "" {
				named++
				entry := rd.StreetName
				if len(rd.Municipalities) > 0 {
					entry += " (" + rd.Municipalities[0] + ")"
				}
				if _, dup := seen[entry]; !dup && len(samples) < 5 {
					seen[entry] = struct{}{}
					samples = append(samples, entry)
				}
			}
		}
		bdfCount := 0
		if p.Background != nil {
			bdfCount = len(p.Background.Features)
		}
		ndfCount := 0
		if p.Names != nil {
			ndfCount = len(p.Names.ByWordOffset)
		}

		fmt.Printf("[%s] 0x%08X len=%d B (%.6f, %.6f) | roads=%d (named=%d) bdf=%d ndf=%d\n",
			tg.Name, tg.Packed, len(raw), p.Lat, p.Lon, len(p.Roads), named, bdfCount, ndfCount)

		if f0, ok := sliceFrame(raw, p.Frames[0]); ok {
			enc0, err := EncodeRoadFrame(p.RoadFrame)
			if err != nil || !bytes.Equal(f0, enc0) {
				fmt.Printf("  Frame 0 (RDF): FAIL (err=%v, diff=%s)\n", err, firstDiff(f0, enc0))
				allPass = false
			} else {
				fmt.Printf("  Frame 0 (RDF): PASS (%d bytes exact)\n", len(enc0))
			}
		}
		if f1, ok := sliceFrame(raw, p.Frames[1]); ok {
			enc1, err := EncodeBackgroundFrame(p.Background)
			if err != nil || !bytes.Equal(f1, enc1) {
				fmt.Printf("  Frame 1 (BDF): FAIL (err=%v, diff=%s)\n", err, firstDiff(f1, enc1))
				allPass = false
			} else {
				fmt.Printf("  Frame 1 (BDF): PASS (%d bytes exact)\n", len(enc1))
			}
		}
		if f2, ok := sliceFrame(raw, p.Frames[2]); ok {
			enc2, err := EncodeNameFrame(p.Names)
			if err != nil || !bytes.Equal(f2, enc2) {
				fmt.Printf("  Frame 2 (NDF): FAIL (err=%v, diff=%s)\n", err, firstDiff(f2, enc2))
				allPass = false
			} else {
				fmt.Printf("  Frame 2 (NDF): PASS (%d bytes exact)\n", len(enc2))
			}
		}
		encFull, err := EncodeParcel(p)
		if err != nil || !bytes.Equal(raw, encFull) {
			fmt.Printf("  Full Parcel:   FAIL (err=%v, diff=%s)\n", err, firstDiff(raw, encFull))
			allPass = false
		} else {
			fmt.Printf("  Full Parcel:   PASS (%d bytes exact)\n", len(encFull))
		}
		if len(samples) > 0 {
			fmt.Printf("  Sample links:  %s\n", strings.Join(samples, " | "))
		}
	}

	if !allPass {
		os.Exit(1)
	}
}

func runKIR(img *UDFImage, args []string) {
	lat, lon := 47.3769, 8.5417
	if len(args) >= 2 {
		vLat, err1 := strconv.ParseFloat(args[0], 64)
		vLon, err2 := strconv.ParseFloat(args[1], 64)
		if err1 != nil || err2 != nil {
			fmt.Fprintln(os.Stderr, "usage: kiwi-inspect kir <iso> [lat lon]")
			os.Exit(2)
		}
		lat, lon = vLat, vLon
	}

	kf, err := img.OpenFile("STDKIR.KWI")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	idx, err := ParseKIRIndex(kf, kf.Size())
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse STDKIR.KWI: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("STDKIR.KWI: size=%d B hdrWords=0x%04X totalDir=%d validEntries=%d\n",
		idx.FileSize, idx.HdrWords, idx.TotalDirEntries, len(idx.Entries))
	for _, lv := range idx.Levels {
		fmt.Printf("  Level %d: entries=%d\n", lv.Level, lv.EntryCount)
	}

	hits := idx.FindBlocksAt(lat, lon)
	fmt.Printf("\nBlocks containing (%.4f, %.4f): %d hits (top 8 by ascending area):\n", lat, lon, len(hits))
	for i := 0; i < len(hits) && i < 8; i++ {
		h := hits[i]
		bOff, bLen := DecodePackedAddr(h.Ptr.PackedAddr, h.Ptr.Len32)
		fmt.Printf("  [%d] idx=%5d flags=0x%04X off=0x%08X len=%6d B area=%.4f lat=[%.4f..%.4f] lon=[%.4f..%.4f]\n",
			i, h.Index, h.Flags, bOff, bLen, h.AreaDeg2(), h.MinLat, h.MaxLat, h.MinLon, h.MaxLon)
	}

	fmt.Println("\nBit-exact routing block round-trip verification:")
	verifyIndices := map[int]string{
		14164: "Zurich City/East",
		14163: "Zurich West/Limmattal",
		52:    "Zurich/Ostschweiz Backbone",
	}
	allPass := true
	for _, e := range idx.Entries {
		label, want := verifyIndices[e.Index]
		if !want {
			continue
		}
		raw, err := ReadKIRBlockRaw(kf, e)
		if err != nil {
			fmt.Printf("  [Idx %5d %s] read error: %v\n", e.Index, label, err)
			allPass = false
			continue
		}
		rb, err := ParseRoutingBlock(raw)
		if err != nil {
			fmt.Printf("  [Idx %5d %s] parse error: %v\n", e.Index, label, err)
			allPass = false
			continue
		}
		enc, err := EncodeRoutingBlock(rb)
		if err != nil || !bytes.Equal(raw, enc) {
			fmt.Printf("  [Idx %5d %s] FAIL: err=%v diff=%s\n", e.Index, label, err, firstDiff(raw, enc))
			allPass = false
			continue
		}
		oneway, prohib := 0, 0
		for _, lnk := range rb.Links {
			if lnk.IsOneway() {
				oneway++
			}
		}
		for _, nd := range rb.Nodes {
			prohib += len(nd.ProhibTurns)
		}
		fmt.Printf("  [Idx %5d %-26s] PASS (%6d B exact) | blockID=0x%04X nodes=%4d links=%4d oneway=%3d prohibTurns=%3d\n",
			e.Index, label, len(enc), rb.BlockID, len(rb.Nodes), len(rb.Links), oneway, prohib)
	}
	if !allPass {
		os.Exit(1)
	}
}

func runRoute(img *UDFImage, args []string) {
	if len(args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: kiwi-inspect route <iso> <startLat> <startLon> <endLat> <endLon> [outBase] [fastest|shortest]")
		os.Exit(2)
	}
	sLat, err1 := strconv.ParseFloat(args[0], 64)
	sLon, err2 := strconv.ParseFloat(args[1], 64)
	eLat, err3 := strconv.ParseFloat(args[2], 64)
	eLon, err4 := strconv.ParseFloat(args[3], 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		fmt.Fprintln(os.Stderr, "invalid start/end coordinates")
		os.Exit(2)
	}
	outBase := ""
	if len(args) >= 5 && args[4] != "-" {
		outBase = args[4]
	}
	mode := "fastest"
	if len(args) >= 6 {
		mode = strings.ToLower(args[5])
	}
	executeRouteAndRender(img, sLat, sLon, eLat, eLon, outBase, mode)
}

func executeRouteAndRender(img *UDFImage, sLat, sLon, eLat, eLon float64, outBase, mode string) {
	kf, err := img.OpenFile("STDKIR.KWI")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	idx, err := ParseKIRIndex(kf, kf.Size())
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse STDKIR.KWI: %v\n", err)
		os.Exit(1)
	}

	minLat := math.Min(sLat, eLat) - 0.04
	maxLat := math.Max(sLat, eLat) + 0.04
	minLon := math.Min(sLon, eLon) - 0.04
	maxLon := math.Max(sLon, eLon) + 0.04

	cand := idx.FindBlocksIntersecting(minLat, minLon, maxLat, maxLon, 0.50)
	if len(cand) < 2 {
		cand = idx.FindBlocksIntersecting(minLat, minLon, maxLat, maxLon, 2.50)
	}
	if len(cand) == 0 {
		fmt.Fprintf(os.Stderr, "no STDKIR routing blocks found covering route bounding box\n")
		os.Exit(1)
	}
	if len(cand) > 16 {
		cand = cand[:16]
	}

	var blocks []*RoutingBlock
	for _, c := range cand {
		raw, err := ReadKIRBlockRaw(kf, c)
		if err != nil {
			continue
		}
		rb, err := ParseRoutingBlock(raw)
		if err != nil {
			continue
		}
		blocks = append(blocks, rb)
	}
	g := BuildRoutingGraph(blocks)
	route, err := ComputeRoute(g, sLat, sLon, eLat, eLon, mode)
	if err != nil {
		fmt.Fprintf(os.Stderr, "route error: %v\n", err)
		os.Exit(1)
	}

	// Load ALLDATA Level 0 parcels along route corridor to resolve street names & optionally render map overlay.
	var parcels []*KiwiParcel
	af, err := img.OpenFile("ALLDATA.KWI")
	if err == nil {
		midLat := (sLat + eLat) * 0.5
		midLon := (sLon + eLon) * 0.5
		radDeg := math.Hypot(maxLat-minLat, maxLon-minLon) * 0.60
		if radDeg < 0.06 {
			radDeg = 0.06
		}
		hits, _, findErr := FindParcelsNear(af, af.Size(), Level0DirStartSec, Level0DirSectors, midLat, midLon, radDeg)
		if findErr == nil && len(hits) > 0 {
			var seeds []*KiwiParcel
			for i := 0; i < len(hits) && i < 6; i++ {
				if p, err := ParseParcel(af, hits[i].Ptr.PackedAddr, hits[i].Ptr.Len32); err == nil {
					seeds = append(seeds, p)
				}
			}
			parcels = ExpandNeighborsBFS(af, seeds, midLat, midLon, radDeg, 96)
		}
	}

	exactMatches, geoMatches := AttachStreetNames(route, parcels)

	fmt.Printf("Route (%s) across %d STDKIR block(s) (%d graph nodes):\n", mode, len(blocks), len(g.Nodes))
	fmt.Printf("  Start snap:  %.1f m   End snap: %.1f m\n", route.StartSnapDistM, route.EndSnapDistM)
	fmt.Printf("  Total dist:  %.2f km (%d segments)   Est. time: %.1f min\n",
		route.TotalMeters/1000.0, len(route.Steps), route.TotalSeconds/60.0)
	fmt.Printf("  Name links:  %d exact AllDataLinkID matches + %d geometric matches | blocked turns avoided: %d\n\n",
		exactMatches, geoMatches, route.BlockedTurnsSeen)
	for _, line := range RouteSummaryLines(route) {
		fmt.Println("  " + line)
	}

	if outBase != "" && len(parcels) > 0 {
		stats, err := RenderRouteOverlay(parcels, route, 1400, 1000, outBase+".png", outBase+".svg")
		if err != nil {
			fmt.Fprintf(os.Stderr, "render route overlay error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("\nRendered route overlay across %d parcels (%d roads, %d BDF) -> %s.png & %s.svg\n",
			stats.Parcels, stats.Roads, stats.Polygons, outBase, outBase)
	}
}

func runSearch(img *UDFImage, args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: kiwi-inspect search <iso> [--roundtrip [regionID] | <city> [street] [houseNum]]")
		os.Exit(2)
	}
	if args[0] == "--roundtrip" {
		regID := "107"
		if len(args) >= 2 {
			regID = args[1]
		}
		runAddressRoundTrip(img, regID)
		return
	}

	city := args[0]
	street := ""
	houseNum := 0
	if len(args) >= 2 {
		street = args[1]
	}
	if len(args) >= 3 {
		v, err := strconv.Atoi(args[2])
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid house number %q\n", args[2])
			os.Exit(2)
		}
		houseNum = v
	}

	sf, err := img.OpenFile("IDX/SADSR107.IDX")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	ai, err := OpenAddressIndex(sf, sf.Size())
	if err != nil {
		fmt.Fprintf(os.Stderr, "open address index: %v\n", err)
		os.Exit(1)
	}
	results, err := ai.Geocode(city, street, houseNum)
	if err != nil {
		fmt.Fprintf(os.Stderr, "geocode error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Address matches for (%q, %q, #%d): %d hit(s)\n", city, street, houseNum, len(results))
	limit := 10
	if len(results) < limit {
		limit = len(results)
	}
	for i := 0; i < limit; i++ {
		r := results[i]
		line := fmt.Sprintf("  [%d] %-13s City=%q", i, r.MatchType, r.City.DisplayName)
		if r.Street != nil {
			line += fmt.Sprintf(" Street=%q", r.Street.DisplayName)
		}
		if r.Range != nil {
			if r.Range.HasHouseNums {
				lo, hi := r.Range.RangeSpan()
				line += fmt.Sprintf(" HouseRange=[%d..%d]", lo, hi)
			}
			if r.Range.ZipCode != "" {
				line += fmt.Sprintf(" PLZ=%s", r.Range.ZipCode)
			}
		}
		line += fmt.Sprintf(" -> (%.6f, %.6f)", r.Lat, r.Lon)
		if r.LinkID != 0 {
			line += fmt.Sprintf(" LKID=0x%08X", r.LinkID)
		}
		fmt.Println(line)
	}
}

func runAddressRoundTrip(img *UDFImage, regID string) {
	path := fmt.Sprintf("IDX/SADSR%s.IDX", regID)
	sf, err := img.OpenFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	ai, err := OpenAddressIndex(sf, sf.Size())
	if err != nil {
		fmt.Fprintf(os.Stderr, "open %s: %v\n", path, err)
		os.Exit(1)
	}

	// 1. Round-trip ALL CITY P4 records bit-for-bit
	cityRaw := make([]byte, ai.CityP4End-ai.CityP4Off)
	if _, err := sf.ReadAt(cityRaw, ai.CityP4Off); err != nil {
		fmt.Fprintf(os.Stderr, "read CITY P4: %v\n", err)
		os.Exit(1)
	}
	cities, err := ai.LoadCities()
	if err != nil {
		fmt.Fprintf(os.Stderr, "load cities: %v\n", err)
		os.Exit(1)
	}
	var reencCities bytes.Buffer
	for _, c := range cities {
		reencCities.Write(EncodeCityRecord(c))
	}
	cityConsumed := reencCities.Len()
	cityPass := bytes.Equal(cityRaw[:cityConsumed], reencCities.Bytes())
	fmt.Printf("[%s] CITY P4:   %d records (%d / %d bytes) -> ", path, len(cities), cityConsumed, len(cityRaw))
	if cityPass {
		fmt.Println("PASS (bit-exact)")
	} else {
		fmt.Printf("FAIL (%s)\n", firstDiff(cityRaw[:cityConsumed], reencCities.Bytes()))
		os.Exit(1)
	}

	// 2. Round-trip ALL streets in ZURICH (exact city)
	var zh *CityRecord
	for i := range cities {
		if NormalizeSearchKey(cities[i].KeyName) == "ZURICH" {
			zh = &cities[i]
			break
		}
	}
	if zh == nil {
		zh = &cities[0]
	}
	streets, err := ai.LoadCityStreets(*zh)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load streets in %q: %v\n", zh.KeyName, err)
		os.Exit(1)
	}
	var root [12]byte
	_, _ = sf.ReadAt(root[:], ai.SCP2Off+int64(zh.SCTrieWordOff)*2)
	fnst := int64(binary.BigEndian.Uint32(root[0:4])) * 2
	var reencStreets bytes.Buffer
	var sampleStreet *StreetRecord
	for i := range streets {
		reencStreets.Write(EncodeStreetRecord(streets[i]))
		if sampleStreet == nil && NormalizeSearchKey(streets[i].KeyName) == "BAHNHOFSTRASSE" {
			sampleStreet = &streets[i]
		}
	}
	if sampleStreet == nil && len(streets) > 0 {
		sampleStreet = &streets[0]
	}
	scRaw := make([]byte, reencStreets.Len())
	_, _ = sf.ReadAt(scRaw, ai.SCP4Off+fnst)
	if bytes.Equal(scRaw, reencStreets.Bytes()) {
		fmt.Printf("[%s] STREET P4: %d records in %q (%d bytes exact) -> PASS (bit-exact)\n",
			path, len(streets), zh.DisplayName, len(scRaw))
	} else {
		fmt.Printf("[%s] STREET P4: FAIL (%s)\n", path, firstDiff(scRaw, reencStreets.Bytes()))
		os.Exit(1)
	}

	// 3. Round-trip ADDRESS RANGE P4 records for BAHNHOFSTRASSE (or first street)
	if sampleStreet != nil {
		ranges, err := ai.LoadAddressRanges(*sampleStreet)
		if err != nil {
			fmt.Fprintf(os.Stderr, "load ranges: %v\n", err)
			os.Exit(1)
		}
		var reencAR bytes.Buffer
		for _, r := range ranges {
			reencAR.Write(EncodeAddressRangeRecord(r))
		}
		arRaw := make([]byte, reencAR.Len())
		_, _ = sf.ReadAt(arRaw, ai.ARP4Off+int64(sampleStreet.ARWordOff)*2)
		if bytes.Equal(arRaw, reencAR.Bytes()) {
			fmt.Printf("[%s] RANGE P4:  %d records for %q (%d bytes exact) -> PASS (bit-exact)\n",
				path, len(ranges), sampleStreet.DisplayName, len(arRaw))
		} else {
			fmt.Printf("[%s] RANGE P4:  FAIL (%s)\n", path, firstDiff(arRaw, reencAR.Bytes()))
			os.Exit(1)
		}
	}
}

func runNav(img *UDFImage, args []string) {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, `usage: kiwi-inspect nav <iso> "<city>;<street>[;<num>]" "<city>;<street>[;<num>]" [outBase] [fastest|shortest]`)
		os.Exit(2)
	}
	parseAddr := func(spec string) (city, street string, num int) {
		parts := strings.Split(spec, ";")
		city = strings.TrimSpace(parts[0])
		if len(parts) >= 2 {
			street = strings.TrimSpace(parts[1])
		}
		if len(parts) >= 3 {
			if n, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil {
				num = n
			}
		}
		return
	}

	sCity, sStreet, sNum := parseAddr(args[0])
	eCity, eStreet, eNum := parseAddr(args[1])
	outBase := ""
	if len(args) >= 3 && args[2] != "-" {
		outBase = args[2]
	}
	mode := "fastest"
	if len(args) >= 4 {
		mode = strings.ToLower(args[3])
	}

	sf, err := img.OpenFile("IDX/SADSR107.IDX")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	ai, err := OpenAddressIndex(sf, sf.Size())
	if err != nil {
		fmt.Fprintf(os.Stderr, "open address index: %v\n", err)
		os.Exit(1)
	}

	fromHits, err := ai.Geocode(sCity, sStreet, sNum)
	if err != nil || len(fromHits) == 0 {
		fmt.Fprintf(os.Stderr, "start address %q not resolved: %v\n", args[0], err)
		os.Exit(1)
	}
	toHits, err := ai.Geocode(eCity, eStreet, eNum)
	if err != nil || len(toHits) == 0 {
		fmt.Fprintf(os.Stderr, "destination address %q not resolved: %v\n", args[1], err)
		os.Exit(1)
	}

	from := fromHits[0]
	to := toHits[0]
	printEndpoint := func(label string, g GeocodeResult) {
		st := ""
		if g.Street != nil {
			st = ", " + g.Street.DisplayName
		}
		hr := ""
		if g.Range != nil && g.Range.HasHouseNums {
			lo, hi := g.Range.RangeSpan()
			hr = fmt.Sprintf(" [%d..%d]", lo, hi)
		}
		fmt.Printf("  %-5s %s%s%s (%s) -> (%.6f, %.6f) LKID=0x%08X\n",
			label+":", g.City.DisplayName, st, hr, g.MatchType, g.Lat, g.Lon, g.LinkID)
	}

	fmt.Println("Geocoded Navigation Endpoints (IDX/SADSR107.IDX):")
	printEndpoint("From", from)
	printEndpoint("To", to)
	fmt.Println()

	executeRouteAndRender(img, from.Lat, from.Lon, to.Lat, to.Lon, outBase, mode)
}

func firstDiff(a, b []byte) string {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return fmt.Sprintf("len(%d vs %d) first diff at +0x%X (0x%02X vs 0x%02X)", len(a), len(b), i, a[i], b[i])
		}
	}
	if len(a) != len(b) {
		return fmt.Sprintf("len(%d vs %d)", len(a), len(b))
	}
	return "none"
}
