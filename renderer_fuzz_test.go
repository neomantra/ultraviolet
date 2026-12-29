package uv

import (
	"image/color"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

// Decode leading control strings independently of the renderer's prefix
// checks. Only complete APC, DCS, SOS and PM strings may precede the glyph.
func referencePlaceholder(s string) bool {
	for len(s) > 0 {
		seq, _, n, _ := ansi.DecodeSequence(s, 0, nil)
		if n == 0 || !strings.HasSuffix(seq, "\x1b\\") {
			break
		}
		// A C1 control character, on its own or in a sequence, is never passed
		// through, so neither is a sequence that one introduces.
		c1 := func(r rune) bool { return r >= 0x80 && r <= 0x9f }
		if seq[0] != 0x1b || !strings.ContainsRune("PX^_", rune(seq[1])) || strings.ContainsFunc(seq, c1) {
			return false
		}
		s = s[n:]
	}
	return strings.HasPrefix(s, string(kitty.Placeholder))
}

func FuzzKittyPlaceholder(f *testing.F) {
	glyph := string(kitty.Placeholder)
	marks := string(kitty.Diacritic(0))
	for _, s := range []string{
		"", "A", glyph, glyph + strings.Repeat(marks, 3), glyph + strings.Repeat(marks, 4),
		glyph + "\xff", glyph + "\u200d👩", glyph + string(kitty.Diacritic(255)),
		"\x1b_Ga=q;\x1b\\" + glyph, "\x90qdata\x1b\\" + glyph,
		"\x1bXx\x1b\\\x1b^y\x1b\\" + glyph, "\x9f" + glyph + "\x1b\\X",
		"\x1b_" + glyph, "\x1b_\x9c" + glyph, "\x1b[31m" + glyph,
		"\x1b_a\u009cb\x1b\\" + glyph,
	} {
		f.Add(s)
	}
	alphabet := map[rune]bool{kitty.Diacritic(0): true}
	for i := 1; kitty.Diacritic(i) != kitty.Diacritic(0); i++ {
		alphabet[kitty.Diacritic(i)] = true
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 4096 {
			return
		}
		// Append a known glyph so prefix mutations still reach the positive case.
		for _, content := range []string{s, s + glyph} {
			if got, want := isKittyPlaceholder(content), referencePlaceholder(content); got != want {
				t.Fatalf("protocol color detection for %q = %v, want %v", content, got, want)
			}
		}
		// Also exercise arbitrary suffixes when mutation destroys the four-byte glyph.
		for _, content := range []string{s, glyph + s} {
			suffix, ok := strings.CutPrefix(content, glyph)
			marks := []rune(suffix)
			want := ok && len(marks) <= 3
			for _, r := range marks {
				want = want && alphabet[r]
			}
			if got := standardKittyPlaceholder(content); got != want {
				t.Fatalf("standard placeholder %q = %v, want %v", content, got, want)
			}
			if want && ansi.WcWidth.StringWidth(content) != ansi.StringWidth(content) {
				t.Fatalf("width disagreement on fast path for %q", content)
			}
		}
	})
}

// A slice-backed color catches accidental interface equality on uncomparable values.
type fuzzColorBytes []byte

func (c fuzzColorBytes) RGBA() (uint32, uint32, uint32, uint32) {
	return color.RGBA{R: c[0], G: c[1], B: c[2], A: c[3]}.RGBA()
}

func fuzzColor(kind byte, v uint32) color.Color {
	c := color.RGBA{R: byte(v >> 24), G: byte(v >> 16), B: byte(v >> 8), A: byte(v)}
	switch kind % 9 {
	case 0:
		return nil
	case 1:
		return c
	case 2:
		return &c
	case 3:
		return color.NRGBA(c)
	case 4:
		return color.RGBA64{R: uint16(v >> 16), G: uint16(v), B: uint16(v >> 8), A: 0xffff}
	case 5:
		return ansi.IndexedColor(c.R)
	case 6:
		return ansi.BasicColor(c.R % 16)
	case 7:
		return ansi.RGBColor{R: c.R, G: c.G, B: c.B}
	default:
		return fuzzColorBytes{c.R, c.G, c.B, c.A}
	}
}

func referenceColorEqual(a, b color.Color) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	// A theme can give a palette entry any color, so an entry is only itself,
	// whichever of the two types names it.
	entry := func(c color.Color) (byte, bool) {
		switch c := c.(type) {
		case ansi.BasicColor:
			return byte(c), true
		case ansi.IndexedColor:
			return byte(c), true
		}
		return 0, false
	}
	ae, aok := entry(a)
	be, bok := entry(b)
	if aok || bok {
		return aok && bok && ae == be
	}
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}

func FuzzColorEqual(f *testing.F) {
	for i := byte(0); i < 9; i++ {
		f.Add(i, byte(1), uint32(0x10203080), uint32(0x10203080))
	}
	f.Add(byte(1), byte(1), uint32(0), uint32(1))
	f.Add(byte(8), byte(8), uint32(0), uint32(0))
	f.Add(byte(6), byte(14), uint32(0x10203080), uint32(0x10203080)) // both black, until a theme says otherwise
	f.Fuzz(func(t *testing.T, ka, kb byte, va, vb uint32) {
		a, b := fuzzColor(ka, va), fuzzColor(kb, vb)
		want := referenceColorEqual(a, b)
		if colorEqual(a, b) != want || colorEqual(b, a) != want || !colorEqual(a, a) {
			t.Fatalf("unexpected equality for %#v and %#v, want %v", a, b, want)
		}
	})
}
