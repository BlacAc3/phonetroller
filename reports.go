package main

import "encoding/binary"

// The byte layouts that ViGEmBus, the Windows virtual controller driver, expects.
// They are kept apart from the Windows code so that they can be tested on any system.

// xusbReport is an XUSB_REPORT: what a wired Xbox 360 controller says.
func xusbReport(p padState) [12]byte {
	var b uint16
	for _, m := range []struct {
		from uint32
		to   uint16
	}{
		{bUp, 0x0001}, {bDown, 0x0002}, {bLeft, 0x0004}, {bRight, 0x0008},
		{bStart, 0x0010}, {bSelect, 0x0020}, {bL3, 0x0040}, {bR3, 0x0080},
		{bL1, 0x0100}, {bR1, 0x0200}, {bHome, 0x0400},
		{bSouth, 0x1000}, {bEast, 0x2000}, {bWest, 0x4000}, {bNorth, 0x8000},
	} {
		if p.buttons&m.from != 0 {
			b |= m.to
		}
	}
	var r [12]byte
	binary.LittleEndian.PutUint16(r[0:], b)
	r[2], r[3] = byte(round(p.brake*255)), byte(round(p.gas*255))
	for i, v := range []float64{p.lx, -p.ly, p.rx, -p.ry} { // here, up is positive
		binary.LittleEndian.PutUint16(r[4+2*i:], uint16(int16(round(v*32767))))
	}
	return r
}

// ds4Report is a DS4_REPORT: what a wired PS4 controller says. The last byte is padding.
func ds4Report(p padState) [10]byte {
	var b uint16
	for _, m := range []struct {
		from uint32
		to   uint16
	}{
		{bWest, 1 << 4}, {bSouth, 1 << 5}, {bEast, 1 << 6}, {bNorth, 1 << 7},
		{bL1, 1 << 8}, {bR1, 1 << 9}, {bSelect, 1 << 12}, {bStart, 1 << 13},
		{bL3, 1 << 14}, {bR3, 1 << 15},
	} {
		if p.buttons&m.from != 0 {
			b |= m.to
		}
	}
	if p.brake > 0.1 { // L2 and R2 also click
		b |= 1 << 10
	}
	if p.gas > 0.1 {
		b |= 1 << 11
	}
	x, y := axis(p.buttons, bLeft, bRight), axis(p.buttons, bUp, bDown)
	b |= [3][3]uint16{{7, 0, 1}, {6, 8, 2}, {5, 4, 3}}[y+1][x+1] // clockwise from up, 8 at rest

	var r [10]byte
	for i, v := range []float64{p.lx, p.ly, p.rx, p.ry} {
		r[i] = byte(ps4Stick(v))
	}
	binary.LittleEndian.PutUint16(r[4:], b)
	r[6] = byte(b2i(p.buttons&bHome != 0))
	r[7], r[8] = byte(round(p.brake*255)), byte(round(p.gas*255))
	return r
}

// axis turns two opposite D-pad buttons into -1, 0 or 1.
func axis(buttons, low, high uint32) int {
	return b2i(buttons&high != 0) - b2i(buttons&low != 0)
}

// ps4Stick maps -1..1 to 0..255, resting at 128.
func ps4Stick(v float64) int {
	if v < 0 {
		return round(128 + v*128)
	}
	return round(128 + v*127)
}
