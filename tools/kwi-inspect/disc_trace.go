package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
)

// The NEDD language block references a big-endian offset table.
// TXTD strings themselves have a little-endian size including the prefix.
func discText(fw []byte, table, txt, id int) (int, string, error) {
	if id < 0 || id > 65535 || table < 0 || table > len(fw)-4-id*4 || txt < 0 || txt > len(fw)-8 || string(fw[txt:txt+4]) != "TXTD" {
		return 0, "", fmt.Errorf("invalid text directory")
	}
	size := int(binary.BigEndian.Uint32(fw[txt+4:]))
	rel := int(binary.BigEndian.Uint32(fw[table+id*4:]))
	if size > len(fw)-txt || rel < 8 || rel > size-2 {
		return 0, "", fmt.Errorf("invalid text offset")
	}
	off := txt + rel
	n := int(binary.LittleEndian.Uint16(fw[off:]))
	if n < 2 || n > size-rel {
		return 0, "", fmt.Errorf("invalid text size")
	}
	return off + 2, string(fw[off+2 : off+n]), nil
}

func germanDiscMessages(fw []byte) error {
	table, txt, block := 0x9842e5, 0xa6bdc7, 0x9c0a41
	if len(fw) > 0xa58082 && string(fw[0xa5807e:0xa58082]) == "TXTD" {
		table, txt, block = 0x9844eb, 0xa5807e, 0x9c0d05
	}
	if len(fw) < txt+8 || string(fw[block:block+4]) != "NEDD" {
		return fmt.Errorf("unexpected resource layout")
	}
	n := int(binary.BigEndian.Uint32(fw[block+4:]))
	if n < 16 || n > len(fw)-block {
		return fmt.Errorf("bad NEDD span")
	}
	lang := fw[block : block+n]
	pos := bytes.Index(lang, []byte{0x83, 0x11, 0, 0xc3, 0x11})
	if pos < 0 {
		return fmt.Errorf("missing group 11")
	}
	group := lang[pos:]
	end := bytes.Index(group, []byte{0x83, 0x12, 0, 0xc3, 0x12})
	if end < 0 {
		return fmt.Errorf("missing group end")
	}
	group = group[:end]
	for _, slot := range []byte{0, 1, 2, 11} {
		i := bytes.Index(group, []byte{0xac, slot})
		if i < 0 || i+7 > len(group) || group[i+4] != 0 || group[i+5] != 0xec || group[i+6] != slot {
			return fmt.Errorf("bad slot %d", slot)
		}
		id := int(binary.BigEndian.Uint16(group[i+2:]))
		off, s, e := discText(fw, table, txt, id)
		if e != nil {
			return e
		}
		fmt.Printf("NEDD +%#x slot %#x -> TXTD %#x fw+%#x %q\n", block+pos+i, slot, id, off, s)
	}
	return nil
}

func probePVD(code, sector []byte) (bool, error) {
	if len(sector) != 2048 {
		return false, fmt.Errorf("expected one sector")
	}
	start := isoCheck(code)
	if start < 0 {
		return false, fmt.Errorf("missing CDFILE signature")
	}
	m := discCPU{code: code, mem: map[uint32]uint32{}}
	for i, v := range sector[:6] {
		m.mem[uint32(i)] = uint32(v)
	}
	stop, e := m.run(start, start+0x5c, start+0x94)
	return stop == start+0x5c, e
}

func traceDisc(kwi *KWIFile, data []byte, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("expected optional image")
	}
	var sector, root []byte
	if len(args) == 1 {
		f, e := os.Open(args[0])
		if e != nil {
			return e
		}
		defer f.Close()
		sector = make([]byte, 2048)
		if _, e = f.ReadAt(sector, 16*2048); e != nil {
			return e
		}
		if string(sector[:6]) == "\x01CD001" {
			root = make([]byte, 2048)
			if _, e = f.ReadAt(root, int64(binary.LittleEndian.Uint32(sector[158:]))*2048); e != nil {
				return e
			}
		}
	}
	for _, p := range kwi.Platforms {
		fw := data[p.FwOffset : p.FwOffset+p.FwSize]
		fmt.Println(p.Name, p.Version)
		if p.Version != "0910" || len(fw) < 0xd36000 {
			return fmt.Errorf("unsupported firmware")
		}
		if e := germanDiscMessages(fw); e != nil {
			return e
		}
		cd := fw[0x155000:0x159000]
		if sector != nil {
			ok, e := probePVD(cd, sector)
			if e != nil {
				return e
			}
			fmt.Printf("CDFILE sector 16 signature accepted=%v\n", ok)
			if ok {
				for _, q := range []string{"LOADING.KWI", "Version.TXT", "ALLDATA.KWI", "INDEXDAT.KWI", "SPEC.KWI", "METADATA.KWI"} {
					id := strings.ToUpper(q) + ";1"
					if !bytes.Contains(root, append([]byte{byte(len(id))}, []byte(id)...)) {
						return fmt.Errorf("missing identifier %q in first root sector", id)
					}
					match, e := compareCDFilename(cd, id, q)
					if e != nil {
						return e
					}
					reject, e := compareCDFilename(cd, id, "X"+q)
					if e != nil || reject || !match {
						return fmt.Errorf("unexpected comparison for %s: %v", q, e)
					}
					fmt.Printf("CDFILE %s matches %s\n", q, id)
				}
			}
			for i := 0; i < 6; i++ {
				bad := bytes.Clone(sector)
				bad[i] ^= 1
				if accepted, e := probePVD(cd, bad); e != nil || accepted {
					return fmt.Errorf("negative test failed at %d: %v", i, e)
				}
			}
		}
		code := fw[0xd31000:0xd36000]
		if binary.LittleEndian.Uint32(code[0x1894:]) != 0xa6300006 || binary.LittleEndian.Uint32(code[0x18d8:]) != 0x340f3e0a || binary.LittleEndian.Uint32(code[0x18dc:]) != 0xa4af0004 || binary.LittleEndian.Uint32(code[0x18e0:]) != 0x0e78113f {
			return fmt.Errorf("unknown event emission")
		}
		fmt.Println("event 0x3e0a, status at payload +6")
		if err := traceSelectors(fw); err != nil {
			return err
		}
		for _, g := range []struct {
			open, read int32
			stop       int
		}{{-1, 0, 0x3fbc}, {0, -1, 0x400c}, {0, 0, 0x402c}} {
			stop, err := mapReadGate(code, g.open, g.read)
			if err != nil {
				return err
			}
			if stop != g.stop {
				return fmt.Errorf("unexpected map branch %#x", stop)
			}
			fmt.Printf("simulated map open=%d read=%d -> VA %#x\n", g.open, g.read, 0x49e00000+stop)
		}
		for _, c := range []struct {
			l, v, a       int32
			flags, status uint32
		}{{0, 0, 0, 3, 0}, {-1, 0, 0, 1, 0}, {0, -1, 0, 3, 0}, {0, 0, -1, 2, 0x11}, {-1, -1, -1, 0, 0xe}} {
			flags, e := validationFlags(code, c.l, c.v, c.a)
			if e != nil {
				return e
			}
			status, e := discStatus(code, 0, flags)
			if e != nil {
				return e
			}
			if flags != c.flags || status != c.status {
				return fmt.Errorf("unexpected decision flags=%#x status=%#x", flags, status)
			}
			fmt.Printf("drive=0 simulated LOADING=%d VERSION=%d ALLDATA=%d flags=%#x status=%#x\n", c.l, c.v, c.a, flags, status)
		}
		for _, drive := range []uint32{0x41, 0x43, 0x45, 0x60, 0x64} {
			status, e := discStatus(code, drive, 0)
			if e != nil {
				return e
			}
			fmt.Printf("simulated drive=%#x flags=0 status=%#x\n", drive, status)
		}
	}
	return nil
}
