package main

import (
	"encoding/binary"
	"fmt"
)

type discUI struct {
	handler, selector []byte
	base              uint32
	start             int
	setter            uint32
}

func identifyDiscUI(fw []byte) (discUI, error) {
	if len(fw) < 0x10d0930 {
		return discUI{}, fmt.Errorf("short UI payload")
	}
	word := func(i int) uint32 { return binary.LittleEndian.Uint32(fw[i:]) }
	event, group, shift, base, setter := 0x10cff50, 0x10cf4c8, 0, uint32(0xd9a4ce84), uint32(0xf15646d)
	if word(event) != 0x13e0a {
		event, group, shift, base, setter = 0x10d0258, 0x10cf7d0, 0x270, 0xd9a4ce8c, 0xf1563a5
	}
	// Check the event descriptor, indexed dispatch, handler base and group call.
	for _, p := range []struct {
		off  int
		want uint32
	}{
		{event, 0x13e0a}, {event + 4, uint32(event + 0x6c8 + 0x4b4b3000)},
		{event + 0x6cc, 1}, {event + 0x6d0, 0x120}, {0xf50ad8, 0x4c40427c}, {0xf51284, 0xf10c8cc},
		{0xf7f37c, 0x3c14d9a5}, {0xf7f380, 0x26940000 | base&65535},
		{group, 0x11}, {group + 4, uint32(0x4c5099e8 - shift)},
		{0x1056a24 - shift, 0x34050011}, {0x1056b6c - shift, uint32(0xf1427bd - shift/4)},
	} {
		if word(p.off) != p.want {
			return discUI{}, fmt.Errorf("unexpected UI word at %#x: %#x", p.off, word(p.off))
		}
	}
	return discUI{fw[0xf7d000:0xf8d000], fw[0x104d000:0x105d000], base, 0x9f00 - shift, setter}, nil
}

// Inject the first event pair, then enter the selector independently.
// This does not simulate scheduling or rendering.
func (u discUI) selectMessage(status, mode, aux, flag, kind uint32) (uint32, error) {
	mem := map[uint32]uint32{0x2c: 0x1000, 0x1004: 0, 0x1006: status, u.base + 0x17c: mode, u.base + 0x5c4: aux, u.base + 0x6cc: flag, u.base + 0x85a: kind}
	h := discCPU{code: u.handler, mem: mem}
	h.r[20] = u.base
	if _, err := h.run(0x2410, 0x2440); err != nil {
		return 0, err
	}
	if v, ok := mem[u.base+0x272]; !ok || v != status {
		return 0, fmt.Errorf("event store mismatch")
	}
	m := discCPU{code: u.selector, mem: mem}
	var stops []int
	for i := u.start; i < u.start+0x2d0 && i+4 <= len(m.code); i += 4 {
		if binary.LittleEndian.Uint32(m.code[i:]) == u.setter {
			stops = append(stops, i+8)
		}
	}
	m.call = func(target int) error {
		if target != int(u.setter&0x3fff)*4 {
			return fmt.Errorf("unexpected UI call %#x", target)
		}
		return nil
	}
	_, err := m.run(u.start, stops...)
	return m.r[5], err
}

func traceSelectors(fw []byte) error {
	u, err := identifyDiscUI(fw)
	if err != nil {
		return err
	}
	for i, want := range [...]uint32{27, 1, 7, 6, 27, 27, 7, 7, 2, 3, 4, 4, 4, 7, 0, 1, 5, 0, 7} {
		s := uint32(i)
		v, e := u.selectMessage(s, 0, 0, 0, 0)
		if e != nil {
			return fmt.Errorf("status %#x: %w", s, e)
		}
		if v != want {
			return fmt.Errorf("status %#x selected %#x, want %#x", s, v, want)
		}
		fmt.Printf("status=%#x selector=%#x\n", s, v)
	}
	for _, c := range [][5]uint32{{0, 0, 0, 1, 0x100}, {0, 1, 100, 0, 0}, {0, 2, 100, 0, 0}, {0, 1, 0, 0, 0}} {
		v, e := u.selectMessage(c[0], c[1], c[2], c[3], c[4])
		if e != nil {
			return e
		}
		fmt.Printf("special %#x selector=%#x\n", c, v)
	}
	at := fw[0x15a000:0x15e800]
	for _, op := range []uint32{0x43, 0x46, 0xa8, 0xad, 0xbe} {
		m := discCPU{code: at}
		m.r[20] = op
		stop, e := m.run(0x3338, 0x3690, 0x3464, 0x3784, 0x3894)
		if e != nil {
			return e
		}
		fmt.Printf("ATAPI %#x -> +%#x s2=%#x\n", op, stop, m.r[18])
	}
	for _, pair := range []uint32{0x3000, 0x3a00, 0x5300} {
		m := discCPU{code: at}
		m.r[19] = pair
		if _, e := m.run(0x1abc, 0x1c6c); e != nil {
			return e
		}
		fmt.Printf("sense %#x -> s2=%#x\n", pair, m.r[18])
	}
	return nil
}
