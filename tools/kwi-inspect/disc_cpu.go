package main

import (
	"encoding/binary"
	"fmt"
)

// Only the integer instructions used in the isolated disc decision paths.
// No native execution, system calls, or device I/O. Unmodelled reads fail.
type discCPU struct {
	code []byte
	r    [32]uint32
	mem  map[uint32]uint32
	call func(int) error
}

func (m *discCPU) run(pc int, stops ...int) (int, error) {
	next := pc + 4
	for step := 0; step < 512; step++ {
		for _, end := range stops {
			if pc == end {
				return pc, nil
			}
		}
		if pc < 0 || pc%4 != 0 || pc > len(m.code)-4 {
			return pc, fmt.Errorf("invalid PC %#x", pc)
		}
		w := binary.LittleEndian.Uint32(m.code[pc:])
		op, s, t, d := w>>26, (w>>21)&31, (w>>16)&31, (w>>11)&31
		x, y := m.r[s], m.r[t]
		imm := int(int16(w))
		addr := x + uint32(imm)
		after := next + 4
		branch := func(taken, likely bool) {
			if taken {
				after = pc + 4 + 4*imm
			} else if likely {
				next = pc + 8
				after = pc + 12
			}
		}
		bad := func() error { return fmt.Errorf("unsupported instruction %#08x at +%#x", w, pc) }
		switch op {
		case 0:
			switch w & 63 {
			case 0:
				m.r[d] = y << ((w >> 6) & 31)
			case 3:
				m.r[d] = uint32(int32(y) >> ((w >> 6) & 31))
			case 0x2b:
				m.r[d] = 0
				if x < y {
					m.r[d] = 1
				}
			case 0x21:
				m.r[d] = x + y
			case 0x23:
				m.r[d] = x - y
			case 0x24:
				m.r[d] = x & y
			case 0x25:
				m.r[d] = x | y
			default:
				return pc, bad()
			}
		case 1:
			if t > 3 {
				return pc, bad()
			}
			branch((int32(x) < 0) == (t&1 == 0), t >= 2)
		case 2:
			after = int(w&0x3fff) * 4
		case 3:
			// All stubbed calls in the validator have simple delay slots.
			if m.call == nil || pc+8 > len(m.code) {
				return pc, bad()
			}
			delay := binary.LittleEndian.Uint32(m.code[pc+4:]) >> 26
			if delay != 0 && delay != 13 && delay != 35 && delay != 9 {
				return pc, bad()
			}
			if _, e := m.run(pc+4, pc+8); e != nil {
				return pc, e
			}
			if e := m.call(int(w&0x3fff) * 4); e != nil {
				return pc, e
			}
			next = pc + 8
			after = pc + 12
		case 4, 5, 20, 21:
			branch((x == y) == (op&1 == 0), op >= 20)
		case 6, 22:
			branch(int32(x) <= 0, op == 22)
		case 7, 23:
			branch(int32(x) > 0, op == 23)
		case 9:
			m.r[t] = addr
		case 10, 11:
			m.r[t] = 0
			if op == 10 && int32(x) < int32(imm) || op == 11 && x < uint32(imm) {
				m.r[t] = 1
			}
		case 12:
			m.r[t] = x & (w & 65535)
		case 13:
			m.r[t] = x | (w & 65535)
		case 15:
			m.r[t] = w << 16
		case 32, 35, 36, 37:
			v, ok := m.mem[addr]
			if !ok {
				return pc, fmt.Errorf("unmodelled read %#x at +%#x", addr, pc)
			}
			if op == 32 {
				v = uint32(int32(int8(v)))
			}
			if op == 36 {
				v &= 255
			}
			if op == 37 {
				v &= 65535
			}
			m.r[t] = v
		case 41:
			m.mem[addr] = y & 65535
		case 43:
			m.mem[addr] = y
		default:
			return pc, bad()
		}
		m.r[0] = 0
		pc, next = next, after
	}
	return pc, fmt.Errorf("step limit")
}

// Inject function return values, not a guessed drive state. The version
// result is deliberately independent from the map and firmware results.
func validationFlags(code []byte, loading, version, alldata int32) (uint32, error) {
	const flags = 0xd9901ee8
	m := discCPU{code: code, mem: map[uint32]uint32{flags: 0}}
	m.r[18] = flags
	m.call = func(target int) error {
		switch target {
		case 0x36b4:
			m.r[2] = uint32(loading)
		case 0x3e5c:
			m.r[2] = uint32(version)
		case 0x3f08:
			m.r[2] = uint32(alldata)
		default:
			return fmt.Errorf("unexpected call +%#x", target)
		}
		return nil
	}
	_, e := m.run(0x35c0, 0x360c)
	return m.mem[flags], e
}

func discStatus(code []byte, drive, flags uint32) (uint32, error) {
	m := discCPU{code: code, mem: map[uint32]uint32{0xd9900090: drive, 0xd9901ee8: flags, 0x49e04660: 0}}
	m.r[5] = 1 // force notification
	_, e := m.run(0x1444, 0x184c)
	return m.r[16], e
}

// CDFILE +0xff4 passes the ISO file identifier, query and identifier length.
func compareCDFilename(code []byte, id, query string) (bool, error) {
	m := discCPU{code: code, mem: map[uint32]uint32{}}
	if len(id) > 255 || len(query) > 255 {
		return false, fmt.Errorf("identifier too long")
	}
	m.r[4], m.r[5], m.r[6] = 0x100, 0x200, uint32(len(id))
	for i, v := range []byte(id) {
		m.mem[0x100+uint32(i)] = uint32(v)
	}
	for i, v := range []byte(query + "\x00") {
		m.mem[0x200+uint32(i)] = uint32(v)
	}
	_, e := m.run(0x3abc, 0x3b80)
	return m.r[2] == 0, e
}

// Execute the file-open and read decisions through the first header copy.
// A nonzero branch result is an injected I/O failure, not actual hardware.
func mapReadGate(code []byte, open, read int32) (int, error) {
	m := discCPU{code: code, mem: map[uint32]uint32{0x18: 1}}
	m.call = func(target int) error {
		switch target {
		case 0x42f4:
			if m.r[6] != 0x49e04a44 || m.r[7] != 11 {
				return fmt.Errorf("unexpected map filename arguments")
			}
			m.r[2] = uint32(open)
		case 0x4554:
			if m.r[4] != 1 || m.r[6] != 2048 {
				return fmt.Errorf("unexpected read arguments")
			}
			m.r[2] = uint32(read)
		case 0x454c:
			m.r[2] = 0
		default:
			return fmt.Errorf("unknown file operation %#x", target)
		}
		return nil
	}
	return m.run(0x3f98, 0x3fbc, 0x400c, 0x402c)
}
