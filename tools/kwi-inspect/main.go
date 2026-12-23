package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) < 3 {
		printUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	kwiPath := os.Args[2]

	data, err := os.ReadFile(kwiPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error reading %s: %v\n", kwiPath, err)
		os.Exit(1)
	}

	kwi, err := ParseKWI(data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error parsing KWI %s: %v\n", kwiPath, err)
		os.Exit(1)
	}

	switch cmd {
	case "info":
		printInfo(kwi)
	case "scan":
		printScan(kwi, data)
	case "diff":
		printDiff(kwi, data)
	case "extract":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: kwi-inspect extract <LOADING.KWI> <outDir>")
			os.Exit(2)
		}
		outDir := os.Args[3]
		if err := ExtractRegions(kwi, data, outDir); err != nil {
			fmt.Fprintf(os.Stderr, "extract failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Extracted %d platform(s) to %s\n", len(kwi.Platforms), outDir)
	case "splash":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: kwi-inspect splash <LOADING.KWI> <outDir>")
			os.Exit(2)
		}
		runSplash(kwi, data, os.Args[3])
	case "miut":
		jsonOut := ""
		if len(os.Args) >= 4 {
			jsonOut = os.Args[3]
		}
		runMIUT(kwi, data, jsonOut)
	case "disc-trace":
		if err := traceDisc(kwi, data, os.Args[3:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "optical":
		for _, p := range kwi.Platforms {
			fw := data[p.FwOffset : p.FwOffset+p.FwSize]
			if err := inspectOptical(p.Name, fw); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	case "progblock":
		runProgBlock(kwi, data)
	case "patch-test1":
		if len(os.Args) != 4 {
			fmt.Fprintln(os.Stderr, "usage: kwi-inspect patch-test1 <orig LOADING.KWI> <out LOADING.KWI>")
			os.Exit(2)
		}
		if err := runPatchTest1(data, os.Args[3]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "patch-test2":
		if len(os.Args) != 5 {
			fmt.Fprintln(os.Stderr, "usage: kwi-inspect patch-test2 <orig LOADING.KWI> <payload.bin> <out LOADING.KWI>")
			os.Exit(2)
		}
		if err := runPatchTest2(data, os.Args[3], os.Args[4]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "patch-doom":
		if len(os.Args) != 6 {
			fmt.Fprintln(os.Stderr, "usage: kwi-inspect patch-doom <orig LOADING.KWI> <doom.bin> <DOOM1.WAD> <out LOADING.KWI>")
			os.Exit(2)
		}
		if err := runPatchDoom(data, os.Args[3], os.Args[4], os.Args[5]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	default:
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "Usage: kwi-inspect <info|scan|diff|extract|splash|miut|disc-trace|optical|progblock|patch-test1|patch-test2|patch-doom> <LOADING.KWI> [outArg...]")
}

func printInfo(kwi *KWIFile) {
	fmt.Printf("Magic:          %s\n", kwi.Magic)
	fmt.Printf("FormatVersion:  0x%08X\n", kwi.FormatVersion)
	fmt.Printf("FileSize:       %d bytes (%d sectors)\n", kwi.FileSize, kwi.TotalSectors)
	fmt.Printf("PlatformCount:  %d\n", kwi.PlatformCount)
	for _, p := range kwi.Platforms {
		fmt.Printf("\n[Platform %d] %s (ver=%s, flags=0x%08X)\n", p.Index, p.Name, p.Version, p.Flags)
		fmt.Printf("  Sectors:  start=%d count=%d (offset=0x%X, size=%d)\n", p.StartSector, p.SectorCount, p.Offset, p.Size)
		fmt.Printf("  SHA256:   %s\n", p.SHA256)
		fmt.Printf("  ModuleID: %s (reserved=0x%08X)\n", p.ModuleID, p.Reserved)
		fmt.Printf("  img0:     offset=0x%X size=%d sha256=%s\n", p.Img0Offset, p.Img0Size, p.Img0SHA256)
		fmt.Printf("  img1:     offset=0x%X size=%d sha256=%s\n", p.Img1Offset, p.Img1Size, p.Img1SHA256)
		fmt.Printf("  fw:       offset=0x%X size=%d sha256=%s\n", p.FwOffset, p.FwSize, p.FwSHA256)
	}
}

func printScan(kwi *KWIFile, data []byte) {
	for _, p := range kwi.Platforms {
		fw := data[p.FwOffset : p.FwOffset+p.FwSize]
		report := ScanFirmware(fw, int64(p.FwOffset))
		fmt.Printf("=== Scan Platform %d: %s (fw offset=0x%X, size=%d bytes) ===\n", p.Index, p.Name, p.FwOffset, p.FwSize)
		fmt.Printf("Non-empty sectors: %d / %d\n", report.NonEmptySectors, report.TotalSectors)
		fmt.Printf("Non-empty ranges (%d):\n", len(report.NonEmptyRanges))
		for _, r := range report.NonEmptyRanges {
			relStart := r.StartOffset - int64(p.FwOffset)
			fmt.Printf("  fw+0x%07X (file 0x%07X..0x%07X, %d bytes)\n", relStart, r.StartOffset, r.EndOffset, r.Size)
			fmt.Printf("    hex:   %s\n", r.HeaderHex)
			fmt.Printf("    ascii: %s\n", r.HeaderASCII)
		}
		fmt.Printf("Signatures (%d):\n", len(report.Signatures))
		for _, sig := range report.Signatures {
			fmt.Printf("  0x%07X (fw+0x%07X): [%s] %s\n", sig.Offset, sig.Offset-int64(p.FwOffset), sig.Kind, sig.Detail)
		}
		fmt.Printf("Interesting strings (%d):\n", len(report.Strings))
		for _, st := range report.Strings {
			fmt.Printf("  0x%07X (fw+0x%07X): %s\n", st.Offset, st.Offset-int64(p.FwOffset), st.Text)
		}
		fmt.Println()
	}
}

func printDiff(kwi *KWIFile, data []byte) {
	if len(kwi.Platforms) < 2 {
		fmt.Println("Need at least 2 platforms to diff.")
		return
	}
	a := kwi.Platforms[0]
	b := kwi.Platforms[1]
	sub := []struct {
		label string
		sa    []byte
		sb    []byte
	}{
		{"Full Platform", data[a.Offset : a.Offset+a.Size], data[b.Offset : b.Offset+b.Size]},
		{"img0", data[a.Img0Offset : a.Img0Offset+a.Img0Size], data[b.Img0Offset : b.Img0Offset+b.Img0Size]},
		{"img1", data[a.Img1Offset : a.Img1Offset+a.Img1Size], data[b.Img1Offset : b.Img1Offset+b.Img1Size]},
		{"fw", data[a.FwOffset : a.FwOffset+a.FwSize], data[b.FwOffset : b.FwOffset+b.FwSize]},
	}
	fmt.Printf("Diff %s vs %s:\n", a.Name, b.Name)
	for _, s := range sub {
		d := DiffPlatforms(s.sa, s.sb)
		fmt.Printf("\n[%s] sizeA=%d sizeB=%d differingBytes=%d coalescedRanges=%d\n", s.label, d.SizeA, d.SizeB, d.DifferingBytes, d.TotalRanges)
		for _, r := range d.Ranges {
			fmt.Printf("  +0x%07X (%d bytes): A=%s B=%s\n", r.Offset, r.Length, r.SampleA, r.SampleB)
		}
	}
}

func runSplash(kwi *KWIFile, data []byte, outDir string) {
	for _, p := range kwi.Platforms {
		name := sanitizeName(p.Name)
		slots := []struct {
			label string
			off   int
			size  int
		}{
			{"img0", p.Img0Offset, p.Img0Size},
			{"img1", p.Img1Offset, p.Img1Size},
		}
		for _, sl := range slots {
			outPath := filepath.Join(outDir, fmt.Sprintf("%s_%s.png", name, sl.label))
			info, err := WriteSplashPNG(data[sl.off:sl.off+sl.size], outPath)
			if err != nil {
				fmt.Fprintf(os.Stderr, "splash decode failed (%s %s): %v\n", name, sl.label, err)
				os.Exit(1)
			}
			fmt.Printf("%s_%s -> %s (%dx%d, %d px, rle=%d B, hdr=%q, ts=%q)\n",
				name, sl.label, outPath, info.Width, info.Height, info.Pixels, info.RLEBytes, info.HeaderText, info.Timestamp)
		}
	}
}

func runMIUT(kwi *KWIFile, data []byte, jsonOut string) {
	for _, p := range kwi.Platforms {
		fw := data[p.FwOffset : p.FwOffset+p.FwSize]
		mods := ScanMIUTModules(fw, int64(p.FwOffset))
		fmt.Printf("=== MIUT Modules: %s (%d modules) ===\n", p.Name, len(mods))
		fmt.Printf("%-3s %-12s %-5s %-8s %-10s %-10s %-9s %-10s %-10s %s\n",
			"Idx", "Name", "Sub", "Ver", "Date", "FwOff", "EstSize", "VirtBase", "Entry", "Kseg1MMIO")
		for _, m := range mods {
			mmio := "-"
			if len(m.Kseg1MMIOBases) > 0 {
				mmio = strings.Join(m.Kseg1MMIOBases, ",")
			}
			fmt.Printf("%-3d %-12s %-5s %-8s %-10s 0x%07X  0x%06X  0x%08X 0x%08X %s\n",
				m.Index, m.Name, m.Subsystem, m.Version, m.BuildDate, m.FwOffset, m.EstSize, m.VirtBase, m.EntryAddr, mmio)
		}
		if jsonOut != "" && p.Index == 0 {
			if err := WriteGhidraMemoryMap(p.Name, p.FwSize, mods, jsonOut); err != nil {
				fmt.Fprintf(os.Stderr, "failed writing %s: %v\n", jsonOut, err)
				os.Exit(1)
			}
			fmt.Printf("\nWrote Ghidra memory map: %s\n", jsonOut)
		}
		fmt.Println()
	}
}

func runProgBlock(kwi *KWIFile, data []byte) {
	for _, p := range kwi.Platforms {
		fw := data[p.FwOffset : p.FwOffset+p.FwSize]
		blocks, err := ParseProgramBlocks(fw)
		if err != nil {
			fmt.Fprintf(os.Stderr, "progblock failed (%s): %v\n", p.Name, err)
			os.Exit(1)
		}
		fmt.Printf("=== Program Blocks: %s ===\n", p.Name)
		for _, pb := range blocks {
			fmt.Printf("[Block %d @ fw+0x%04X] title=%q target=%q date=%q hdrCsum=0x%08X sum32BE=0x%08X negSum=0x%08X match=%s\n",
				pb.Index, pb.FwOffset, pb.Title, pb.TargetRev, pb.BuildDate, pb.HeaderChecksum, pb.Sum32BE, pb.NegSum32BE, pb.HeaderMatch)
			if pb.Index == 0 {
				pass := 0
				inRange := 0
				for _, e := range pb.Blocks {
					status := "OOB"
					if e.InRange {
						inRange++
						if e.MatchSum32BE {
							status = "PASS"
							pass++
						} else {
							status = "FAIL"
						}
					}
					fmt.Printf("  b=%02d flash=0x%08X fwOff=0x%07X size=0x%06X flag=0x%02X stored=0x%08X actual=0x%08X [%s]\n",
						e.Index, e.FlashOffset, e.FwOffset, e.Size, e.Flag, e.StoredChecksum, e.ActualSum32BE, status)
				}
				fmt.Printf("  Summary: %d/%d in-range flash blocks passed sum32BE\n", pass, inRange)
			}
		}
		fmt.Println()
	}
}
