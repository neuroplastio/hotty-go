package hottytea

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"neuroplast.io/hotty-go"
	"neuroplast.io/hotty-go/hottytest"
)

// native is a Session that has found a hotty terminal.
// native is a Session with a 0.10 host, which paces nothing: what it
// writes is what was sent.
func native() *Session {
	h := New()
	h.Mode, h.Caps = Native, hotty.Caps{V: "0.10"}
	h.answered()
	return h
}

// native11 is a Session with a 0.11 host, whose commands carry ack.
func native11() *Session {
	h := New()
	h.Mode, h.Caps = Native, hotty.Caps{V: "0.11"}
	h.answered()
	return h
}

func flushed(h *Session) string {
	s := strings.Join(h.out, "")
	h.out = h.out[:0]
	h.queued = 0
	return s
}

func TestLayoutSendsOnlyWhatChanged(t *testing.T) {
	h := native()
	docs := 0
	want := []Surface{{Name: "x", Rect: Rect{1, 2, 10, 3}, Doc: func() string { docs++; return "<p>x</p>" }}}
	h.Layout(want)
	if out := flushed(h); !strings.Contains(out, "a=doc:s=x") || !strings.Contains(out, "a=place:s=x") {
		t.Fatalf("first layout sent %q", out)
	}
	h.Layout(want)
	if out := flushed(h); out != "" {
		t.Fatalf("an unchanged layout sent %q", out)
	}
	want[0].Rect.Y = 4
	h.Layout(want)
	if out := flushed(h); strings.Contains(out, "a=doc") || !strings.Contains(out, "\x1b[5;2H") {
		t.Fatalf("a move sent %q", out)
	}
	// A change of Z alone places it again, with the z.
	want[0].Z = 1
	h.Layout(want)
	if out := flushed(h); strings.Contains(out, "a=doc") || !strings.Contains(out, ":z=1:") {
		t.Fatalf("a change of Z sent %q", out)
	}
	h.Layout(nil)
	if out := flushed(h); !strings.Contains(out, "a=del:s=x") {
		t.Fatalf("removing sent %q", out)
	}
	if docs != 1 {
		t.Fatalf("the document was built %d times", docs)
	}
}

func TestErasedScreenPlacesEverySurfaceAgain(t *testing.T) {
	h := native()
	want := []Surface{{Name: "x", Rect: Rect{0, 1, 10, 3}, Doc: func() string { return "<p>x</p>" }}}
	h.Layout(want)
	flushed(h)
	// The host keeps its documents through an erase: nothing was lost.
	if msg, _ := h.Update(erasedMsg{}); msg != (RelayoutMsg{}) {
		t.Fatalf("erasedMsg gave %#v", msg)
	}
	h.Layout(want)
	if out := flushed(h); strings.Contains(out, "a=doc") || !strings.Contains(out, "a=place:s=x") {
		t.Fatalf("after an erase: %q", out)
	}
}

func TestAScrollingSurfaceAsksTheHostWithItsDocument(t *testing.T) {
	h := native()
	docs := 0
	want := []Surface{{Name: "x", Rect: Rect{0, 1, 40, 10}, Scroll: hotty.ScrollVertical,
		Doc: func() string { docs++; return "<p>x</p>" }}}
	h.Layout(want)
	if out := flushed(h); !strings.Contains(out, "a=doc:s=x:scroll=1;") || !strings.Contains(out, "a=place:s=x") {
		t.Fatalf("first layout sent %q", out)
	}
	h.Layout(want)
	if out := flushed(h); out != "" {
		t.Fatalf("an unchanged layout sent %q", out)
	}
	// The axes are the document's: another value sends it again, and only
	// it. The host keeps the placement through a replaced document
	// (SPEC §5.1).
	want[0].Scroll = 0
	h.Layout(want)
	if out := flushed(h); !strings.Contains(out, "a=doc:s=x;") || strings.Contains(out, "scroll=") || strings.Contains(out, "a=place") {
		t.Fatalf("dropping Scroll sent %q", out)
	}
	if h.Count.Docs != 2 || h.Count.Places != 1 {
		t.Fatalf("sent %d documents and %d placements", h.Count.Docs, h.Count.Places)
	}
	h.Layout(want)
	if out := flushed(h); out != "" {
		t.Fatalf("the surface was not left placed: %q", out)
	}
	if docs != 2 {
		t.Fatalf("the document was built %d times", docs)
	}
}

func TestAMissingDocumentIsSentAgain(t *testing.T) {
	h := native()
	want := []Surface{{Name: "x", Rect: Rect{0, 1, 10, 3}, Doc: func() string { return "<p>x</p>" }}}
	h.Layout(want)
	flushed(h)
	if msg, _ := h.Update(gone("x")); msg != (RelayoutMsg{Lost: true}) {
		t.Fatalf("ENOENT on place gave %#v", msg)
	}
	h.Layout(want)
	if out := flushed(h); !strings.Contains(out, "a=doc:s=x") || !strings.Contains(out, "a=place:s=x") {
		t.Fatalf("after ENOENT: %q", out)
	}
}

// gone is the host's ENOENT for a placement of a surface it does not have.
func gone(name string) uv.UnknownOscEvent {
	return uv.UnknownOscEvent(hotty.Encode(hotty.Control{{K: "a", V: "err"}, {K: "s", V: name}, {K: "re", V: "place"}},
		hottytest.Body(`{"code":"ENOENT","detail":"no surface `+name+`"}`)))
}

// marked is the host's answer to the document that marks a loss.
func marked(h *Session) uv.UnknownOscEvent {
	return uv.UnknownOscEvent(hotty.Encode(hotty.Control{{K: "a", V: "ok"}, {K: "n", V: strconv.Itoa(h.markN)},
		{K: "s", V: h.markDoc}, {K: "re", V: "doc"}}, nil))
}

// A host that loses its documents loses them all at once, and the program
// sends its resources again once: the first ENOENT reports the loss, and
// every document goes again, the first numbered. An ENOENT read before
// that one's answer is for a placement sent before it: the same loss's.
func TestALossIsReportedOnce(t *testing.T) {
	h := native()
	var want []Surface
	for _, name := range []string{"a", "b", "c"} {
		want = append(want, Surface{Name: name, Rect: Rect{0, len(want) * 3, 10, 3}, Doc: func() string { return "<p>" + name + "</p>" }})
	}
	h.Layout(want)
	flushed(h)
	if msg, _ := h.Update(gone("a")); msg != (RelayoutMsg{Lost: true}) {
		t.Fatalf("the first ENOENT gave %#v", msg)
	}
	if msg, _ := h.Update(gone("b")); msg != nil {
		t.Errorf("b's ENOENT before the documents went gave %#v", msg)
	}
	h.Layout(want)
	out := flushed(h)
	for _, name := range []string{"a", "b", "c"} {
		if !strings.Contains(out, "a=doc:s="+name) {
			t.Fatalf("%s not sent again: %q", name, out)
		}
	}
	if n := strings.Count(out, ":n="); n != 1 || !strings.Contains(out, "a=doc:s=a:n=") {
		t.Fatalf("%d documents numbered: %q", n, out)
	}
	if msg, _ := h.Update(gone("c")); msg != nil {
		t.Errorf("c's ENOENT before the mark's answer gave %#v", msg)
	}
	if msg, _ := h.Update(marked(h)); msg != nil {
		t.Errorf("the mark's answer gave %#v", msg)
	}
	// The placements after the erase went after the mark: a loss of its
	// own.
	h.Update(erasedMsg{})
	h.Layout(want)
	flushed(h)
	if msg, _ := h.Update(gone("b")); msg != (RelayoutMsg{Lost: true}) {
		t.Errorf("a second loss gave %#v", msg)
	}
	if msg, _ := h.Update(gone("a")); msg != nil {
		t.Errorf("a's ENOENT in the second loss gave %#v", msg)
	}
}

// Two frames in flight when the host loses its documents (margin's case,
// behind a relay): the second frame's ENOENTs come after the documents went
// again, and before the mark's answer, so they are still the first loss's.
func TestALossBehindTwoFramesIsReportedOnce(t *testing.T) {
	h := native()
	at := func(y int) []Surface {
		return []Surface{
			{Name: "a", Rect: Rect{0, y, 10, 3}, Doc: func() string { return "<p>a</p>" }},
			{Name: "b", Rect: Rect{0, y + 3, 10, 3}, Doc: func() string { return "<p>b</p>" }},
		}
	}
	h.Layout(at(0))
	flushed(h)
	h.Layout(at(1))
	if out := flushed(h); strings.Count(out, "a=place") != 2 {
		t.Fatalf("the second frame: %q", out)
	}
	if msg, _ := h.Update(gone("a")); msg != (RelayoutMsg{Lost: true}) {
		t.Fatalf("the first ENOENT gave %#v", msg)
	}
	h.Update(gone("b"))
	h.Layout(at(1))
	flushed(h)
	for _, name := range []string{"a", "b"} {
		if msg, _ := h.Update(gone(name)); msg != nil {
			t.Errorf("%s's second ENOENT gave %#v", name, msg)
		}
	}
	h.Update(marked(h))
	if msg, _ := h.Update(gone("a")); msg != (RelayoutMsg{Lost: true}) {
		t.Errorf("an ENOENT after the mark's answer gave %#v", msg)
	}
}

// A mark whose answer never comes (the host that would have sent it went
// away) holds for markTimeout; an ENOENT after that is a loss again.
func TestALostMarkTimesOut(t *testing.T) {
	h := native()
	want := []Surface{{Name: "a", Rect: Rect{0, 0, 10, 3}, Doc: func() string { return "<p>a</p>" }}}
	h.Layout(want)
	flushed(h)
	h.Update(gone("a"))
	h.Layout(want)
	flushed(h)
	if msg, _ := h.Update(gone("a")); msg != nil {
		t.Fatalf("an ENOENT inside the mark gave %#v", msg)
	}
	h.Layout(want)
	flushed(h)
	h.markAt = time.Now().Add(-markTimeout)
	late := marked(h)
	if msg, _ := h.Update(gone("a")); msg != (RelayoutMsg{Lost: true}) {
		t.Errorf("an ENOENT past the mark gave %#v", msg)
	}
	h.Layout(want)
	flushed(h)
	// The first mark's answer, come at last, is the Session's too.
	if msg, _ := h.Update(late); msg != nil || !h.marking {
		t.Errorf("the late mark gave %#v (marking %v)", msg, h.marking)
	}
	if msg, _ := h.Update(marked(h)); msg != nil || h.marking {
		t.Errorf("the second mark gave %#v (marking %v)", msg, h.marking)
	}
}

// A hidden surface brought back after a loss goes with its document, rather
// than finding it gone and reporting the loss again.
func TestAHiddenSurfaceGoesAgainAfterALoss(t *testing.T) {
	h := native()
	a := Surface{Name: "a", Rect: Rect{0, 0, 10, 3}, Doc: func() string { return "<p>a</p>" }}
	b := Surface{Name: "b", Rect: Rect{0, 3, 10, 3}, Keep: true, Doc: func() string { return "<p>b</p>" }}
	h.Layout([]Surface{a, b})
	flushed(h)
	h.Layout([]Surface{a})
	if out := flushed(h); !strings.Contains(out, "a=hide:s=b") {
		t.Fatalf("b not hidden: %q", out)
	}
	if msg, _ := h.Update(gone("a")); msg != (RelayoutMsg{Lost: true}) {
		t.Fatalf("a's ENOENT gave %#v", msg)
	}
	if h.Has("b") {
		t.Error("b's document is taken as kept after the loss")
	}
	h.Layout([]Surface{a, b})
	if out := flushed(h); !strings.Contains(out, "a=doc:s=a") || !strings.Contains(out, "a=doc:s=b") {
		t.Fatalf("after the loss: %q", out)
	}
}

func TestAClippedSurfaceShowsTheWindowInView(t *testing.T) {
	h := native()
	region := Rect{0, 1, 80, 20}
	s := Surface{Name: "x", Rect: Rect{2, -2, 10, 8}, Clip: &region, Doc: func() string { return "<p>x</p>" }}
	h.Layout([]Surface{s})
	// Rows 3-7 of the surface are in the region, from its top row.
	if out := flushed(h); !strings.Contains(out, "\x1b[2;3H") || !strings.Contains(out, "c=10:r=8:x=0:y=3:w=10:h=5") {
		t.Fatalf("clipped at the top: %q", out)
	}
	s.Rect.Y = 17
	h.Layout([]Surface{s})
	if out := flushed(h); !strings.Contains(out, "\x1b[18;3H") || !strings.Contains(out, "c=10:r=8:x=0:y=0:w=10:h=4") {
		t.Fatalf("clipped at the bottom: %q", out)
	}
	s.Rect.Y = 5
	h.Layout([]Surface{s})
	if out := flushed(h); !strings.Contains(out, "a=place:s=x:c=10:r=8:C=1") {
		t.Fatalf("whole: %q", out)
	}
}

func TestAKeptSurfaceIsHiddenAndShownAgainWithoutItsDocument(t *testing.T) {
	h := native()
	region := Rect{0, 0, 80, 20}
	docs := 0
	s := Surface{Name: "x", Rect: Rect{0, 2, 10, 4}, Clip: &region, Keep: true, Doc: func() string { docs++; return "<p>x</p>" }}
	h.Layout([]Surface{s})
	flushed(h)
	s.Rect.Y = -10 // scrolled out
	h.Layout([]Surface{s})
	if out := flushed(h); !strings.Contains(out, "a=hide:s=x") || strings.Contains(out, "a=del") {
		t.Fatalf("scrolled out: %q", out)
	}
	h.Layout(nil) // and not wanted at all: still hidden, once
	if out := flushed(h); out != "" {
		t.Fatalf("hidden again: %q", out)
	}
	s.Rect.Y = 3
	h.Layout([]Surface{s})
	if out := flushed(h); strings.Contains(out, "a=doc") || !strings.Contains(out, "a=place:s=x") {
		t.Fatalf("back in view: %q", out)
	}
	if docs != 1 {
		t.Fatalf("the document was built %d times", docs)
	}
	h.Delete("x")
	if out := flushed(h); !strings.Contains(out, "a=del:s=x") {
		t.Fatalf("delete: %q", out)
	}
}

func TestKeptSurfacesStayWithinTheLimitOldestFirst(t *testing.T) {
	h := native()
	h.Caps.Limits = map[string]int{"surfaces": 3}
	region := Rect{0, 0, 80, 20}
	card := func(i, y int) Surface {
		return Surface{Name: fmt.Sprint("c", i), Rect: Rect{0, y, 10, 2}, Clip: &region, Keep: true,
			Doc: func() string { return "<p>c</p>" }}
	}
	// Five cards scroll through a view that holds one at a time.
	for i := range 5 {
		h.Layout([]Surface{card(i, 0)})
	}
	out := flushed(h)
	for _, gone := range []string{"a=del:s=c0", "a=del:s=c1"} {
		if !strings.Contains(out, gone) {
			t.Errorf("%s: not deleted, over the limit", gone)
		}
	}
	if strings.Contains(out, "a=del:s=c2") || len(h.hasDoc) != 3 {
		t.Errorf("kept %d surfaces: %v", len(h.hasDoc), h.hasDoc)
	}
	// A refused document teaches a lower limit, and is sent again later.
	reply := hotty.Encode(hotty.Control{{K: "a", V: "err"}, {K: "s", V: "c4"}, {K: "re", V: "doc"}},
		hottytest.Body(`{"code":"EQUOTA","detail":"at most 2 surfaces"}`))
	if msg, _ := h.Update(uv.UnknownOscEvent(reply)); msg != (RelayoutMsg{}) {
		t.Fatalf("EQUOTA gave %T", msg)
	}
	h.Layout([]Surface{card(4, 0)})
	if out := flushed(h); !strings.Contains(out, "a=doc:s=c4") || len(h.hasDoc) > 2 {
		t.Errorf("after EQUOTA: %d surfaces, %q", len(h.hasDoc), out)
	}
}
