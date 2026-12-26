// Package qrcode draws QR codes without any network or dependency: byte
// mode, error correction level M, versions 1 to 10 (up to 213 bytes),
// which covers a share's public link with room to spare. It exists so
// the control panel and the terminal can show a link for a phone to
// scan; it encodes only what it is given.
package qrcode

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Code is an encoded QR symbol: Size×Size modules, without quiet zone.
type Code struct {
	Version int
	Size    int
	mods    []bool // row-major, true = dark
}

// Dark reports whether the module at column x, row y is dark.
func (c *Code) Dark(x, y int) bool { return c.mods[y*c.Size+x] }

// block layout of one version at level M: error correction codewords per
// block, then (blocks, data codewords) for each of the two groups.
type layout struct {
	ec         int
	b1, d1     int
	b2, d2     int
	align      []int
	remainBits int
}

var versionsM = [...]layout{
	1:  {10, 1, 16, 0, 0, nil, 0},
	2:  {16, 1, 28, 0, 0, []int{6, 18}, 7},
	3:  {26, 1, 44, 0, 0, []int{6, 22}, 7},
	4:  {18, 2, 32, 0, 0, []int{6, 26}, 7},
	5:  {24, 2, 43, 0, 0, []int{6, 30}, 7},
	6:  {16, 4, 27, 0, 0, []int{6, 34}, 7},
	7:  {18, 4, 31, 0, 0, []int{6, 22, 38}, 0},
	8:  {22, 2, 38, 2, 39, []int{6, 24, 42}, 0},
	9:  {22, 3, 36, 2, 37, []int{6, 26, 46}, 0},
	10: {26, 4, 43, 1, 44, []int{6, 28, 50}, 0},
}

const maxVersion = 10

func (l layout) dataCodewords() int { return l.b1*l.d1 + l.b2*l.d2 }

// capacity is how many bytes version v holds in byte mode.
func capacity(v int) int {
	bits := versionsM[v].dataCodewords()*8 - 4 - countBits(v)
	return bits / 8
}

func countBits(v int) int {
	if v < 10 {
		return 8
	}
	return 16
}

// Encode makes the smallest code (level M) that holds text. Text that
// doesn't fit version 10 is an error, never truncated.
func Encode(text string) (*Code, error) { return encode(text, -1) }

// encode uses the given mask (0..7), or the best one when mask < 0.
func encode(text string, force int) (*Code, error) {
	data := []byte(text)
	if len(data) == 0 {
		return nil, errors.New("qrcode: nothing to encode")
	}
	v := 1
	for ; v <= maxVersion && capacity(v) < len(data); v++ {
	}
	if v > maxVersion {
		return nil, fmt.Errorf("qrcode: %d bytes is too long (at most %d)", len(data), capacity(maxVersion))
	}
	l := versionsM[v]

	// Data bits: mode 0100, count, bytes, terminator, padding.
	var bb bitBuf
	bb.put(0b0100, 4)
	bb.put(len(data), countBits(v))
	for _, b := range data {
		bb.put(int(b), 8)
	}
	total := l.dataCodewords() * 8
	for i := 0; i < 4 && len(bb) < total; i++ {
		bb = append(bb, false)
	}
	for len(bb)%8 != 0 {
		bb = append(bb, false)
	}
	for pad := 0; len(bb) < total; pad++ {
		bb.put([]int{0xEC, 0x11}[pad%2], 8)
	}
	cw := bb.bytes()

	// Split into blocks, add error correction, interleave.
	var blocks, ecs [][]byte
	off := 0
	for g, n := range []int{l.b1, l.b2} {
		size := []int{l.d1, l.d2}[g]
		for i := 0; i < n; i++ {
			blk := cw[off : off+size]
			off += size
			blocks = append(blocks, blk)
			ecs = append(ecs, rsEncode(blk, l.ec))
		}
	}
	var final []byte
	for i := 0; i < l.d1 || i < l.d2; i++ {
		for _, b := range blocks {
			if i < len(b) {
				final = append(final, b[i])
			}
		}
	}
	for i := 0; i < l.ec; i++ {
		for _, e := range ecs {
			final = append(final, e[i])
		}
	}

	m := newMatrix(v)
	m.placeData(final, l.remainBits)

	best, bestScore := -1, 0
	var bestMods []bool
	for mask := 0; mask < 8; mask++ {
		if force >= 0 && mask != force {
			continue
		}
		t := m.clone()
		t.applyMask(mask)
		t.drawFormat(mask)
		if score := t.penalty(); best < 0 || score < bestScore {
			best, bestScore, bestMods = mask, score, t.mods
		}
	}
	return &Code{Version: v, Size: m.size, mods: bestMods}, nil
}

// SVG draws the code as dark squares on a white tile with a quiet zone
// of four modules, so it scans on light and dark pages alike. The text
// itself is not in the markup.
func (c *Code) SVG() string {
	const quiet = 4
	n := c.Size + 2*quiet
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ` + strconv.Itoa(n) + ` ` + strconv.Itoa(n) +
		`" shape-rendering="crispEdges" role="img" aria-label="QR code"><rect width="100%" height="100%" fill="#fff"/><path fill="#000" d="`)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if !c.Dark(x, y) {
				continue
			}
			// Runs of dark modules on a row become one rectangle.
			run := 1
			for x+run < c.Size && c.Dark(x+run, y) {
				run++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", x+quiet, y+quiet, run, run)
			x += run - 1
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String()
}

// Terminal draws the code with half-block characters, two module rows
// per line, in black on white set by ANSI colours (so a light or dark
// terminal theme shows it the same way), with a quiet zone of two
// modules.
func (c *Code) Terminal() string {
	const quiet = 2
	n := c.Size + 2*quiet
	dark := func(x, y int) bool {
		x, y = x-quiet, y-quiet
		return x >= 0 && y >= 0 && x < c.Size && y < c.Size && c.Dark(x, y)
	}
	var b strings.Builder
	for y := 0; y < n; y += 2 {
		b.WriteString("\x1b[30;47m")
		for x := 0; x < n; x++ {
			top, bot := dark(x, y), y+1 < n && dark(x, y+1)
			switch {
			case top && bot:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bot:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String()
}

type bitBuf []bool

func (b *bitBuf) put(v, n int) {
	for i := n - 1; i >= 0; i-- {
		*b = append(*b, v>>uint(i)&1 == 1)
	}
}

func (b bitBuf) bytes() []byte {
	out := make([]byte, len(b)/8)
	for i, bit := range b {
		if bit {
			out[i/8] |= 0x80 >> uint(i%8)
		}
	}
	return out
}

// ── Reed–Solomon over GF(256), polynomial 0x11D ──

var gfExp [512]byte
var gfLog [256]byte

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = byte(x)
		gfLog[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

// rsEncode returns the n error correction codewords of data.
func rsEncode(data []byte, n int) []byte {
	// Generator (x - α^0)(x - α^1)…(x - α^(n-1)), highest term first.
	gen := []byte{1}
	for i := 0; i < n; i++ {
		next := make([]byte, len(gen)+1)
		for j, c := range gen {
			next[j] ^= c
			next[j+1] ^= gfMul(c, gfExp[i])
		}
		gen = next
	}
	rem := make([]byte, n)
	for _, d := range data {
		f := d ^ rem[0]
		copy(rem, rem[1:])
		rem[n-1] = 0
		for j := 0; j < n; j++ {
			rem[j] ^= gfMul(gen[j+1], f)
		}
	}
	return rem
}

// ── BCH codes of the format and version information ──

func bchRemainder(v, gen, genBits int) int {
	for i := bitLen(v) - genBits; i >= 0; i = bitLen(v) - genBits {
		v ^= gen << uint(i)
	}
	return v
}

func bitLen(v int) int {
	n := 0
	for ; v > 0; v >>= 1 {
		n++
	}
	return n
}

// formatBits is the 15-bit format information for level M and mask.
func formatBits(mask int) int {
	d := 0b00<<3 | mask // level M is 00
	return (d<<10 | bchRemainder(d<<10, 0x537, 11)) ^ 0x5412
}

// versionBits is the 18-bit version information (versions 7 and up).
func versionBits(v int) int {
	return v<<12 | bchRemainder(v<<12, 0x1F25, 13)
}

// ── the module matrix ──

type matrix struct {
	size     int
	version  int
	mods     []bool
	reserved []bool // function patterns: never data, never masked
}

func newMatrix(v int) *matrix {
	n := 17 + 4*v
	m := &matrix{size: n, version: v, mods: make([]bool, n*n), reserved: make([]bool, n*n)}
	for _, o := range [][2]int{{0, 0}, {n - 7, 0}, {0, n - 7}} {
		m.finder(o[0], o[1])
	}
	for i := 0; i < n; i++ {
		if !m.reserved[6*n+i] {
			m.set(i, 6, i%2 == 0)
		}
		if !m.reserved[i*n+6] {
			m.set(6, i, i%2 == 0)
		}
	}
	al := versionsM[v].align
	for _, cy := range al {
		for _, cx := range al {
			if cx == 6 && cy == 6 || cx == 6 && cy == al[len(al)-1] || cx == al[len(al)-1] && cy == 6 {
				continue // a finder's corner
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					d := dx == -2 || dx == 2 || dy == -2 || dy == 2 || dx == 0 && dy == 0
					m.set(cx+dx, cy+dy, d)
				}
			}
		}
	}
	// Format areas (drawn per mask) and the dark module.
	for i := 0; i < 9; i++ {
		m.reserve(i, 8)
		m.reserve(8, i)
	}
	for i := 0; i < 8; i++ {
		m.reserve(n-1-i, 8)
		m.reserve(8, n-1-i)
	}
	m.set(8, n-8, true)
	if v >= 7 {
		bits := versionBits(v)
		for i := 0; i < 18; i++ {
			d := bits>>uint(i)&1 == 1
			a, b := i/3, n-11+i%3
			m.set(a, b, d)
			m.set(b, a, d)
		}
	}
	return m
}

func (m *matrix) set(x, y int, dark bool) {
	m.mods[y*m.size+x] = dark
	m.reserved[y*m.size+x] = true
}

func (m *matrix) reserve(x, y int) { m.reserved[y*m.size+x] = true }

func (m *matrix) finder(ox, oy int) {
	for dy := -1; dy <= 7; dy++ {
		for dx := -1; dx <= 7; dx++ {
			x, y := ox+dx, oy+dy
			if x < 0 || y < 0 || x >= m.size || y >= m.size {
				continue
			}
			inRing := dx >= 0 && dx <= 6 && dy >= 0 && dy <= 6 && (dx == 0 || dx == 6 || dy == 0 || dy == 6)
			inCore := dx >= 2 && dx <= 4 && dy >= 2 && dy <= 4
			m.set(x, y, inRing || inCore)
		}
	}
}

func (m *matrix) clone() *matrix {
	c := *m
	c.mods = append([]bool(nil), m.mods...)
	return &c
}

// placeData lays the codewords out in the standard zigzag, two columns
// at a time from the bottom right, skipping the vertical timing column.
func (m *matrix) placeData(cw []byte, remain int) {
	var bits bitBuf
	for _, b := range cw {
		bits.put(int(b), 8)
	}
	for i := 0; i < remain; i++ {
		bits = append(bits, false)
	}
	i := 0
	n := m.size
	up := true
	for right := n - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for k := 0; k < n; k++ {
			y := k
			if up {
				y = n - 1 - k
			}
			for dx := 0; dx < 2; dx++ {
				x := right - dx
				if m.reserved[y*n+x] {
					continue
				}
				if i < len(bits) {
					m.mods[y*n+x] = bits[i]
				}
				i++
			}
		}
		up = !up
	}
}

func maskBit(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (y/2+x/3)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	default:
		return ((x+y)%2+x*y%3)%2 == 0
	}
}

func (m *matrix) applyMask(mask int) {
	for y := 0; y < m.size; y++ {
		for x := 0; x < m.size; x++ {
			if !m.reserved[y*m.size+x] && maskBit(mask, x, y) {
				m.mods[y*m.size+x] = !m.mods[y*m.size+x]
			}
		}
	}
}

// drawFormat writes the format information twice: around the top-left
// finder, and split between the other two.
func (m *matrix) drawFormat(mask int) {
	bits := formatBits(mask)
	n := m.size
	bit := func(i int) bool { return bits>>uint(i)&1 == 1 }
	for i := 0; i < 15; i++ {
		// Around the top-left finder: bits 0..7 down column 8 (skipping
		// the timing row), 8..14 along row 8 leftwards.
		switch {
		case i < 6:
			m.mods[i*n+8] = bit(i)
		case i < 8:
			m.mods[(i+1)*n+8] = bit(i)
		case i == 8:
			m.mods[8*n+7] = bit(i)
		default:
			m.mods[8*n+14-i] = bit(i)
		}
		// The copy: bits 0..7 along row 8 from the right edge, 8..14 up
		// column 8 from the bottom.
		if i < 8 {
			m.mods[8*n+n-1-i] = bit(i)
		} else {
			m.mods[(n-15+i)*n+8] = bit(i)
		}
	}
	m.mods[(n-8)*n+8] = true
}

// penalty scores a masked symbol by the standard's four rules; the
// lowest score wins.
func (m *matrix) penalty() int {
	n := m.size
	at := func(x, y int) bool { return m.mods[y*n+x] }
	score := 0
	// Rule 1: runs of five or more of one colour, rows and columns.
	for pass := 0; pass < 2; pass++ {
		for a := 0; a < n; a++ {
			run, prev := 0, false
			for b := 0; b < n; b++ {
				c := at(b, a)
				if pass == 1 {
					c = at(a, b)
				}
				if b > 0 && c == prev {
					run++
				} else {
					if run >= 5 {
						score += run - 2
					}
					run, prev = 1, c
				}
			}
			if run >= 5 {
				score += run - 2
			}
		}
	}
	// Rule 2: 2×2 blocks of one colour.
	for y := 0; y < n-1; y++ {
		for x := 0; x < n-1; x++ {
			c := at(x, y)
			if c == at(x+1, y) && c == at(x, y+1) && c == at(x+1, y+1) {
				score += 3
			}
		}
	}
	// Rule 3: finder-like 1:1:3:1:1 patterns with four light modules.
	pat := []bool{true, false, true, true, true, false, true, false, false, false, false}
	for y := 0; y < n; y++ {
		for x := 0; x+11 <= n; x++ {
			fwd, rev, fwdV, revV := true, true, true, true
			for k := 0; k < 11; k++ {
				if at(x+k, y) != pat[k] {
					fwd = false
				}
				if at(x+k, y) != pat[10-k] {
					rev = false
				}
				if at(y, x+k) != pat[k] {
					fwdV = false
				}
				if at(y, x+k) != pat[10-k] {
					revV = false
				}
			}
			for _, hit := range []bool{fwd, rev, fwdV, revV} {
				if hit {
					score += 40
				}
			}
		}
	}
	// Rule 4: balance of dark and light.
	dark := 0
	for _, d := range m.mods {
		if d {
			dark++
		}
	}
	pct := dark * 100 / (n * n)
	dev := pct - 50
	if dev < 0 {
		dev = -dev
	}
	score += dev / 5 * 10
	return score
}
