package hottytest

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"neuroplast.io/hotty-go"
)

// zoneHost is a host with zones and padswipe, asked in 0.13, the program
// reading the mouse on the alternate screen, with a gesture and Super-wheel
// zone under a swipe zone, as SPEC §9.13's example has them.
func zoneHost(t *testing.T, features ...string) *Host {
	t.Helper()
	if features == nil {
		features = []string{hotty.FeatureZones, hotty.FeaturePadSwipe}
	}
	h := New(t, Caps(hotty.Caps{Features: append(DefaultCaps().Features, features...)}))
	send(h, hotty.Query(1), "\x1b[?1049h\x1b[?1002h\x1b[?1006h")
	send(h, hotty.Zones(workAndHead))
	h.sentBoth()
	return h
}

var workAndHead = []hotty.Zone{
	{ID: "work", C: 2, R: 1, W: 20, H: 10, Gesture: true, Wheel: []int{hotty.ModSuper}},
	{ID: "head", C: 3, R: 2, W: 8, H: 1, Swipe: true},
}

// evs is what the host sent the program since the last drain, an event a
// word or two each: "swipeend head cut", and a reply "ok" or "EINVAL".
func evs(h *Host) string {
	replies, events := h.sentBoth()
	var out []string
	for _, r := range replies {
		if r.OK {
			out = append(out, "ok")
		} else {
			out = append(out, r.Code)
		}
	}
	for _, e := range events {
		w := e.Kind
		if e.Kind == hotty.EventPointer {
			w += " " + e.Pointer
		} else {
			w += " " + e.Target
		}
		if e.Surface != "" {
			w += " s=" + e.Surface
		}
		if e.Cut {
			w += " cut"
		}
		if e.Translation != nil && strings.HasPrefix(e.Kind, "swipe") {
			w += fmt.Sprintf(" %g,%g", e.Translation.X, e.Translation.Y)
		}
		out = append(out, w)
	}
	return strings.Join(out, "; ")
}

func expectSent(t *testing.T, h *Host, what, want string) {
	t.Helper()
	if got := evs(h); got != want {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// Zones need a 0.13 session with the feature: before the query, in an
// older one, and on a host without it, a=zones is EINVAL, and the reply
// to an older query does not name the features (SPEC §9.13).
func TestZonesNegotiation(t *testing.T) {
	h := New(t, Lenient(), Caps(hotty.Caps{Features: append(DefaultCaps().Features, hotty.FeatureZones, hotty.FeaturePadSwipe)}))
	send(h, hotty.Zones(workAndHead, hotty.N(1)))
	expectSent(t, h, "before a query", "EINVAL")
	send(h, strings.Replace(hotty.Query(2), "v=0.11,0.12,0.13", "v=0.12", 1))
	replies, _ := h.sentBoth()
	if len(replies) != 1 || replies[0].Caps == nil || slices.Contains(replies[0].Caps.Features, hotty.FeatureZones) || slices.Contains(replies[0].Caps.Features, hotty.FeaturePadSwipe) {
		t.Fatalf("a 0.12 reply: %+v", replies)
	}
	send(h, hotty.Zones(workAndHead, hotty.N(3)))
	expectSent(t, h, "in 0.12", "EINVAL")
	send(h, hotty.Query(4))
	replies, _ = h.sentBoth()
	if len(replies) != 1 || !hotty.HasFeature(*replies[0].Caps, hotty.FeatureZones) || !hotty.HasFeature(*replies[0].Caps, hotty.FeaturePadSwipe) {
		t.Fatalf("a 0.13 reply: %+v", replies)
	}
	send(h, hotty.Zones(workAndHead, hotty.N(5)))
	expectSent(t, h, "in 0.13", "ok")
	if got := h.Zones(); len(got) != 2 || got[1].ID != "head" {
		t.Errorf("Zones: %+v", got)
	}

	// DefaultCaps has no zones: a=zones is EINVAL however it is asked.
	plain := New(t, Lenient())
	send(plain, hotty.Query(1))
	plain.sentBoth()
	send(plain, hotty.Zones(workAndHead, hotty.N(2)))
	expectSent(t, plain, "without the feature", "EINVAL")
	if plain.Zones() != nil {
		t.Error("a refused list was kept")
	}
}

// A 53-bit zone, as a body may give it, is taken, its cells clamped to the
// largest int (SPEC §3.3); a GOARCH=386 run of this test checks 32 bits.
func TestZonesLargeCells(t *testing.T) {
	h := zoneHost(t)
	big := Body(`{"areas":[{"id":"far","c":9007199254740991,"r":0,"w":9007199254740991,"h":3,"swipe":true}]}`)
	send(h, hotty.Encode(hotty.Control{{K: "a", V: "zones"}, {K: "n", V: "2"}}, big))
	expectSent(t, h, "a 53-bit zone", "ok")
	got := h.Zones()
	if len(got) != 1 || got[0].C != math.MaxInt && int64(got[0].C) != 1<<53-1 || got[0].W != got[0].C || got[0].H != 3 {
		t.Errorf("the far zone: %+v", got)
	}
}

// One finger past the slop swipes the last swipe zone it began in, with
// the translation from where it began; a modified finger, one that began
// outside, and a tap do not (SPEC §9.13).
func TestZoneTouchSwipe(t *testing.T) {
	h := zoneHost(t)
	f := h.ZoneTouchDown(7, 2)
	expectSent(t, h, "down", "pointer touch")
	_ = h.ZoneTouchMove(f, 2, 2)
	_ = h.ZoneTouchMove(f, 2, 2)
	_ = h.ZoneTouchMove(f, 7, 3)
	_ = h.ZoneTouchUp(f)
	expectSent(t, h, "a swipe", "swipestart head 0,0; swipe head -45,0; swipe head 0,18; swipeend head 0,18")

	for _, tc := range []struct {
		name string
		c, r int
		keys []string
	}{
		{"with Shift", 7, 2, []string{"shift"}},
		{"outside", 1, 2, nil},
		{"in a gesture zone", 7, 6, nil},
	} {
		f := h.ZoneTouchDown(tc.c, tc.r, tc.keys...)
		_ = h.ZoneTouchMove(f, tc.c+3, tc.r)
		_ = h.ZoneTouchUp(f)
		expectSent(t, h, tc.name, "")
	}
	f = h.ZoneTouchDown(7, 2)
	_ = h.ZoneTouchUp(f)
	expectSent(t, h, "a tap", "")
	if err := h.ZoneTouchMove(9, 1, 1); !errors.Is(err, ErrNoZones) {
		t.Errorf("a finger not down: %v", err)
	}
}

// What ends the zones' hold cuts a swipe once and drains the finger:
// a list without it, leaving the screen, the mouse no longer read, losing
// the feature, ZoneCancel; a reset discards it with no event (SPEC §9.13).
func TestZoneCuts(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		cut        func(h *Host)
	}{
		{"a list without swipe", "swipeend head cut -45,0", func(h *Host) {
			send(h, hotty.Zones([]hotty.Zone{{ID: "head", C: 3, R: 2, W: 8, H: 1, Gesture: true}}))
		}},
		{"leaving the screen", "swipeend head cut -45,0", func(h *Host) { send(h, "\x1b[?1049l") }},
		{"the mouse off", "swipeend head cut -45,0", func(h *Host) { send(h, "\x1b[?1002l") }},
		{"the feature gone", "swipeend head cut -45,0", func(h *Host) {
			h.Change(func(c *hotty.Caps) { c.Features = DefaultCaps().Features })
		}},
		{"ZoneCancel", "swipeend head cut -45,0", func(h *Host) { h.ZoneCancel() }},
		{"a reset", "", func(h *Host) { send(h, "\x1bc") }},
	} {
		h := zoneHost(t)
		f := h.ZoneTouchDown(7, 2)
		_ = h.ZoneTouchMove(f, 2, 2)
		h.sentBoth()
		tc.cut(h)
		got := evs(h)
		got = strings.TrimPrefix(strings.TrimPrefix(got, "ok; "), "ok")
		if strings.HasPrefix(got, "caps") {
			got = strings.TrimPrefix(got[strings.Index(got, ";")+1:], " ")
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		if tc.name != "a reset" {
			_ = h.ZoneTouchMove(f, 4, 2)
			_ = h.ZoneTouchUp(f)
			expectSent(t, h, tc.name+": the drained finger", "")
		}
	}

	// A list that keeps the zone, moved, keeps the swipe.
	h := zoneHost(t)
	f := h.ZoneTouchDown(7, 2)
	_ = h.ZoneTouchMove(f, 2, 2)
	h.sentBoth()
	send(h, hotty.Zones([]hotty.Zone{{ID: "head", C: 0, R: 0, W: 2, H: 2, Swipe: true}}))
	_ = h.ZoneTouchUp(f)
	expectSent(t, h, "moved", "swipeend head -45,0")

	// Leaving the alternate screen drops its list; the main screen keeps
	// its own; a reset drops both, and the mouse modes.
	h = zoneHost(t)
	send(h, "\x1b[?1049l", hotty.Zones(workAndHead[:1]), "\x1b[?1049h")
	if h.Zones() != nil {
		t.Error("the alternate screen kept its zones")
	}
	send(h, "\x1b[?1049l")
	if len(h.Zones()) != 1 {
		t.Error("the main screen lost its zones")
	}
	send(h, "\x1bc")
	if h.Zones() != nil || h.zonesLive() {
		t.Error("a reset kept the zones or the mouse")
	}
}

// Zones take nothing while the program does not read the mouse (SPEC §9.6).
func TestZonesNeedTheMouse(t *testing.T) {
	h := zoneHost(t)
	send(h, "\x1b[?1002l")
	f := h.ZoneTouchDown(7, 2)
	_ = h.ZoneTouchMove(f, 2, 2)
	_ = h.ZoneTouchUp(f)
	if err := h.ZoneWheel(hotty.Wheel{DY: 18, Col: 7, Row: 4}, "super"); !errors.Is(err, ErrNoReport) {
		t.Errorf("a wheel without the mouse: %v", err)
	}
	expectSent(t, h, "without the mouse", "pointer touch; pointer mouse")
	send(h, "\x1b[?1000;1006h")
	if err := h.ZoneWheel(hotty.Wheel{DY: 18, Col: 7, Row: 4}, "super"); err != nil {
		t.Errorf("a wheel with ?1000: %v", err)
	}
	expectSent(t, h, "with ?1000", "wheel work")
}

// A wheel goes to the last zone whose masks have exactly its modifiers;
// any other, and an unmodified one, goes on to the terminal (SPEC §9.13).
func TestZoneWheel(t *testing.T) {
	h := zoneHost(t)
	send(h, hotty.Zones(append(slices.Clone(workAndHead), hotty.Zone{ID: "ctl", C: 5, R: 4, W: 2, H: 2, Wheel: []int{hotty.ModCtrl, hotty.ModSuper}})))
	h.sentBoth()
	for _, tc := range []struct {
		c, r int
		keys []string
		want string
	}{
		{7, 4, []string{"super"}, "work"},
		{5, 4, []string{"super"}, "ctl"},
		{5, 4, []string{"ctrl"}, "ctl"},
		{7, 4, []string{"ctrl"}, ""},
		{7, 4, []string{"super", "shift"}, ""},
		{7, 4, nil, ""},
		{40, 20, []string{"super"}, ""},
	} {
		err := h.ZoneWheel(hotty.Wheel{DY: 36, Col: tc.c, Row: tc.r}, tc.keys...)
		_, events := h.sentBoth()
		events = slices.DeleteFunc(events, func(e hotty.Event) bool { return e.Kind == hotty.EventPointer })
		switch {
		case tc.want == "" && (!errors.Is(err, ErrNoReport) || len(events) != 0):
			t.Errorf("%d,%d %v: %v %+v, want the terminal", tc.c, tc.r, tc.keys, err, events)
		case tc.want != "" && (err != nil || len(events) != 1 || events[0].Target != tc.want || events[0].Surface != "" ||
			events[0].Wheel == nil || events[0].Wheel.DY != 36 || events[0].Wheel.Col != tc.c || events[0].Mods != modBits(tc.keys)):
			t.Errorf("%d,%d %v: %v %+v, want %s", tc.c, tc.r, tc.keys, err, events, tc.want)
		}
	}
}

// A touchpad's direct scrolling swipes on a host with padswipe, its
// momentum drained after; without the feature, or modified, it is the
// wheel's; a matched wheel's momentum is drained too (SPEC §9.13).
func TestZonePad(t *testing.T) {
	h := zoneHost(t)
	at := func(dx float64) hotty.Wheel { return hotty.Wheel{DX: dx, Col: 7, Row: 2, Precise: true} }
	_ = h.ZonePad(PhaseBegin, at(9))
	_ = h.ZonePad(PhaseUpdate, at(0))
	_ = h.ZonePad(PhaseUpdate, at(-18))
	_ = h.ZonePad(PhaseEnd, at(0))
	expectSent(t, h, "a pad swipe", "pointer mouse; swipestart head 0,0; swipe head -9,0; swipe head 9,0; swipeend head 9,0")
	if err := h.ZonePad(PhaseMomentum, at(5)); err != nil {
		t.Errorf("momentum: %v", err)
	}
	expectSent(t, h, "its momentum", "")
	// head lies in work: Super makes a pad over it work's wheel.
	if err := h.ZonePad(PhaseBegin, at(5), "super"); err != nil {
		t.Errorf("a modified pad over head: %v", err)
	}
	if err := h.ZonePad(PhaseUpdate, hotty.Wheel{DY: 5, Col: 7, Row: 4, Precise: true}, "super"); err != nil {
		t.Errorf("a modified pad over work: %v", err)
	}
	expectSent(t, h, "a modified pad", "wheel work; wheel work")
	// The modifier let go, the matched wheel's momentum is still drained.
	if err := h.ZonePad(PhaseMomentum, hotty.Wheel{DY: 5, Col: 7, Row: 4, Precise: true}); err != nil {
		t.Errorf("a matched wheel's momentum: %v", err)
	}
	expectSent(t, h, "a matched wheel's momentum", "")

	// A host without padswipe gives the pad to the wheel's path.
	n := zoneHost(t, hotty.FeatureZones)
	if err := n.ZonePad(PhaseBegin, at(9)); !errors.Is(err, ErrNoReport) {
		t.Errorf("without padswipe: %v", err)
	}
	expectSent(t, n, "without padswipe", "pointer mouse")
	if err := n.ZonePad(PhaseMomentum, at(9)); !errors.Is(err, ErrNoReport) {
		t.Errorf("unmatched momentum: %v", err)
	}
}

// Two fingers that began in one gesture zone pinch once one moves; a
// second finger after the first moved does nothing; a gesture takes over a
// swipe, cutting it first (SPEC §9.13).
func TestZoneTouchGesture(t *testing.T) {
	h := zoneHost(t)
	a := h.ZoneTouchDown(4, 6)
	b := h.ZoneTouchDown(10, 6)
	_ = h.ZoneTouchMove(b, 7, 6)
	_ = h.ZoneTouchMove(b, 7, 6)
	_ = h.ZoneTouchUp(a)
	_ = h.ZoneTouchMove(b, 12, 6)
	_ = h.ZoneTouchUp(b)
	expectSent(t, h, "a pinch", "pointer touch; gesturestart work; gesture work; gestureend work")

	a = h.ZoneTouchDown(4, 6)
	_ = h.ZoneTouchMove(a, 5, 6)
	b = h.ZoneTouchDown(10, 6)
	_ = h.ZoneTouchMove(b, 7, 6)
	_ = h.ZoneTouchUp(a)
	_ = h.ZoneTouchUp(b)
	expectSent(t, h, "a late second finger", "")

	// head lies in work: a swipe there, then a second finger, is a gesture.
	a = h.ZoneTouchDown(7, 2)
	_ = h.ZoneTouchMove(a, 4, 2)
	b = h.ZoneTouchDown(10, 3)
	_ = h.ZoneTouchMove(b, 12, 3)
	_ = h.ZoneTouchUp(b)
	_ = h.ZoneTouchUp(a)
	expectSent(t, h, "a takeover", "swipestart head 0,0; swipe head -27,0; swipeend head cut -27,0; gesturestart work; gesture work; gestureend work")
}

// A platform's pinch in a gesture zone, its modifiers on the start;
// elsewhere ErrNoReport (SPEC §9.13).
func TestZonePinch(t *testing.T) {
	h := zoneHost(t)
	if err := h.ZonePinch(PhaseBegin, hotty.Gesture{Col: 30, Row: 20}); !errors.Is(err, ErrNoReport) {
		t.Errorf("outside: %v", err)
	}
	if err := h.ZonePinch(PhaseUpdate, hotty.Gesture{Scale: 2}); !errors.Is(err, ErrNoReport) {
		t.Errorf("an update of none: %v", err)
	}
	h.sentBoth()
	_ = h.ZonePinch(PhaseBegin, hotty.Gesture{Col: 7, Row: 4}, "ctrl")
	_ = h.ZonePinch(PhaseUpdate, hotty.Gesture{Scale: 1.5, Rotation: 10})
	_ = h.ZonePinch(PhaseUpdate, hotty.Gesture{Scale: 1.5, Rotation: 10})
	_ = h.ZonePinch(PhaseCancel, hotty.Gesture{})
	_, events := h.sentBoth()
	if len(events) != 3 || events[0].Mods != hotty.ModCtrl || events[0].Pointer != hotty.PointerMouse ||
		events[1].Gesture.Scale != 1.5 || events[1].Gesture.Rotation != 10 || !events[2].Cut || events[2].Origin == nil || events[2].Origin.X != 67.5 {
		t.Errorf("a pinch cut: %+v", events)
	}
}
