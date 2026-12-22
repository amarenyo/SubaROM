package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

// Preserve non-name fields and variable trailers while decoding the root P4.
type poiName struct {
	prefix, tail []byte
	key, name    string
	explicit     bool
}

func decodePOIName(b []byte) (poiName, error) {
	var p poiName
	if len(b) < 8 {
		return p, io.ErrUnexpectedEOF
	}
	var n int
	switch b[7] {
	case 0xff:
		n = 26
	case 0xfe:
		n = 24
	case 0xc1:
		n = 11
	case 0x61:
		n = 15
	default:
		return p, fmt.Errorf("unknown flags %x", b[7])
	}
	if len(b) <= n {
		return p, io.ErrUnexpectedEOF
	}
	p.prefix = b[:n]
	p.explicit = b[7] != 0x61
	for _, field := range []*string{&p.key, &p.name} {
		if n >= len(b) || n+1+int(b[n]) > len(b) {
			return p, fmt.Errorf("invalid name length at %d flags %x", n, b[7])
		}
		end := n + 1 + int(b[n])
		*field = latin1BytesToUTF8(b[n+1 : end])
		n = end
		if !p.explicit {
			p.name = p.key
			break
		}
	}
	p.tail = b[n:]
	return p, nil
}

func (p poiName) encode() []byte {
	b := bytes.Clone(p.prefix)
	for _, s := range []string{p.key, p.name} {
		v := utf8ToLatin1(s)
		b = append(b, byte(len(v)))
		b = append(b, v...)
		if !p.explicit {
			break
		}
	}
	return append(b, p.tail...)
}

func scanPOI(r io.ReaderAt, size int64, visit func(poiName)) error {
	hdr := make([]byte, 0x1d0)
	if _, e := r.ReadAt(hdr, 0); e != nil {
		return e
	}
	if string(hdr[:4]) != "DFSR" || string(hdr[16:20]) != "SRMX" {
		return fmt.Errorf("invalid DFSR")
	}
	ptr := dfsrPointers(hdr, []byte("IDX/POISR107.IDX"))
	if len(ptr) != 4 {
		return fmt.Errorf("unexpected root pointer count")
	}
	start := int64(ptr[3]) * 2
	end := 16 + 2*int64(binary.BigEndian.Uint32(hdr[8:]))
	if end != int64(len(hdr)) {
		return fmt.Errorf("unexpected SRHA location")
	}
	if _, e := r.ReadAt(hdr, end); e != nil {
		return e
	}
	if string(hdr[:4]) != "SRHA" {
		return fmt.Errorf("missing CITY table")
	}
	city := dfsrPointers(hdr, []byte("IDX/POISR107.IDX"))
	if len(city) < 5 {
		return fmt.Errorf("missing CITY pointers")
	}
	end = int64(city[0]) * 2
	if start >= end || end > size || end-start > 64<<20 {
		return fmt.Errorf("invalid P4 bounds")
	}
	b := make([]byte, end-start)
	if _, e := r.ReadAt(b, start); e != nil {
		return e
	}
	var prev byte
	for len(b) >= 2 {
		if b[0] != prev {
			return fmt.Errorf("broken chain at %x", end-int64(len(b)))
		}
		prev = b[1]
		n := int(prev) * 2
		if n == 0 {
			n = len(b)
		}
		if n > len(b) || n > 510 {
			return io.ErrUnexpectedEOF
		}
		p, e := decodePOIName(b[:n])
		if e != nil {
			return fmt.Errorf("at %x: %w", end-int64(len(b)), e)
		}
		if !bytes.Equal(p.encode(), b[:n]) {
			return fmt.Errorf("roundtrip mismatch")
		}
		visit(p)
		if prev == 0 {
			return nil
		}
		b = b[n:]
	}
	return io.ErrUnexpectedEOF
}

func runPOI(img *UDFImage, args []string) error {
	f, e := img.OpenFile("IDX/POISR107.IDX")
	if e != nil {
		return e
	}
	q := NormalizeSearchKey(strings.Join(args, " "))
	total, hits := 0, 0
	e = scanPOI(f, f.Size(), func(p poiName) {
		total++
		if q != "" && strings.Contains(NormalizeSearchKey(p.key+" "+p.name), q) {
			hits++
			if hits <= 20 {
				fmt.Printf("%q\n", p.name)
			}
		}
	})
	if e == nil {
		fmt.Printf("POI root: %d records roundtrip OK, %d matches\n", total, hits)
	}
	return e
}
