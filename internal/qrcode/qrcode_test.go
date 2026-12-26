package qrcode

import (
	"strings"
	"testing"
)

func TestFormatBits(t *testing.T) {
	// ISO/IEC 18004 table C.1: level M, masks 0 and 5.
	if got := formatBits(0); got != 0b101010000010010 {
		t.Fatalf("format M/0 = %015b", got)
	}
	if got := formatBits(5); got != 0b100000011001110 {
		t.Fatalf("format M/5 = %015b", got)
	}
}

func TestVersionBits(t *testing.T) {
	// Table D.1.
	if got := versionBits(7); got != 0b000111110010010100 {
		t.Fatalf("version 7 = %018b", got)
	}
	if got := versionBits(10); got != 0b001010010011010011 {
		t.Fatalf("version 10 = %018b", got)
	}
}

func TestReedSolomon(t *testing.T) {
	// "HELLO WORLD" as 1-M in alphanumeric mode: the worked example of
	// the standard's annex I (data codewords → 10 error correction ones).
	data := []byte{32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17}
	want := []byte{196, 35, 39, 119, 235, 215, 231, 226, 93, 23}
	got := rsEncode(data, 10)
	if string(got) != string(want) {
		t.Fatalf("ec = %v, want %v", got, want)
	}
}

func TestVersionChoiceAndCapacity(t *testing.T) {
	// Byte-mode capacities at level M, versions 1..10.
	caps := []int{14, 26, 42, 62, 84, 106, 122, 152, 180, 213}
	for v, n := range caps {
		c, err := Encode(strings.Repeat("a", n))
		if err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if c.Version != v+1 || c.Size != 17+4*(v+1) {
			t.Fatalf("%d bytes: version %d size %d, want %d", n, c.Version, c.Size, v+1)
		}
		if v+1 < 10 {
			if c2, _ := Encode(strings.Repeat("a", n+1)); c2.Version != v+2 {
				t.Fatalf("%d bytes: version %d, want %d", n+1, c2.Version, v+2)
			}
		}
	}
	if _, err := Encode(strings.Repeat("a", 214)); err == nil {
		t.Fatal("214 bytes encoded; want an error, never a truncated code")
	}
	if _, err := Encode(""); err == nil {
		t.Fatal("empty text encoded")
	}
}

func TestFixedPatterns(t *testing.T) {
	c, err := Encode("https://printer-cornwall-challenge-vat.trycloudflare.com")
	if err != nil {
		t.Fatal(err)
	}
	// Finder corners: dark 7x7 ring, light ring inside, dark 3x3 core.
	for _, o := range [][2]int{{0, 0}, {c.Size - 7, 0}, {0, c.Size - 7}} {
		for y := 0; y < 7; y++ {
			for x := 0; x < 7; x++ {
				ring := x == 0 || y == 0 || x == 6 || y == 6
				core := x >= 2 && x <= 4 && y >= 2 && y <= 4
				if c.Dark(o[0]+x, o[1]+y) != (ring || core) {
					t.Fatalf("finder at %v wrong at %d,%d", o, x, y)
				}
			}
		}
	}
	// Timing patterns alternate, and the dark module is set.
	for i := 8; i < c.Size-8; i++ {
		if c.Dark(i, 6) != (i%2 == 0) || c.Dark(6, i) != (i%2 == 0) {
			t.Fatalf("timing wrong at %d", i)
		}
	}
	if !c.Dark(8, c.Size-8) {
		t.Fatal("dark module missing")
	}
}

func TestSVG(t *testing.T) {
	c, err := Encode("https://a.trycloudflare.com")
	if err != nil {
		t.Fatal(err)
	}
	svg := c.SVG()
	if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") || !strings.Contains(svg, `fill="#fff"`) {
		t.Fatalf("svg = %.200s", svg)
	}
	if strings.Contains(svg, "trycloudflare") {
		t.Fatal("the svg must not carry the text itself")
	}
}

func TestTerminal(t *testing.T) {
	c, err := Encode("https://a.trycloudflare.com")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(c.Terminal(), "\n"), "\n")
	// Two module rows per line plus a quiet zone of 2 on each side.
	if want := (c.Size + 4 + 1) / 2; len(lines) != want {
		t.Fatalf("%d lines, want %d", len(lines), want)
	}
}
