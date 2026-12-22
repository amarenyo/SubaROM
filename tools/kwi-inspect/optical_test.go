package main

import (
	"encoding/binary"
	"testing"
)

func TestOpticalInstructions(t *testing.T) {
	b := make([]byte, 120)
	put := func(i int, w uint32) { binary.LittleEndian.PutUint32(b[4*i:], w) }
	put(0, 0x34030046)
	put(1, 0xa2030005)
	put(2, 0x34030043)
	put(3, 0xa2030000)
	if h := packetStores(b); len(h) != 1 || h[8] != 0x43 {
		t.Fatal(h)
	}
	clear(b)
	for i, j := range []int{0, 4, 8, 12, 16, 19} {
		w := uint32(0x90620000)
		if i == 3 || i == 4 {
			w = 0x90790000
		}
		put(j, w+uint32(i))
	}
	for i, w := range map[int]uint32{1: 0x34190001, 5: 0x34190043, 9: 0x34190044, 13: 0x34020030, 20: 0x34190031, 24: 0x8c62008c, 28: 0x8c630084} {
		put(i, w)
	}
	for _, i := range []int{2, 6, 10, 14, 17, 21} {
		put(i, 0x17220000+uint32(36-i))
	}
	if isoCheck(b) != 0 || isoCheck(b[:112]) != -1 {
		t.Fatal("signature bounds")
	}
	put(17, 0x17220000)
	if isoCheck(b) != -1 {
		t.Fatal("accepted inconsistent branch")
	}
}
