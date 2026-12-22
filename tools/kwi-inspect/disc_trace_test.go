package main

import (
	"encoding/binary"
	"testing"
)

func TestTextDirectoryBounds(t *testing.T) {
	b := make([]byte, 32)
	binary.BigEndian.PutUint32(b, 8)
	copy(b[8:], "TXTD")
	binary.BigEndian.PutUint32(b[12:], 12)
	binary.LittleEndian.PutUint16(b[16:], 4)
	copy(b[18:], "OK")
	off, s, e := discText(b, 0, 8, 0)
	if e != nil || off != 18 || s != "OK" {
		t.Fatal(off, s, e)
	}
	for _, id := range []int{-1, 1, 65536} {
		if _, _, e = discText(b, 0, 8, id); e == nil {
			t.Fatal(id)
		}
	}
	for i := 0; i < 20; i++ {
		if _, _, e = discText(b[:i], 0, 8, 0); e == nil {
			t.Fatal(i)
		}
	}
	b[16] = 5
	if _, _, e = discText(b, 0, 8, 0); e == nil {
		t.Fatal("record crosses chunk")
	}
}

func TestDiscDelaySlots(t *testing.T) {
	// Branch over the second increment. Likely branches annul the delay
	// instruction on a failed condition.
	for _, c := range []struct{ op, reg, want uint32 }{{4, 0, 1}, {4, 1, 3}, {20, 0, 1}, {20, 1, 2}, {21, 0, 2}, {21, 1, 1}} {
		b := make([]byte, 12)
		binary.LittleEndian.PutUint32(b, c.op<<26|1<<21|2)
		binary.LittleEndian.PutUint32(b[4:], 0x24420001)
		binary.LittleEndian.PutUint32(b[8:], 0x24420002)
		m := discCPU{code: b}
		m.r[1] = c.reg
		if _, e := m.run(0, 12); e != nil || m.r[2] != c.want {
			t.Fatal(c, m.r[2], e)
		}
	}
}

func TestDiscRejectUnsupported(t *testing.T) {
	for _, w := range []uint32{0xffffffff, 0x8c020000, 0x0c000000, 0x1000ffff} {
		b := make([]byte, 8)
		binary.LittleEndian.PutUint32(b, w)
		m := discCPU{code: b}
		if _, e := m.run(0); e == nil {
			t.Fatal(w)
		}
	}
	if _, e := probePVD(nil, make([]byte, 2048)); e == nil {
		t.Fatal("missing code")
	}
	if _, e := probePVD(nil, nil); e == nil {
		t.Fatal("missing sector")
	}
	if _, e := compareCDFilename(nil, string(make([]byte, 256)), ""); e == nil {
		t.Fatal("oversized id")
	}
}

func TestDiscCallStub(t *testing.T) {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b, 0x0c000010)
	binary.LittleEndian.PutUint32(b[4:], 0x3404000b)
	m := discCPU{code: b}
	called := false
	m.call = func(to int) error {
		if to != 64 || m.r[4] != 11 {
			t.Fatal("wrong call target or delay slot")
		}
		called = true
		return nil
	}
	if _, e := m.run(0, 8); e != nil || !called {
		t.Fatal(e)
	}
}

func TestEventHalfwordAndSelectorDelay(t *testing.T) {
	if _, err := identifyDiscUI(nil); err == nil {
		t.Fatal("accepted short payload")
	}
	u := discUI{handler: make([]byte, 0x2440), selector: make([]byte, 12), base: 0x2000, setter: 0x0c000001}
	binary.LittleEndian.PutUint32(u.handler[0x2410:], 0x94021006) // lhu v0,0x1006(zero)
	binary.LittleEndian.PutUint32(u.handler[0x2414:], 0xa6820272) // sh v0,0x272(s4)
	binary.LittleEndian.PutUint32(u.selector, u.setter)
	binary.LittleEndian.PutUint32(u.selector[4:], 0x94052272) // lhu is outside supported call delay slots
	if _, err := u.selectMessage(9, 0, 0, 0, 0); err == nil {
		t.Fatal("unsupported delay slot")
	}
	binary.LittleEndian.PutUint32(u.selector[4:], 0x34050007)
	if got, err := u.selectMessage(9, 0, 0, 0, 0); err != nil || got != 7 {
		t.Fatalf("got %d, %v", got, err)
	}
	if _, err := u.selectMessage(65536, 0, 0, 0, 0); err == nil {
		t.Fatal("truncated status")
	}
}
