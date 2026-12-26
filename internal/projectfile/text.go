package projectfile

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What a value of the file may contain is an allow rule, not a block
// list: the ordinary space, ASCII graphic characters, and visible
// graphic characters of other scripts (letters, marks, numbers,
// punctuation, symbols). Everything else is refused, because text that
// looks like one thing and runs as another is how a repository smuggles
// a command past the person who approves it:
//
//	echo ok<NBSP>#; rm -rf ~     reads as a comment, runs rm in sh
//
// Refused: every space but U+0020 (no-break, em, ideographic ...), control
// characters, line and paragraph separators, format characters (bidi
// controls, zero-width characters, the BOM, tag characters), the other
// default-ignorable characters (Hangul fillers, the combining grapheme
// joiner, variation selectors, Khmer and Mongolian invisibles), the blank
// braille pattern, unassigned code points, private use and
// noncharacters. Emoji without joiners, accented text and scripts such as
// Arabic pass.

type refusal int

const (
	allowed refusal = iota
	refusedControl
	refusedSpace
	refusedInvisible
	refusedOther
)

// invisibleRanges are default-ignorable code points and look-alikes that
// are not in the Cf category (Cf is refused as a whole).
var invisibleRanges = [...][2]rune{
	{0x00AD, 0x00AD}, {0x034F, 0x034F}, {0x061C, 0x061C}, {0x115F, 0x1160},
	{0x17B4, 0x17B5}, {0x180B, 0x180F}, {0x200B, 0x200F}, {0x202A, 0x202E},
	{0x2060, 0x206F}, {0x2800, 0x2800}, {0x3164, 0x3164}, {0xFE00, 0xFE0F},
	{0xFEFF, 0xFEFF}, {0xFFA0, 0xFFA0}, {0xFFF0, 0xFFF8}, {0x1BCA0, 0x1BCA3},
	{0x1D173, 0x1D17A}, {0xE0000, 0xE0FFF},
}

func classify(r rune) refusal {
	switch {
	case r == ' ':
		return allowed
	case r < 0x20 || r == 0x7F || (r >= 0x80 && r <= 0x9F) || r == 0x2028 || r == 0x2029:
		return refusedControl
	case r < 0x7F:
		return allowed
	case unicode.Is(unicode.Zs, r):
		return refusedSpace
	}
	for _, rg := range invisibleRanges {
		if r >= rg[0] && r <= rg[1] {
			return refusedInvisible
		}
	}
	switch {
	case unicode.Is(unicode.Cf, r):
		return refusedInvisible
	case !unicode.IsGraphic(r):
		return refusedOther // unassigned, private use, surrogate, noncharacter
	}
	return allowed
}

// badText describes the first character of s that must not appear in the
// file, or returns "" when s is fine. With command set, a line feed gets
// its own message.
func badText(s string, command bool) string {
	for i, r := range s {
		if r == utf8.RuneError {
			if _, size := utf8.DecodeRuneInString(s[i:]); size == 1 {
				return "is not valid UTF-8"
			}
		}
		if r == '\n' && command {
			return fmt.Sprintf("must be one line (it has a line break at position %d); write each command as its own list entry", pos(s, i))
		}
		switch classify(r) {
		case refusedControl:
			return fmt.Sprintf("contains the control character %s at position %d; control characters can hide text in a terminal", runeName(r), pos(s, i))
		case refusedSpace:
			return fmt.Sprintf("contains the special space %s at position %d; only the ordinary space is allowed, because look-alike spaces make text read differently from what runs", runeName(r), pos(s, i))
		case refusedInvisible:
			return fmt.Sprintf("contains the invisible character %s at position %d; invisible characters make text read differently from what runs", runeName(r), pos(s, i))
		case refusedOther:
			return fmt.Sprintf("contains the unsupported character %s at position %d (unassigned or private use); use plain visible text", runeName(r), pos(s, i))
		}
	}
	return ""
}

func pos(s string, byteIdx int) int { return utf8.RuneCountInString(s[:byteIdx]) + 1 }

var runeNames = map[rune]string{
	0x00: "NUL", 0x07: "bell", 0x08: "backspace", 0x09: "tab", 0x0A: "line feed", 0x0D: "carriage return", 0x1B: "escape",
	0x7F: "delete", 0x85: "next line", 0xA0: "no-break space", 0xAD: "soft hyphen", 0x034F: "combining grapheme joiner",
	0x061C: "arabic letter mark", 0x115F: "hangul choseong filler", 0x1160: "hangul jungseong filler",
	0x17B4: "khmer inherent vowel", 0x180B: "mongolian free variation selector", 0x2002: "en space", 0x2003: "em space",
	0x2009: "thin space", 0x200B: "zero-width space", 0x200C: "zero-width non-joiner", 0x200D: "zero-width joiner",
	0x200E: "left-to-right mark", 0x200F: "right-to-left mark", 0x2028: "line separator", 0x2029: "paragraph separator",
	0x202A: "left-to-right embedding", 0x202B: "right-to-left embedding", 0x202C: "pop directional formatting",
	0x202D: "left-to-right override", 0x202E: "right-to-left override", 0x202F: "narrow no-break space",
	0x2060: "word joiner", 0x2066: "left-to-right isolate", 0x2067: "right-to-left isolate", 0x2068: "first strong isolate",
	0x2069: "pop directional isolate", 0x2800: "braille blank", 0x3000: "ideographic space", 0x3164: "hangul filler",
	0xFE0F: "variation selector 16", 0xFEFF: "byte order mark", 0xFFA0: "halfwidth hangul filler",
}

func runeName(r rune) string {
	if n, ok := runeNames[r]; ok {
		return fmt.Sprintf("U+%04X (%s)", r, n)
	}
	switch {
	case r >= 0xE0100 && r <= 0xE01EF, r >= 0xFE00 && r <= 0xFE0F:
		return fmt.Sprintf("U+%04X (variation selector)", r)
	case r >= 0xE0000 && r <= 0xE007F:
		return fmt.Sprintf("U+%04X (tag character)", r)
	case r >= 0xE000 && r <= 0xF8FF, r >= 0xF0000:
		return fmt.Sprintf("U+%04X (private use)", r)
	}
	return fmt.Sprintf("U+%04X", r)
}

func orList(a []string) string {
	if len(a) == 1 {
		return a[0]
	}
	return strings.Join(a[:len(a)-1], ", ") + " or " + a[len(a)-1]
}

// show quotes text taken from the file for a message: cut short, and
// every character the file may not contain is written as an escape, so a
// message can be printed as is.
func show(s string) string {
	const max = 60
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max]) + "..."
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case classify(r) == allowed:
			b.WriteRune(r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
		i += size
	}
	b.WriteByte('"')
	return b.String()
}

// clean makes a library message safe to print: anything the file may not
// contain becomes "?".
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == utf8.RuneError || classify(r) != allowed {
			return '?'
		}
		return r
	}, s)
}

// WorkerName turns any text (a command, a label from another tool) into a
// worker name the file accepts: refused characters become spaces, runs of
// spaces collapse, the result is cut to the name limit, and a name that
// is already in taken (compared without regard to case) gets " 2", " 3"
// ... added. An empty result becomes "worker".
func WorkerName(s string, taken []string) string {
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || classify(r) != allowed {
			r = ' '
		}
		b.WriteRune(r)
	}
	name := cut(strings.Join(strings.Fields(b.String()), " "), maxNameLen)
	if name == "" {
		name = "worker"
	}
	used := map[string]bool{}
	for _, t := range taken {
		used[strings.ToLower(strings.TrimSpace(t))] = true
	}
	if !used[strings.ToLower(name)] {
		return name
	}
	for i := 2; ; i++ {
		suffix := " " + strconv.Itoa(i)
		cand := cut(name, maxNameLen-len(suffix)) + suffix
		if !used[strings.ToLower(cand)] {
			return cand
		}
	}
}

// cut shortens s to at most n characters and drops trailing spaces.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}
	return strings.TrimRight(s, " ")
}

// Escape writes every character a project file may not contain (controls,
// bidi and other invisible characters, look-alike spaces) as \uXXXX, and
// leaves the rest as it is, uncut: for showing text from other project
// files (package.json scripts) next to the file's own commands.
func Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02X`, s[i])
		case classify(r) == allowed:
			b.WriteRune(r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			fmt.Fprintf(&b, `\U%08X`, r)
		}
		i += size
	}
	return b.String()
}
