package hottytest

import (
	"errors"
	"testing"

	"neuroplast.io/hotty-go"
)

// query asks as a program of version v does.
func query(h *Host, v string) {
	send(h, hotty.Encode(hotty.Control{{K: "a", V: "q"}, {K: "n", V: "1"}, {K: "v", V: v}}, nil))
	h.drain()
}

// The pointer event comes once a query asked for it, before what the
// input makes, the first time and at each change of kind; a 0.9 session
// hears none, and no kind (SPEC §9; HOST.md §5).
func TestPointerKind(t *testing.T) {
	h := shown(t, "s", `<button id=b>b</button><div id=c data-on=contextmenu>c</div>`)
	_ = h.Click("s", "b")
	expect(t, sent(h), "ev focus t=b", `ev click t=b {"pointer":"mouse"}`)
	query(h, "0.9,0.10")
	h.UsePointer(hotty.PointerPen)
	_ = h.Click("s", "b")
	_ = h.ContextMenu("s", "c", 0, 1)
	expect(t, sent(h), `ev pointer t= {"pointer":"pen"}`, `ev click t=b {"pointer":"pen"}`,
		`ev contextmenu t=c {"c":0,"pointer":"pen","r":1}`)
	h.UsePointer("eraser")
	h.WheelCells()
	h.WheelCells()
	expect(t, sent(h), `ev pointer t= {"pointer":"mouse"}`)
	// The keyboard is no pointer.
	if !h.Key("enter") {
		t.Error("enter on a button was not the surface's")
	}
	expect(t, sent(h), "ev click t=b")

	query(h, "0.9")
	h.UsePointer(hotty.PointerTouch)
	_ = h.Click("s", "b")
	_ = h.ContextMenu("s", "c", 0, 1)
	expect(t, sent(h), "ev click t=b", `ev contextmenu t=c {"c":0,"r":1}`)
}

// Each finger drags on its own, with its finger, the lowest free; a tap
// among them is a click by touch (SPEC §9.1).
func TestFingers(t *testing.T) {
	h := New(t)
	send(h, hotty.Doc("m", `<div id=fa data-on="drag click">a</div><div id=fb data-on=drag data-steps="0 4">b</div><button id=fire>f</button>`),
		hotty.Place("m", hotty.Placement{Cols: 10, Rows: 4, Press: hotty.On}))
	h.drain()
	query(h, "0.10")
	a, err := h.TouchDragStart("m", "fa", 1, 0)
	if err != nil || a != 0 {
		t.Fatalf("first finger: %d, %v", a, err)
	}
	b, err := h.TouchDragStartStep("m", "fb", 5, 1, 0, 9)
	if err != nil || b != 1 {
		t.Fatalf("second finger: %d, %v", b, err)
	}
	expect(t, sent(h), `ev pointer t= {"pointer":"touch"}`,
		`ev press t=fa {"pointer":"touch"}`, `ev dragstart t=fa {"c":1,"finger":0,"pointer":"touch","r":0}`,
		`ev press t=fb {"pointer":"touch"}`, `ev dragstart t=fb {"c":5,"finger":1,"pointer":"touch","r":1,"y":4}`)
	h.UsePointer(hotty.PointerTouch)
	_ = h.Click("m", "fire")
	expect(t, sent(h), `ev press t=fire {"pointer":"touch"}`, "ev focus t=fire", `ev click t=fire {"pointer":"touch"}`)
	_ = h.TouchDragMoveStep(b, "fb", 5, 2, 0, 2)
	_ = h.TouchDragMove(a, "", 1, 3)
	_ = h.TouchDragEnd(a, "fa", 1, 0)
	expect(t, sent(h), `ev drag t=fb {"c":5,"finger":1,"r":2,"y":2}`, `ev drag t= {"c":1,"finger":0,"r":3}`,
		`ev dragend t=fa {"c":1,"finger":0,"r":0}`, `ev click t=fa {"pointer":"touch"}`)
	if !h.Dragging() {
		t.Error("the second finger stopped dragging")
	}
	// The first finger's number is free again.
	if f, _ := h.TouchDragStart("m", "fa", 1, 0); f != 0 {
		t.Errorf("a finger after a lift: %d", f)
	}
	sent(h)
	if err := h.TouchDragMove(7, "", 0, 0); !errors.Is(err, ErrNoDrag) {
		t.Errorf("an unknown finger moves: %v", err)
	}
	if err := h.TouchDragEnd(7, "", 0, 0); !errors.Is(err, ErrNoDrag) {
		t.Errorf("an unknown finger lifts: %v", err)
	}
	if err := h.TouchDragMoveStep(7, "", 0, 0, 0, 0); !errors.Is(err, ErrNoDrag) {
		t.Errorf("an unknown finger moves a step: %v", err)
	}
	// A hide cuts each finger's drag, with cut.
	send(h, hotty.Hide("m"))
	expect(t, sent(h), `ev dragend t= {"c":1,"cut":true,"finger":0,"r":0}`, `ev dragend t= {"c":5,"cut":true,"finger":1,"r":2,"y":2}`)
	if h.Dragging() {
		t.Error("a drag outlived its placement")
	}
	send(h, hotty.Place("m", hotty.Placement{Cols: 10, Rows: 4}))
	h.drain()
	if _, err := h.TouchDragStart("m", "nope", 0, 0); !errors.Is(err, ErrNoElement) {
		t.Errorf("no element: %v", err)
	}
	if _, err := h.TouchDragStart("x", "fa", 0, 0); err == nil {
		t.Error("no surface")
	}
	if _, err := h.TouchDragStart("m", "fa", 0, 0, "alt"); err != nil || h.Dragging() {
		t.Errorf("a touch with Alt dragged: %v", err)
	}
	send(h, hotty.Detach("m"))
	if _, err := h.TouchDragStart("m", "fa", 0, 0); !errors.Is(err, ErrDetached) {
		t.Errorf("detached: %v", err)
	}
}

// In a 0.9 session a second finger ends the first's drag, with no cut, and
// drags nothing; no event carries a finger (HOST.md §5).
func TestFingers09(t *testing.T) {
	h := shown(t, "m", `<div id=fa data-on=drag>a</div><div id=fb data-on=drag>b</div><p id=p>p</p>`)
	query(h, "0.9")
	if _, err := h.TouchDragStart("m", "fa", 1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := h.TouchDragStart("m", "fb", 5, 0); !errors.Is(err, ErrNoReport) {
		t.Errorf("a second finger dragged: %v", err)
	}
	expect(t, sent(h), `ev dragstart t=fa {"c":1,"r":0}`, `ev dragend t= {"c":1,"r":0}`)
	if _, err := h.TouchDragStart("m", "p", 1, 0); !errors.Is(err, ErrNoReport) {
		t.Errorf("a touch on what does not drag: %v", err)
	}
}

// Two fingers on an element with gesture: gesturestart after the finger
// drags it takes over end with cut, then the transform since the start,
// then gestureend (SPEC §9.8).
func TestGesture(t *testing.T) {
	h := shown(t, "g", `<div id=map data-on="drag gesture" data-steps="8 2"><p id=in>in</p></div><div id=plain>p</div>`)
	query(h, "0.10")
	if _, err := h.TouchDragStart("g", "map", 2, 1); err != nil {
		t.Fatal(err)
	}
	sent(h)
	h.UsePointer(hotty.PointerTouch)
	x := 20
	if err := h.GestureStart("g", "in", hotty.Gesture{C: 5, R: 1, X: &x, Scale: 3, Fingers: 2}, "ctrl"); err != nil {
		t.Fatal(err)
	}
	expect(t, sent(h), `ev dragend t= {"c":2,"cut":true,"finger":0,"r":1,"x":0,"y":0}`,
		`ev gesturestart t=map {"c":5,"fingers":2,"mods":4,"pointer":"touch","r":1,"x":8,"y":0}`)
	if _, err := h.TouchDragStart("g", "map", 2, 1); !errors.Is(err, ErrNoReport) {
		t.Errorf("a finger during a gesture dragged: %v", err)
	}
	if err := h.GestureStart("g", "map", hotty.Gesture{}); !errors.Is(err, ErrDragging) {
		t.Errorf("a second gesture: %v", err)
	}
	sent(h)
	one := 1
	_ = h.GestureChange(hotty.Gesture{C: 6, R: 1, Y: &one, Scale: 1.5, Angle: -22.5, Fingers: 3})
	_ = h.GestureChange(hotty.Gesture{C: 6, R: 1, Y: &one, Scale: 1.5, Angle: -22.5, Fingers: 3})
	_ = h.GestureEnd(hotty.Gesture{C: 6, R: 1, Scale: 0.5, Angle: 540, Fingers: 2})
	expect(t, sent(h), `ev gesture t=map {"angle":-22.5,"c":6,"fingers":3,"r":1,"scale":1.5,"x":0,"y":1}`,
		`ev gestureend t=map {"angle":540,"c":6,"fingers":2,"r":1,"scale":0.5,"x":0,"y":0}`)
	if err := h.GestureChange(hotty.Gesture{}); !errors.Is(err, ErrNoDrag) {
		t.Errorf("a change with no gesture: %v", err)
	}
	if err := h.GestureEnd(hotty.Gesture{}); !errors.Is(err, ErrNoDrag) {
		t.Errorf("an end with no gesture: %v", err)
	}
	// A touchpad's pinch is the mouse's; a new document ends it.
	h.UsePointer(hotty.PointerMouse)
	_ = h.GestureStart("g", "map", hotty.Gesture{C: 1, R: 0, Fingers: 2})
	send(h, hotty.Doc("g", `<p>new</p>`))
	expect(t, sent(h), `ev pointer t= {"pointer":"mouse"}`, `ev gesturestart t=map {"c":1,"fingers":2,"pointer":"mouse","r":0,"x":0,"y":0}`,
		`ev gestureend t=map {"angle":0,"c":1,"fingers":2,"r":0,"scale":1,"x":0,"y":0}`)
	for _, c := range []struct {
		doc, v, id string
	}{{`<div id=plain>p</div>`, "0.10", "plain"}, {`<div data-on=gesture><p id=in>in</p></div>`, "0.10", "in"}, {`<div id=map data-on=gesture>m</div>`, "0.9", "map"}} {
		h := shown(t, "g", c.doc)
		query(h, c.v)
		if err := h.GestureStart("g", c.id, hotty.Gesture{Fingers: 2}); !errors.Is(err, ErrNoReport) {
			t.Errorf("%s in %s: %v", c.doc, c.v, err)
		}
		if h.GestureStart("x", c.id, hotty.Gesture{}) == nil || h.GestureStart("g", "nope", hotty.Gesture{}) == nil {
			t.Error("a gesture on nothing")
		}
		send(h, hotty.Detach("g"))
		if err := h.GestureStart("g", c.id, hotty.Gesture{}); !errors.Is(err, ErrDetached) {
			t.Errorf("detached: %v", err)
		}
	}
}

// The wheel over an element with wheel is its own, in CSS pixels with its
// steps; elsewhere, and in a 0.9 session, it is the terminal's (SPEC §9.9).
func TestWheel(t *testing.T) {
	h := shown(t, "w", `<div id=cv data-on=wheel data-steps="0 4"><p id=in>in</p></div><p id=n>n</p><div data-on=wheel><p id=anon>a</p></div>`)
	y := 9
	if err := h.Wheel("w", "in", hotty.Wheel{DY: -40.5, C: 3, R: 0, Y: &y, Precise: true}, "ctrl"); err != nil {
		t.Fatal(err)
	}
	_ = h.Wheel("w", "cv", hotty.Wheel{DX: 8})
	expect(t, sent(h), `ev wheel t=cv {"c":3,"dx":0,"dy":-40.5,"mods":4,"pointer":"mouse","precise":true,"r":0,"y":4}`,
		`ev wheel t=cv {"c":0,"dx":8,"dy":0,"pointer":"mouse","precise":false,"r":0,"y":0}`)
	for _, id := range []string{"n", "anon"} {
		if err := h.Wheel("w", id, hotty.Wheel{DY: 1}); !errors.Is(err, ErrNoReport) {
			t.Errorf("a wheel over %s: %v", id, err)
		}
	}
	if h.Wheel("x", "cv", hotty.Wheel{}) == nil || h.Wheel("w", "nope", hotty.Wheel{}) == nil {
		t.Error("a wheel over nothing")
	}
	query(h, "0.9")
	if err := h.Wheel("w", "cv", hotty.Wheel{DY: 1}); !errors.Is(err, ErrNoReport) {
		t.Errorf("a 0.9 session read wheel: %v", err)
	}
	expect(t, sent(h))
	send(h, hotty.Detach("w"))
	if err := h.Wheel("w", "cv", hotty.Wheel{}); !errors.Is(err, ErrDetached) {
		t.Errorf("detached: %v", err)
	}
}
