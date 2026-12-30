package uv

import (
	"image/color"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

func TestStyleConversionCache(t *testing.T) {
	r := NewTerminalRenderer(io.Discard, nil)
	styles := []Style{
		{},
		{Fg: color.RGBA{R: 18, G: 52, B: 86, A: 255}},
		{Fg: ansi.IndexedColor(1), Bg: ansi.BasicColor(2), Attrs: AttrBold},
		{Fg: ansi.BasicColor(1)},
		{Fg: ansi.IndexedColor(1)},
		{Fg: color.RGBA{R: 128, A: 255}},
		{Fg: ansi.RGBColor{R: 18, G: 52, B: 86}, UnderlineColor: color.RGBA{G: 255, A: 255}},
	}
	for _, p := range []colorprofile.Profile{colorprofile.ANSI256, colorprofile.ANSI, colorprofile.Ascii, colorprofile.TrueColor, colorprofile.NoTTY, colorprofile.ANSI256} {
		r.SetColorProfile(p)
		for _, style := range styles {
			for _, content := range []string{"A", "B", string(kitty.Placeholder), "C"} {
				cell := Cell{Content: content, Width: 1, Style: style}
				want := ConvertStyle(style, p)
				if content == string(kitty.Placeholder) && p != colorprofile.NoTTY {
					want.Fg, want.UnderlineColor = style.Fg, style.UnderlineColor
				}
				got := r.cellStyle(&cell)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("profile=%v content=%q: got %#v, want %#v", p, content, got, want)
				}
			}
		}
	}

	// Mutable pointers and uncomparable color implementations must be converted
	// by snapshotted RGBA value rather than keyed directly in any cache.
	mutable := &color.RGBA{R: 255, A: 255}
	if cacheableColor(mutable) {
		t.Fatal("mutable color accepted as a direct cache key")
	}
	r.SetColorProfile(colorprofile.ANSI256)
	first := r.cellStyle(&Cell{Content: "A", Width: 1, Style: Style{Fg: mutable}})
	if want := ConvertStyle(Style{Fg: *mutable}, colorprofile.ANSI256); !reflect.DeepEqual(first, want) {
		t.Fatalf("got %#v, want %#v", first, want)
	}
	mutable.R, mutable.G = 0, 255
	second := r.cellStyle(&Cell{Content: "A", Width: 1, Style: Style{Fg: mutable}})
	if want := ConvertStyle(Style{Fg: *mutable}, colorprofile.ANSI256); !reflect.DeepEqual(second, want) || reflect.DeepEqual(first, second) {
		t.Fatalf("mutated pointer returned stale style %#v, want %#v", second, want)
	}

	uncomparable := uncomparableTestColor{18, 52, 86, 255}
	for _, p := range []colorprofile.Profile{colorprofile.ANSI256, colorprofile.ANSI} {
		r.SetColorProfile(p)
		got := r.cellStyle(&Cell{Content: "A", Width: 1, Style: Style{Fg: uncomparable}})
		want := ConvertStyle(Style{Fg: color.RGBA{R: 18, G: 52, B: 86, A: 255}}, p)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("profile=%v uncomparable color: got %#v, want %#v", p, got, want)
		}
	}
}

type uncomparableTestColor []byte

func (c uncomparableTestColor) RGBA() (uint32, uint32, uint32, uint32) {
	return color.RGBA{R: c[0], G: c[1], B: c[2], A: c[3]}.RGBA()
}

// Decode leading control strings independently of the renderer's prefix
// checks. Only complete 7-bit APC, DCS, SOS and PM strings without C1
// controls may precede the glyph.
func referencePlaceholder(s string) bool {
	for len(s) > 0 {
		seq, _, n, _ := ansi.DecodeSequence(s, 0, nil)
		if n == 0 || !strings.HasSuffix(seq, "\x1b\\") {
			break
		}
		if seq[0] != 0x1b || !strings.ContainsRune("PX^_", rune(seq[1])) {
			return false
		}
		for _, r := range seq {
			if r >= 0x80 && r <= 0x9f {
				return false
			}
		}
		s = s[n:]
	}
	return strings.HasPrefix(s, string(kitty.Placeholder))
}

func FuzzKittyPlaceholder(f *testing.F) {
	glyph := string(kitty.Placeholder)
	for _, s := range []string{
		"", "A", glyph,
		"\x1b_Ga=q;\x1b\\" + glyph, "\x90qdata\x1b\\" + glyph, "\x1b_x\u009b2J\x1b\\" + glyph,
		"\x1bXx\x1b\\\x1b^y\x1b\\" + glyph, "\x9f" + glyph + "\x1b\\X",
		"\x1b_" + glyph, "\x1b_\x9c" + glyph, "\x1b[31m" + glyph,
	} {
		f.Add(s)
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
	})
}
