package hottytest

import (
	"maps"
	"slices"

	"neuroplast.io/hotty-go"
)

// --- the kind of pointer (SPEC §9) ---------------------------------------------

// UsePointer says which kind of pointer the user points with from now on:
// hotty.PointerMouse, the default, hotty.PointerPen or hotty.PointerTouch,
// or a later kind. Clicks, presses, context menus and drags carry it
// (Event.Pointer), and a program that queried hears a pointer event
// before what the next press, touch or wheel makes, where the kind is not
// the one it last heard of (SPEC §9). Touch drags carry PointerTouch and
// wheels PointerMouse whatever it is.
func (h *Host) UsePointer(kind string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.kind = kind
}

// pointerKind is the kind the user points with (UsePointer).
func (h *Host) pointerKind() string {
	if h.kind == "" {
		return hotty.PointerMouse
	}
	return h.kind
}

// legacy reports whether the session is 0.9's (HOST.md §5): its events
// carry no kind, finger or cut, it hears no pointer event, and its data-on
// has no gesture or wheel.
func (h *Host) legacy() bool { return h.version == "0.9" }

// kindOf is the kind a detail carries for input by kind: none in a 0.9
// session.
func (h *Host) kindOf(kind string) string {
	if h.legacy() {
		return ""
	}
	return kind
}

// pointed is input by a pointer of kind, a press, a touch or a wheel, on
// a surface or the cells: a program that queried, in a session that has
// the event, hears a pointer event first where it last heard of another
// kind or of none (SPEC §9).
func (h *Host) pointed(kind string) {
	if h.text || !h.queried || h.legacy() || kind == h.told {
		return
	}
	h.told = kind
	h.send(hotty.EncodeEvent(hotty.Event{Kind: hotty.EventPointer, Pointer: kind}))
}

// --- a drag per finger (SPEC §9.1) -------------------------------------------

// TouchDragStart touches the element with an id at the surface's cell c, r
// with a finger that drags it (SPEC §9.1), with the modifier keys held, and
// returns the finger: the lowest number no finger that drags holds. The
// touch is a press like any other, then dragstart from the nearest element
// from it outward with drag in its data-on, then the keyboard, as
// DragStart; each of its events carries the finger (Event.Finger), and
// the dragstart PointerTouch. Other fingers may drag at the same time, on
// this surface or another, each with its own number: TouchDragMove and
// TouchDragEnd name it.
//
// In a 0.9 session a finger that touches while another drags ends that
// drag instead, with a dragend with no t (SPEC §9.1 of 0.9), and drags
// nothing itself: ErrNoReport. The events there carry no finger.
func (h *Host) TouchDragStart(surface, id string, c, r int, keys ...string) (int, error) {
	return h.touchDragStart(surface, id, c, r, 0, 0, keys)
}

// TouchDragStartStep is TouchDragStart on an element with data-steps,
// with the finger at step x, y of it (DragStartStep).
func (h *Host) TouchDragStartStep(surface, id string, c, r, x, y int, keys ...string) (int, error) {
	return h.touchDragStart(surface, id, c, r, x, y, keys)
}

func (h *Host) touchDragStart(surface, id string, c, r, x, y int, keys []string) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, err := h.target(surface)
	if err != nil {
		return 0, err
	}
	el, err := h.element(s, id)
	if err != nil {
		return 0, err
	}
	if s.detached {
		return 0, ErrDetached
	}
	h.pointed(hotty.PointerTouch)
	if h.alt1(keys) {
		// A touch that begins with Alt held is never a drag (SPEC §9.1).
		return 0, nil
	}
	if h.legacy() && len(h.fingers) > 0 {
		for _, f := range slices.Sorted(maps.Keys(h.fingers)) {
			h.cutDrag(h.fingers[f])
		}
		return 0, ErrNoReport
	}
	if g := h.gesture; g != nil && g.s == s {
		// A finger on a surface with a gesture joins it; this host takes
		// no finger it cannot place (GestureChange says how many).
		return 0, ErrNoReport
	}
	finger := 0
	for h.fingers[finger] != nil {
		finger++
	}
	mods := modBits(keys)
	if s.press {
		h.pressAt(s, el, mods, hotty.PointerTouch)
	}
	d := h.startDrag(s, closest(el, listens("drag")), hotty.ButtonPrimary, c, r, x, y, mods, hotty.PointerTouch, &finger)
	h.pointerFocus(s, el)
	if d == nil {
		return 0, ErrNoReport
	}
	if h.fingers == nil {
		h.fingers = map[int]*drag{}
	}
	h.fingers[finger] = d
	return finger, nil
}

// TouchDragMove moves a finger's drag onto the element with an id, or
// none, at its surface's cell c, r, as DragMove does the mouse's.
func (h *Host) TouchDragMove(finger int, id string, c, r int, keys ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.fingers[finger]
	if d == nil {
		return ErrNoDrag
	}
	return h.dragMove(d, id, c, r, d.x, d.y, d.tx, d.ty, keys)
}

// TouchDragMoveStep is TouchDragMove with the finger at step x, y of the
// element the drag began on (DragMoveStep).
func (h *Host) TouchDragMoveStep(finger int, id string, c, r, x, y int, keys ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.fingers[finger]
	if d == nil {
		return ErrNoDrag
	}
	return h.dragMove(d, id, c, r, x, y, d.tx, d.ty, keys)
}

// TouchDragEnd lifts a finger that drags over the element with an id, or
// none, at its surface's cell c, r, as DragEnd releases the mouse's: a
// dragend, and the click of the element it began on where it ends there.
// The finger's number is free again.
func (h *Host) TouchDragEnd(finger int, id string, c, r int, keys ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.fingers[finger]
	if d == nil {
		return ErrNoDrag
	}
	return h.finishDrag(d, id, c, r, d.x, d.y, d.tx, d.ty, 1, keys)
}

// --- gestures (SPEC §9.8) ---------------------------------------------------------

// gesture is a gesture in progress, on the element that opted in.
type gesture struct {
	s    *Surface
	id   string
	n    [2]int // the element's data-steps: none is 0
	last hotty.Gesture
}

// GestureStart starts a gesture (SPEC §9.8) on the nearest element from
// the one with an id outward with gesture in its data-on, by the pointer
// the test uses (UsePointer): PointerTouch for two fingers or more,
// PointerMouse for a touchpad's pinch. g says where the fingers' centre is:
// its cell, its step on an element with data-steps (each axis it counts,
// clamped; nil is 0), and the fingers down; its Scale and Angle are the
// start's, 1 and 0, whatever g says. It sends gesturestart with the
// modifier keys held, after a dragend with cut for each finger's drag on
// the surface, which the gesture takes over.
//
// ErrNoReport, and no gesture, where no element with an id opts in, and in
// a 0.9 session, which reads no gesture in data-on; ErrDragging while a
// gesture is in progress.
func (h *Host) GestureStart(surface, id string, g hotty.Gesture, keys ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, err := h.target(surface)
	if err != nil {
		return err
	}
	el, err := h.element(s, id)
	if err != nil {
		return err
	}
	if s.detached {
		return ErrDetached
	}
	if h.gesture != nil {
		return ErrDragging
	}
	kind := h.pointerKind()
	h.pointed(kind)
	if h.legacy() {
		return ErrNoReport
	}
	on := closest(el, listens("gesture"))
	if on == nil {
		return ErrNoReport
	}
	gid, _ := attr(on, "id")
	if gid == "" {
		return ErrNoReport
	}
	if kind == hotty.PointerTouch {
		for _, f := range slices.Sorted(maps.Keys(h.fingers)) {
			if d := h.fingers[f]; d.s == s {
				h.cutDrag(d)
			}
		}
	}
	gs := &gesture{s: s, id: gid, n: steps(on)}
	h.gesture = gs
	g.Scale, g.Angle = 1, 0
	gs.last = gs.place(g)
	ev := hotty.Event{Surface: s.name, Target: gid, Kind: hotty.EventGestureStart, Mods: modBits(keys), Pointer: kind}
	ev.Gesture = &gs.last
	h.send(hotty.EncodeEvent(ev))
	return nil
}

// GestureChange reports the gesture's transform since its start, and
// where its centre and how many fingers are now (SPEC §9.8): a gesture
// event, unless nothing changed.
func (h *Host) GestureChange(g hotty.Gesture) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	gs := h.gesture
	if gs == nil {
		return ErrNoDrag
	}
	g = gs.place(g)
	if sameGesture(g, gs.last) {
		return nil
	}
	gs.last = g
	h.sendGesture(gs, hotty.EventGesture, g)
	return nil
}

// GestureEnd ends the gesture, fewer than two fingers left or the
// touchpad's pinch over: gestureend with the transform at the end and the
// fingers that made it.
func (h *Host) GestureEnd(g hotty.Gesture) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	gs := h.gesture
	if gs == nil {
		return ErrNoDrag
	}
	h.gesture = nil
	h.sendGesture(gs, hotty.EventGestureEnd, gs.place(g))
	return nil
}

// place is g with its steps where the element counts them, clamped, and
// none along an axis it does not count.
func (gs *gesture) place(g hotty.Gesture) hotty.Gesture {
	g.X, g.Y = placeSteps(gs.n, g.X, g.Y)
	return g
}

func (h *Host) sendGesture(gs *gesture, kind string, g hotty.Gesture) {
	h.send(hotty.EncodeEvent(hotty.Event{Surface: gs.s.name, Target: gs.id, Kind: kind, Gesture: &g}))
}

func sameGesture(a, b hotty.Gesture) bool {
	eq := func(p, q *int) bool { return p == nil && q == nil || p != nil && q != nil && *p == *q }
	return a.C == b.C && a.R == b.R && eq(a.X, b.X) && eq(a.Y, b.Y) && a.Scale == b.Scale && a.Angle == b.Angle && a.Fingers == b.Fingers
}

// placeSteps are the steps x and y within counts n: clamped where n counts
// the axis (nil is 0), none where it does not.
func placeSteps(n [2]int, x, y *int) (*int, *int) {
	at := func(count int, v *int) *int {
		if count <= 0 {
			return nil
		}
		k := 0
		if v != nil {
			k = min(max(*v, 0), count)
		}
		return &k
	}
	return at(n[0], x), at(n[1], y)
}

// --- the wheel (SPEC §9.9) --------------------------------------------------------

// Wheel turns the wheel, or scrolls a touchpad, over the element with an
// id (SPEC §9.9). w says how far, in CSS pixels, where the pointer is, its
// cell and its step on an element with data-steps (as GestureStart's), and
// whether the device scrolls by pixels. The nearest element from the one
// named outward with wheel in its data-on takes it: a wheel event with t,
// the modifier keys held, Ctrl included, and PointerMouse. This host sums
// nothing: one call is one frame's event.
//
// ErrNoReport, and no event, where no element with an id takes the wheel:
// it scrolls or goes on to the terminal (SPEC §5.3), as it does in a 0.9
// session, which reads no wheel in data-on. On a detached surface,
// ErrDetached.
func (h *Host) Wheel(surface, id string, w hotty.Wheel, keys ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, err := h.target(surface)
	if err != nil {
		return err
	}
	el, err := h.element(s, id)
	if err != nil {
		return err
	}
	if s.detached {
		return ErrDetached
	}
	return h.wheelAt(pointerLocation{surface: s, element: el}, w, keys)
}

// wheelAt turns the wheel at, over the cells where at has no surface.
func (h *Host) wheelAt(at pointerLocation, w hotty.Wheel, keys []string) error {
	h.pointed(hotty.PointerMouse)
	if at.surface == nil || h.legacy() {
		return ErrNoReport
	}
	on := closest(at.element, listens("wheel"))
	if on == nil {
		return ErrNoReport
	}
	wid, _ := attr(on, "id")
	if wid == "" {
		return ErrNoReport
	}
	w.X, w.Y = placeSteps(steps(on), w.X, w.Y)
	h.send(hotty.EncodeEvent(hotty.Event{Surface: at.surface.name, Target: wid, Kind: hotty.EventWheel, Mods: modBits(keys),
		Pointer: hotty.PointerMouse, Wheel: &w}))
	return nil
}

// WheelCells turns the wheel over the cells, outside every surface: the
// terminal's, which tells the program only the kind (SPEC §9).
func (h *Host) WheelCells() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pointed(hotty.PointerMouse)
}
