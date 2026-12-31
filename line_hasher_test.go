package uv

import (
	"bytes"
	"fmt"
	"image/color"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

func TestLineHasher(t *testing.T) {
	lineFrom := func(s string) Line {
		l := NewLine(len(s))
		for i := range len(s) {
			l[i] = Cell{Content: s[i : i+1], Width: 1}
		}
		return l
	}

	var h lineHasher
	a1 := lineFrom("alpha bravo")
	a2 := lineFrom("alpha bravo")
	b := lineFrom("alpha charlie")

	if got1, got2 := hash(&h, a1), hash(&h, a2); got1 != got2 {
		t.Fatalf("equal lines hashed differently: %x != %x", got1, got2)
	}
	if gotA, gotB := hash(&h, a1), hash(&h, b); gotA == gotB {
		t.Fatalf("different lines produced the same hash: %x", gotA)
	}

	// Reset must discard any text written earlier.
	h.Reset()
	_, _ = h.WriteString("fresh line")
	want := h.Sum64()
	h.Reset()
	_, _ = h.WriteString("stale prefix ")
	h.Reset()
	_, _ = h.WriteString("fresh line")
	if got := h.Sum64(); got != want {
		t.Fatalf("Reset left earlier state behind: got %x, want %x", got, want)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		_ = hash(&h, a1)
	}); allocs != 0 {
		t.Fatalf("lineHasher allocated %g times, want 0", allocs)
	}
}

// scrollTestScreen replays the VT subset emitted by TerminalRenderer with
// hard-scroll optimization enabled, including DECSTBM margins, SU/SD, IL/DL,
// RI, ICH/DCH, EL/ED, and SGR styles.
type scrollTestScreen struct {
	*Buffer
	x, y       int
	top, bot   int
	autoWrap   bool
	pendingEOL bool
	pen        Style
}

func newScrollTestScreen(w, h int) *scrollTestScreen {
	return &scrollTestScreen{
		Buffer:   NewBuffer(w, h),
		top:      0,
		bot:      h - 1,
		autoWrap: true,
	}
}

func (s *scrollTestScreen) blankCell() Cell {
	c := EmptyCell
	c.Style = s.pen
	return c
}

func (s *scrollTestScreen) scrollRegionUp(top, bot, n int) {
	if top < 0 || bot >= s.Height() || top > bot || n <= 0 {
		return
	}
	n = min(n, bot-top+1)
	blank := s.blankCell()
	for y := top; y <= bot-n; y++ {
		copy(s.Lines[y], s.Lines[y+n])
	}
	for y := bot - n + 1; y <= bot; y++ {
		for x := range s.Lines[y] {
			s.Lines[y][x] = blank
		}
	}
}

func (s *scrollTestScreen) scrollRegionDown(top, bot, n int) {
	if top < 0 || bot >= s.Height() || top > bot || n <= 0 {
		return
	}
	n = min(n, bot-top+1)
	blank := s.blankCell()
	for y := bot; y >= top+n; y-- {
		copy(s.Lines[y], s.Lines[y-n])
	}
	for y := top; y < top+n; y++ {
		for x := range s.Lines[y] {
			s.Lines[y][x] = blank
		}
	}
}

func (s *scrollTestScreen) replay(t *testing.T, output string) {
	t.Helper()
	p := ansi.GetParser()
	defer ansi.PutParser(p)

	w, h := s.Width(), s.Height()
	for len(output) > 0 {
		seq, cw, n, _ := ansi.DecodeSequence(output, 0, p)
		if n == 0 {
			t.Fatal("decoder made no progress")
		}
		output = output[n:]

		switch {
		case cw > 0:
			if s.pendingEOL && s.autoWrap {
				s.x = 0
				if s.y == s.bot {
					s.scrollRegionUp(s.top, s.bot, 1)
				} else if s.y+1 < h {
					s.y++
				}
			}
			s.pendingEOL = false
			c := Cell{Content: seq, Width: cw, Style: s.pen}
			s.SetCell(s.x, s.y, &c)
			if s.x+cw >= w {
				s.x = w - 1
				s.pendingEOL = s.autoWrap
			} else {
				s.x += cw
			}
		case seq == "\r":
			s.x = 0
			s.pendingEOL = false
		case seq == "\n":
			s.pendingEOL = false
			if s.y == s.bot {
				s.scrollRegionUp(s.top, s.bot, 1)
			} else if s.y+1 < h {
				s.y++
			}
		case seq == "\b":
			s.pendingEOL = false
			if s.x > 0 {
				s.x--
			}
		case seq == "\t":
			s.pendingEOL = false
			next := ((s.x / 8) + 1) * 8
			s.x = min(next, w-1)
		case seq == ansi.ReverseIndex:
			s.pendingEOL = false
			if s.y == s.top {
				s.scrollRegionDown(s.top, s.bot, 1)
			} else if s.y > 0 {
				s.y--
			}
		case seq == ansi.SetModeAutoWrap:
			s.autoWrap = true
		case seq == ansi.ResetModeAutoWrap:
			s.autoWrap = false
			s.pendingEOL = false
		case seq == ansi.EraseEntireScreen:
			blank := s.blankCell()
			s.Fill(&blank)
		case seq == ansi.EraseScreenBelow:
			blank := s.blankCell()
			for x := s.x; x < w; x++ {
				s.Lines[s.y][x] = blank
			}
			for y := s.y + 1; y < h; y++ {
				for x := 0; x < w; x++ {
					s.Lines[y][x] = blank
				}
			}
		case seq == ansi.EraseLineRight:
			blank := s.blankCell()
			for x := s.x; x < w; x++ {
				s.Lines[s.y][x] = blank
			}
		case seq == ansi.EraseLineLeft:
			blank := s.blankCell()
			for x := 0; x <= min(s.x, w-1); x++ {
				s.Lines[s.y][x] = blank
			}
		case ansi.HasCsiPrefix(seq):
			a, _ := p.Param(0, 1)
			switch seq[len(seq)-1] {
			case 'm':
				ReadStyle(p.Params(), &s.pen)
			case 'H', 'f':
				b, _ := p.Param(1, 1)
				s.y = min(max(a-1, 0), h-1)
				s.x = min(max(b-1, 0), w-1)
				s.pendingEOL = false
			case 'G', '`':
				s.x = min(max(a-1, 0), w-1)
				s.pendingEOL = false
			case 'd':
				s.y = min(max(a-1, 0), h-1)
				s.pendingEOL = false
			case 'A':
				s.y = max(s.y-a, 0)
				s.pendingEOL = false
			case 'B':
				s.y = min(s.y+a, h-1)
				s.pendingEOL = false
			case 'C':
				s.x = min(s.x+a, w-1)
				s.pendingEOL = false
			case 'D':
				s.x = max(s.x-a, 0)
				s.pendingEOL = false
			case 'r':
				top, _ := p.Param(0, 1)
				bot, _ := p.Param(1, h)
				s.top = max(top-1, 0)
				s.bot = min(bot-1, h-1)
				s.x, s.y = 0, 0
				s.pendingEOL = false
			case 'S':
				s.scrollRegionUp(s.top, s.bot, a)
			case 'T':
				s.scrollRegionDown(s.top, s.bot, a)
			case 'L':
				if s.y >= s.top && s.y <= s.bot {
					s.scrollRegionDown(s.y, s.bot, a)
				}
			case 'M':
				if s.y >= s.top && s.y <= s.bot {
					s.scrollRegionUp(s.y, s.bot, a)
				}
			case '@':
				blank := s.blankCell()
				s.InsertCellArea(s.x, s.y, a, &blank, Rect(0, s.y, w, 1))
			case 'P':
				blank := s.blankCell()
				s.DeleteCellArea(s.x, s.y, a, &blank, Rect(0, s.y, w, 1))
			default:
				t.Fatalf("unexpected CSI %q", seq)
			}
		default:
			t.Fatalf("unexpected sequence %q", seq)
		}
	}
}

func (s *scrollTestScreen) assertMatches(t *testing.T, label, emitted string, want *RenderBuffer) {
	t.Helper()
	for y := range want.Height() {
		for x := range want.Width() {
			gotCell := s.CellAt(x, y)
			wantCell := want.CellAt(x, y)
			if !cellEqual(gotCell, wantCell) {
				t.Fatalf("%s: cell (%d,%d) = %#v, want %#v\nemitted=%q", label, x, y, gotCell, wantCell, emitted)
			}
		}
	}
}

func hasHardwareScroll(out string) bool {
	return strings.Contains(out, "\x1b[") && (strings.Contains(out, "r") ||
		strings.Contains(out, "S") || strings.Contains(out, "T") ||
		strings.Contains(out, "L") || strings.Contains(out, "M")) ||
		strings.Contains(out, ansi.ReverseIndex)
}

func TestRendererScrollHashCollision(t *testing.T) {
	const width, height = 24, 12
	var out bytes.Buffer
	r := NewTerminalRenderer(&out, []string{"TERM=xterm-256color"})
	r.SetColorProfile(colorprofile.TrueColor)
	r.SetFullscreen(true)
	r.SetScrollOptim(true)
	r.Resize(width, height)

	vt := newScrollTestScreen(width, height)
	buf := NewScreenBuffer(width, height)

	writeRows := func(rows []string, style Style) {
		buf.Clear()
		for y, row := range rows {
			NewStyledString(style.String()+row+ansi.ResetStyle).Draw(&buf, Rect(0, y, width, 1))
		}
	}
	flushAndCheck := func(label string) string {
		t.Helper()
		r.Render(buf.RenderBuffer)
		if err := r.Flush(); err != nil {
			t.Fatal(err)
		}
		emitted := out.String()
		out.Reset()
		vt.replay(t, emitted)
		vt.assertMatches(t, label, emitted, buf.RenderBuffer)
		return emitted
	}

	// Frame 0: populate 12 distinct rows.
	initial := make([]string, height)
	for y := range height {
		initial[y] = fmt.Sprintf("OLD-LINE-%02d-xxxx", y)
	}
	writeRows(initial, Style{Fg: color.RGBA{R: 200, G: 80, B: 40, A: 255}})
	flushAndCheck("initial")

	// Case 1: Force a spurious sub-region scroll-up collision between completely
	// different rows (old rows 4..7 collide with new rows 1..4), leaving row 5
	// untouched so only scroll damage triggers its repair.
	for y := 1; y <= 4; y++ {
		text := fmt.Sprintf("COLLIDE-UP-%02d-zz", y)
		for x := range width {
			ch := " "
			if x < len(text) {
				ch = text[x : x+1]
			}
			// Mutate Lines directly without touching so updateHashmap keeps our
			// injected colliding hashes instead of rehashing.
			buf.Lines[y][x] = Cell{Content: ch, Width: 1, Style: Style{Fg: color.RGBA{R: 40, G: 180, B: 220, A: 255}}}
		}
	}
	// Clear Touched pointers on rows 0..height-2 so updateHashmap preserves our
	// injected colliding hashes instead of rehashing those rows; only scrolln's
	// s.damage(top, bot-top+1) will mark them for paintLine repair.
	for i := range height - 1 {
		buf.Touched[i] = nil
	}
	NewStyledString("footer-up").Draw(&buf, Rect(0, height-1, width, 1))
	for i := range height {
		r.oldhash[i] = uint64(0x1000 + i)
		r.newhash[i] = uint64(0x2000 + i)
	}
	for k := range 4 {
		r.oldhash[4+k] = uint64(0xdead0000 + k)
		r.newhash[1+k] = uint64(0xdead0000 + k)
	}
	if emitted := flushAndCheck("spurious scroll-up collision"); !hasHardwareScroll(emitted) {
		t.Fatalf("expected forced hash collision to trigger hardware scroll, got %q", emitted)
	}

	// Case 2: Force a spurious scroll-down collision (old rows 1..4 collide with
	// completely different new rows 5..8).
	for y := 5; y <= 8; y++ {
		text := fmt.Sprintf("COLLIDE-DN-%02d-qq", y)
		for x := range width {
			ch := " "
			if x < len(text) {
				ch = text[x : x+1]
			}
			buf.Lines[y][x] = Cell{Content: ch, Width: 1, Style: Style{Bg: color.RGBA{R: 30, G: 60, B: 90, A: 255}}}
		}
	}
	for i := range height - 1 {
		buf.Touched[i] = nil
	}
	NewStyledString("footer-dn").Draw(&buf, Rect(0, height-1, width, 1))
	for i := range height {
		r.oldhash[i] = uint64(0x3000 + i)
		r.newhash[i] = uint64(0x4000 + i)
	}
	for k := range 4 {
		r.oldhash[1+k] = uint64(0xbeef0000 + k)
		r.newhash[5+k] = uint64(0xbeef0000 + k)
	}
	if emitted := flushAndCheck("spurious scroll-down collision"); !hasHardwareScroll(emitted) {
		t.Fatalf("expected forced hash collision to trigger hardware scroll-down, got %q", emitted)
	}

	// Case 3: Multi-way and zero-hash collisions, followed by an ordinary frame
	// to verify scrollOldhash bookkeeping left no stale corruption behind.
	NewStyledString("row-zero-check").Draw(&buf, Rect(0, 0, width, 1))
	for i := 1; i < height; i++ {
		buf.Touched[i] = nil
	}
	for i := range height {
		r.oldhash[i] = 0
		r.newhash[i] = 0
	}
	r.oldhash[2], r.oldhash[3], r.newhash[6], r.newhash[7] = 0x7777, 0x7777, 0x7777, 0x7777
	flushAndCheck("zero and duplicate hash collision")

	// Case 4: Natural black-box collision through normal touched rendering —
	// hash() hashes only cell Content, so shifting identical text with changed
	// styles triggers a real hardware scroll and must still repaint every style.
	nextRows := make([]string, height)
	for y := range height {
		nextRows[y] = fmt.Sprintf("SAME-TEXT-%02d", y)
	}
	writeRows(nextRows, Style{Fg: color.RGBA{R: 255, G: 0, B: 0, A: 255}})
	flushAndCheck("before style-collision scroll")

	shifted := make([]string, height)
	for y := range height - 2 {
		shifted[y] = nextRows[y+2]
	}
	shifted[height-2] = "NEW-TAIL-A"
	shifted[height-1] = "NEW-TAIL-B"
	writeRows(shifted, Style{Fg: color.RGBA{R: 0, G: 255, B: 128, A: 255}, Attrs: AttrBold})
	if emitted := flushAndCheck("natural style-collision scroll"); !hasHardwareScroll(emitted) {
		t.Fatalf("expected style-colliding text shift to trigger hardware scroll, got %q", emitted)
	}
}
