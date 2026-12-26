//go:build qrdecode && darwin

package qrcode

// go test -tags qrdecode ./internal/qrcode/ — decodes one code of every
// version with macOS's own QR reader (Vision, through a throwaway Swift
// script), so the encoder is checked by an independent decoder. Needs
// the Swift toolchain that ships with the Xcode command line tools.

import (
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const decodeSwift = `
import Foundation
import Vision
import CoreImage

for path in CommandLine.arguments.dropFirst() {
    let img = CIImage(contentsOf: URL(fileURLWithPath: path))!
    let req = VNDetectBarcodesRequest()
    req.symbologies = [.qr]
    try! VNImageRequestHandler(ciImage: img, options: [:]).perform([req])
    let text = (req.results ?? []).compactMap { $0.payloadStringValue }.first ?? "<none>"
    print(text.data(using: .utf8)!.base64EncodedString())
}
`

func writePNG(t *testing.T, c *Code, path string) {
	const scale, quiet = 6, 4
	n := (c.Size + 2*quiet) * scale
	img := image.NewGray(image.Rect(0, 0, n, n))
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			mx, my := x/scale-quiet, y/scale-quiet
			v := uint8(255)
			if mx >= 0 && my >= 0 && mx < c.Size && my < c.Size && c.Dark(mx, my) {
				v = 0
			}
			img.SetGray(x, y, color.Gray{v})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestDecodeEveryVersionWithVision(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "decode.swift")
	if err := os.WriteFile(script, []byte(decodeSwift), 0o600); err != nil {
		t.Fatal(err)
	}
	caps := []int{14, 26, 42, 62, 84, 106, 122, 152, 180, 213}
	var files, want []string
	for v, n := range caps {
		// A URL-like text filling version v+1 to the last byte, with
		// some non-ASCII to check byte mode carries UTF-8 untouched.
		base := "https://revolutionary-gloves-current-robbie.trycloudflare.com/ü?x=" + strconv.Itoa(v)
		text := (base + strings.Repeat("abcdefghij", 30))[:n]
		for len([]byte(text)) > n {
			text = text[:len(text)-1]
		}
		c, err := Encode(text)
		if err != nil {
			t.Fatal(err)
		}
		if c.Version != v+1 {
			t.Fatalf("text of %d bytes got version %d", len(text), c.Version)
		}
		p := filepath.Join(dir, "v"+strconv.Itoa(v+1)+".png")
		writePNG(t, c, p)
		files, want = append(files, p), append(want, text)
	}
	// Every mask once, on a version-7 code (version information too).
	for mask := 0; mask < 8; mask++ {
		text := "https://mask-" + strconv.Itoa(mask) + "-check.trycloudflare.com/" + strings.Repeat("m", 70)
		c, err := encode(text, mask)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "mask"+strconv.Itoa(mask)+".png")
		writePNG(t, c, p)
		files, want = append(files, p), append(want, text)
	}
	out, err := exec.Command("swift", append([]string{script}, files...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("swift: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(want) {
		t.Fatalf("decoder printed %d lines, want %d:\n%s", len(lines), len(want), out)
	}
	for i, l := range lines {
		got, _ := decodeB64(l)
		if got != want[i] {
			t.Errorf("code %d: decoded %q, want %q", i+1, got, want[i])
		} else {
			t.Logf("code %d (%s): decoded %d bytes correctly", i+1, filepath.Base(files[i]), len(got))
		}
	}
}

func decodeB64(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	return string(b), err
}
