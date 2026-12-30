package uv

import (
	"bytes"
	"image/color"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

// Replay the output subset used by this target: single-column glyphs,
// SGR, cursor moves and full clears. Leave a spare column to avoid wrapping.
// Reject unexpected controls instead of silently accepting a bad frame.
type fuzzScreen struct {
	*Buffer
	x, y int
	pen  Style
}

func (s *fuzzScreen) replay(t *testing.T, output string) {
	t.Helper()
	p := ansi.GetParser()
	defer ansi.PutParser(p)
	for len(output) > 0 {
		seq, w, n, _ := ansi.DecodeSequence(output, 0, p)
		if n == 0 {
			t.Fatal("decoder made no progress")
		}
		output = output[n:]
		switch {
		case w == 1:
			if s.CellAt(s.x, s.y) == nil {
				t.Fatalf("write outside screen at %d,%d", s.x, s.y)
			}
			s.Lines[s.y][s.x] = Cell{Content: seq, Width: 1, Style: s.pen}
			s.x++
		case seq == "\r":
			s.x = 0
		case seq == "\n":
			s.y++
		case seq == ansi.EraseEntireScreen:
			s.Clear()
		case ansi.HasCsiPrefix(seq):
			a, _ := p.Param(0, 1)
			switch seq[len(seq)-1] {
			case 'm':
				ReadStyle(p.Params(), &s.pen)
			case 'H':
				b, _ := p.Param(1, 1)
				s.x, s.y = b-1, a-1
			case 'A':
				s.y -= a
			case 'B':
				s.y += a
			case 'C':
				s.x += a
			case 'D':
				s.x -= a
			default:
				t.Fatalf("unexpected CSI %q", seq)
			}
		default:
			t.Fatalf("unexpected sequence %q, width %d", seq, w)
		}
	}
}

func (s *fuzzScreen) colorEqual(a, b color.Color) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	paletteEntry := func(c color.Color) (int, bool) {
		switch c := c.(type) {
		case ansi.BasicColor:
			return int(c), true
		case ansi.IndexedColor:
			return int(c), true
		default:
			return 0, false
		}
	}
	ai, aok := paletteEntry(a)
	bi, bok := paletteEntry(b)
	if aok || bok {
		return aok && bok && ai == bi
	}
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}

// Compute the expected frame from scratch, without renderer caches, drift
// shortcuts, or the optimized color comparisons.
func (s *fuzzScreen) check(t *testing.T, buf *RenderBuffer, profile colorprofile.Profile, frame int) {
	t.Helper()
	for y, line := range buf.Lines {
		for x, cell := range line {
			want := ConvertStyle(cell.Style, profile)
			if profile != colorprofile.NoTTY && referencePlaceholder(cell.Content) {
				want.Fg = cell.Style.Fg
				want.UnderlineColor = cell.Style.UnderlineColor
			}
			got := s.Lines[y][x]
			if got.Content != cell.Content || got.Style.Attrs != want.Attrs || got.Style.Underline != want.Underline ||
				!s.colorEqual(got.Style.Fg, want.Fg) ||
				!s.colorEqual(got.Style.Bg, want.Bg) ||
				!s.colorEqual(got.Style.UnderlineColor, want.UnderlineColor) {
				t.Fatalf("frame %d profile %v cell (%d,%d): got %q %#v, want %q %#v", frame, profile, x, y, got.Content, got.Style, cell.Content, want)
			}
		}
	}
}

func FuzzRendererEquivalence(f *testing.F) {
	profiles := []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256, colorprofile.ANSI, colorprofile.Ascii, colorprofile.NoTTY}
	for i := range profiles {
		f.Add(byte(i), []byte{
			0, 0, 0, // touch an unchanged row
			1, 11, 1, // replace the last image cell
			2, 3, 2, // switch to text
			3, 23, 3, // interleave text and placeholders
			4, 0, 4, // replace an entire image row
			5, 0, 5, // force a redraw
		})
	}
	f.Fuzz(func(t *testing.T, mode byte, edits []byte) {
		const cols, rows = 12, 2
		if len(edits) > 3*24 {
			return
		}
		profile := profiles[int(mode)%len(profiles)]
		var out bytes.Buffer
		r := NewTerminalRenderer(&out, nil)
		r.SetFullscreen(true)
		r.SetColorProfile(profile)
		r.SetGraphemeWidth(mode&8 != 0)
		r.Resize(cols+1, rows)
		buf := NewRenderBuffer(cols+1, rows)
		screen := fuzzScreen{Buffer: NewBuffer(cols+1, rows)}
		render := func(frame int) {
			t.Helper()
			r.Render(buf)
			if err := r.Flush(); err != nil {
				t.Fatal(err)
			}
			screen.replay(t, out.String())
			screen.check(t, buf, profile, frame)
			out.Reset()
		}
		// A frame starts as a Kitty grid. Each edit selects an operation,
		// a cell and a color/style. Reuse IDs across text and image cells.
		put := func(x, y int, id byte, text bool) {
			c := Cell{Width: 1, Content: string(kitty.Placeholder) + string(kitty.Diacritic(y)) + string(kitty.Diacritic(x))}
			if text {
				c.Content = string(rune('a' + id%26))
			}
			c.Style.Fg = color.RGBA{R: 18, G: 52, B: id, A: 255}
			if id&1 != 0 {
				c.Style.Bg = color.RGBA{R: id, G: 32, B: 64, A: 255}
			}
			if id&2 != 0 {
				c.Style.UnderlineColor = ansi.RGBColor{R: 1, G: 2, B: id}
			}
			if id&4 != 0 {
				c.Style.Attrs = AttrBold
			}
			buf.SetCell(x, y, &c)
		}
		for y := range rows {
			for x := range cols {
				put(x, y, 0, false)
			}
		}
		render(0)
		for i := 0; i+2 < len(edits); i += 3 {
			op, pos, id := edits[i]%6, int(edits[i+1]), edits[i+2]
			x, y := pos%cols, pos/cols%rows
			switch op {
			case 0:
				buf.TouchLine(0, y, cols)
			case 1, 2:
				put(x, y, id, op == 2)
			case 3:
				for j := 0; j <= x; j++ {
					put(j, y, id, j%2 == 0)
				}
			case 4:
				for j := range cols {
					put(j, y, id, false)
				}
			case 5:
				r.Erase()
			}
			render(i/3 + 1)
		}
	})
}
