package hottytest

import (
	"errors"
	"maps"
	"slices"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"neuroplast.io/hotty-go"
)

// pointerGesture remembers the first button's route until it is released.
// Competing buttons cannot start another gesture until all buttons are up.
type pointerGesture struct {
	down       map[int]bool
	button     int
	start      pointerLocation
	aux, click *html.Node
	mods       int
	alt        bool
	kind       string // the kind of pointer that pressed
}

type pointerLocation struct {
	surface *Surface
	element *html.Node
	hotty.Cell
	step *[2]int
}

func (h *Host) pointerHeld() bool {
	return len(h.pointer.down) != 0 || h.drag != nil
}

// cancelPointer ends what the pointer and the fingers do on s, its
// placement gone or its document new (SPEC §9.1, §9.8): each drag of it is
// cut, and its gesture ends, reported when report.
func (h *Host) cancelPointer(s *Surface, report bool) {
	if h.pointer.start.surface == s {
		h.pointer.start = pointerLocation{}
		h.pointer.aux, h.pointer.click = nil, nil
	}
	drags := []*drag{h.drag}
	for _, f := range slices.Sorted(maps.Keys(h.fingers)) {
		drags = append(drags, h.fingers[f])
	}
	for _, d := range drags {
		if d == nil || d.s != s {
			continue
		}
		if report {
			h.cutDrag(d)
		} else {
			h.dropDrag(d)
		}
	}
	if g := h.gesture; g != nil && g.s == s {
		h.gesture = nil
		if report {
			h.sendGesture(g, hotty.EventGestureEnd, g.last)
		}
	}
}

// PointerDown presses a button on the named element at a surface cell.
// An empty id points to the body. PointerUp releases the same button,
// possibly over another element or with different modifiers.
func (h *Host) PointerDown(surface, id string, button, c, r int, keys ...string) error {
	return h.pointerDownStep(surface, id, button, c, r, nil, keys)
}

// PointerDownStep is PointerDown with the pointer at step x, y of the
// element it names: a press there carries it (SPEC §9, Steps).
func (h *Host) PointerDownStep(surface, id string, button, c, r, x, y int, keys ...string) error {
	return h.pointerDownStep(surface, id, button, c, r, &[2]int{x, y}, keys)
}

func (h *Host) pointerDownStep(surface, id string, button, c, r int, step *[2]int, keys []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, err := h.pointerTarget(surface, id, c, r)
	if err != nil {
		return err
	}
	at.step = step
	h.pointerDown(at, button, keys)
	return nil
}

func (h *Host) pointerDown(at pointerLocation, button int, keys []string) {
	h.moveOut() // before the press's own events
	p := &h.pointer
	kind := h.pointerKind()
	h.pointed(kind)
	if h.pointerHeld() {
		if p.down == nil {
			p.down = make(map[int]bool)
			p.button = -1 // an explicit DragStart owns the pointer
		}
		p.down[button] = true
		return
	}
	*p = pointerGesture{down: map[int]bool{button: true}, button: button, start: at, mods: modBits(keys), kind: kind}
	p.alt = h.alt1(keys)
	s, el := at.surface, at.element
	if p.alt {
		return
	}
	if s == nil {
		if button == hotty.ButtonPrimary && h.keyboard != nil {
			h.blur(h.keyboard)
		}
		return
	}
	if button == hotty.ButtonPrimary {
		if a := closest(el, hyperlink); a != nil {
			p.click = a
			return
		}
		if s.press {
			h.pressAt(s, el, p.mods, kind, at.step)
		}
		p.click = closest(el, reportsClick)
		h.drag = h.startDrag(s, closest(el, listens("drag")), button, at.Col, at.Row, 0, 0, p.mods, kind, nil)
		h.pointerFocus(s, el)
		return
	}
	if p.mods&hotty.ModShift != 0 {
		return
	}
	p.aux = h.auxTarget(el, button)
	if button == hotty.ButtonSecondary && p.aux == nil {
		h.contextMenuAt(at, p.mods, kind)
	}
}

// PointerMove moves the pointer onto a named element at a cell. Use an
// empty surface to move onto the terminal. For an auxiliary press, the
// test supplies pastSlop once the movement exceeds the drag threshold.
func (h *Host) PointerMove(surface, id string, c, r int, pastSlop bool, keys ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, err := h.pointerTarget(surface, id, c, r)
	if err != nil {
		return err
	}
	h.pointerMove(at, pastSlop, keys)
	return nil
}

func (h *Host) pointerMove(at pointerLocation, pastSlop bool, keys []string) {
	p := &h.pointer
	if d := h.drag; d != nil {
		h.movePointerDrag(at, d, keys)
		return
	}
	if !h.pointerHeld() {
		h.hoverAt(at.surface, at.id(), at.Col, at.Row)
		h.moveAt(at, keys)
		return
	}
	if p.aux != nil && pastSlop && listens("drag")(p.aux) {
		var step [2]int
		if p.start.step != nil {
			step = *p.start.step
		}
		h.drag = h.startDrag(p.start.surface, p.aux, p.button, p.start.Col, p.start.Row, step[0], step[1], p.mods, p.kind, nil)
		if d := h.drag; d != nil {
			p.aux = nil
			h.movePointerDrag(at, d, keys)
		}
	}
}

func (h *Host) movePointerDrag(at pointerLocation, d *drag, keys []string) {
	x, y, tx, ty := at.dragSteps(d)
	_ = h.dragMove(d, dragTarget(at, d.s), at.Col, at.Row, x, y, tx, ty, keys)
}

func (at pointerLocation) dragSteps(d *drag) (x, y, tx, ty int) {
	x, y, tx, ty = d.x, d.y, d.tx, d.ty
	if at.surface == d.s && at.step != nil {
		if at.element == d.start {
			x, y = at.step[0], at.step[1]
		}
		if listens("drop")(at.element) {
			tx, ty = at.step[0], at.step[1]
		}
	}
	return
}

// PointerUp releases a button at the supplied location. Use an empty
// surface if the release is over the terminal.
func (h *Host) PointerUp(surface, id string, button, c, r int, keys ...string) error {
	return h.pointerUpStep(surface, id, button, c, r, nil, keys)
}

// PointerUpStep is PointerUp with the pointer at step x, y of the element
// it names: a click or an auxclick there carries it (SPEC §9, Steps).
func (h *Host) PointerUpStep(surface, id string, button, c, r, x, y int, keys ...string) error {
	return h.pointerUpStep(surface, id, button, c, r, &[2]int{x, y}, keys)
}

func (h *Host) pointerUpStep(surface, id string, button, c, r int, step *[2]int, keys []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, err := h.pointerTarget(surface, id, c, r)
	if err != nil && !errors.Is(err, ErrDetached) && !errors.Is(err, ErrNotPlaced) && !errors.Is(err, ErrNoSurface) {
		return err
	}
	at.step = step
	h.pointerUp(at, button, 1, keys)
	return nil
}

func (h *Host) pointerUp(at pointerLocation, button, count int, keys []string) {
	p := &h.pointer
	if !p.down[button] {
		return
	}
	delete(p.down, button)
	if p.button == button {
		switch {
		case h.drag != nil:
			d := h.drag
			x, y, tx, ty := at.dragSteps(d)
			_ = h.finishDrag(d, dragTarget(at, d.s), at.Col, at.Row, x, y, tx, ty, count, keys)
		case at.surface == nil || at.surface != p.start.surface:
		case p.aux != nil:
			if p.aux == h.auxTarget(at.element, button) {
				h.auxClickAt(at, p.aux, button, modBits(keys))
			}
		case p.click != nil && p.click == closest(at.element, reportsClick):
			if hyperlink(p.click) {
				if u := at.surface.resolve(p.click); u != "" {
					h.opened = append(h.opened, u)
				}
			} else {
				_ = h.reportClick(at.surface, p.click, count, modBits(keys), p.kind, at.element, at.step)
			}
		}
		p.button = -1
		p.aux, p.click = nil, nil
	}
	if !h.pointerHeld() {
		if !p.alt {
			h.hoverAt(at.surface, at.id(), at.Col, at.Row)
		}
		h.pointer = pointerGesture{}
	}
}

func (at pointerLocation) id() string {
	n := closest(at.element, func(n *html.Node) bool { id, _ := attr(n, "id"); return id != "" })
	if n == nil {
		return ""
	}
	id, _ := attr(n, "id")
	return id
}

func dragTarget(at pointerLocation, surface *Surface) string {
	if at.surface != surface {
		return ""
	}
	return at.id()
}

func (h *Host) pointerTarget(surface, id string, c, r int) (pointerLocation, error) {
	at := pointerLocation{Cell: hotty.Cell{Col: c, Row: r}}
	if surface == "" {
		return at, nil
	}
	s, err := h.target(surface)
	if err != nil {
		return at, err
	}
	if s.detached {
		return at, ErrDetached
	}
	at.surface = s
	if id == "" {
		at.element = find(s.doc, func(n *html.Node) bool { return n.DataAtom == atom.Body })
		return at, nil
	}
	at.element, err = h.element(s, id)
	return at, err
}

// ContextMenu plays a secondary-button menu gesture at cell c, r, by the
// pointer the test uses (UsePointer): a mouse's secondary button, a pen's
// barrel, a touch's long press. Key plays the menu-key gesture.
func (h *Host) ContextMenu(surface, id string, c, r int, keys ...string) error {
	return h.contextMenuStep(surface, id, c, r, nil, keys)
}

// ContextMenuStep is ContextMenu with the pointer at step x, y of the
// element it names (SPEC §9, Steps).
func (h *Host) ContextMenuStep(surface, id string, c, r, x, y int, keys ...string) error {
	return h.contextMenuStep(surface, id, c, r, &[2]int{x, y}, keys)
}

func (h *Host) contextMenuStep(surface, id string, c, r int, step *[2]int, keys []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, err := h.pointerTarget(surface, id, c, r)
	if err != nil {
		return err
	}
	at.step = step
	h.pointed(h.pointerKind())
	if at.surface != nil && !h.pointerHeld() && !h.alt1(keys) && modBits(keys)&hotty.ModShift == 0 {
		h.contextMenuAt(at, modBits(keys), h.pointerKind())
	}
	return nil
}

func (h *Host) contextMenuAt(at pointerLocation, mods int, kind string) {
	n := closest(at.element, secondaryTarget)
	if n == nil || takesRightButton(n) || !listens("contextmenu")(n) {
		return
	}
	id, _ := attr(n, "id")
	h.send(hotty.EncodeEvent(hotty.Event{Surface: at.surface.name, Target: id, Kind: hotty.EventContextMenu,
		At: &at.Cell, Mods: mods, Pointer: kind, Step: h.stepOf(n, at.element, at.step)}))
}

// AuxClick plays another button's press and release at the same location.
// Use PointerDown and PointerUp when the location or modifiers change.
func (h *Host) AuxClick(surface, id string, button, c, r int, keys ...string) error {
	return h.auxClickStep(surface, id, button, c, r, nil, keys)
}

// AuxClickStep is AuxClick with the pointer at step x, y of the element it
// names (SPEC §9, Steps).
func (h *Host) AuxClickStep(surface, id string, button, c, r, x, y int, keys ...string) error {
	return h.auxClickStep(surface, id, button, c, r, &[2]int{x, y}, keys)
}

func (h *Host) auxClickStep(surface, id string, button, c, r int, step *[2]int, keys []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, err := h.pointerTarget(surface, id, c, r)
	if err != nil {
		return err
	}
	at.step = step
	h.pointed(h.pointerKind())
	if at.surface == nil || h.pointerHeld() || h.alt1(keys) || modBits(keys)&hotty.ModShift != 0 {
		return nil
	}
	if n := h.auxTarget(at.element, button); n != nil {
		h.auxClickAt(at, n, button, modBits(keys))
	}
	return nil
}

func (h *Host) auxClickAt(at pointerLocation, n *html.Node, button, mods int) {
	id, _ := attr(n, "id")
	value, hasValue := attr(n, "value")
	ev := hotty.Event{Surface: at.surface.name, Target: id, Kind: hotty.EventAuxClick, Button: button,
		At: &at.Cell, Mods: mods, Value: value, HasValue: hasValue, Step: h.stepOf(n, at.element, at.step)}
	if n.DataAtom == atom.A {
		if href, ok := attr(n, "href"); ok {
			ev.Link = &hotty.Link{Href: href, URL: at.surface.resolve(n)}
		}
	}
	h.send(hotty.EncodeEvent(ev))
}

// stepOf is the pointer's step in t, the element an event's t names, for a
// click, a press, an auxclick or a contextmenu (SPEC §9, Steps): where the
// step was measured in t itself (in), t has data-steps, and the session
// speaks 0.11; nil for none.
func (h *Host) stepOf(t, in *html.Node, step *[2]int) *hotty.Step {
	if t == nil || t != in || step == nil || !h.paces() {
		return nil
	}
	x, y, hasX, hasY := placeSteps(steps(t), step[0], step[1])
	if !hasX && !hasY {
		return nil
	}
	return &hotty.Step{X: x, Y: y, HasX: hasX, HasY: hasY}
}

// withStep is detail with a step's x and y.
func withStep(detail map[string]any, st *hotty.Step) {
	if st == nil {
		return
	}
	if st.HasX {
		detail["x"] = st.X
	}
	if st.HasY {
		detail["y"] = st.Y
	}
}

func takesRightButton(n *html.Node) bool {
	return !hyperlink(n) && listens("rightbutton")(n)
}

func secondaryTarget(n *html.Node) bool {
	return takesRightButton(n) || listens("contextmenu")(n)
}

func (h *Host) auxTarget(el *html.Node, button int) *html.Node {
	if button <= hotty.ButtonPrimary || button == 5 {
		return nil
	}
	if button == hotty.ButtonSecondary {
		if n := closest(el, secondaryTarget); n != nil && takesRightButton(n) {
			return n
		}
		return nil
	}
	return closest(el, func(n *html.Node) bool { return !hyperlink(n) && listens("aux")(n) })
}

// moveAt says where the pointer is over the element with move in its
// data-on under it (SPEC §9.4): the nearest from the element under the
// pointer outward, none where it has no id. Leaving one says out. Only a
// 0.11 session with the feature hover hears it.
func (h *Host) moveAt(at pointerLocation, keys []string) {
	if !h.paces() || !h.hears(hotty.FeatureHover) {
		return
	}
	var on *html.Node
	id := ""
	if s := at.surface; s != nil && s.placed && !s.detached {
		if on = closest(at.element, listens("move")); on != nil {
			id, _ = attr(on, "id")
		}
	}
	if h.movingIn != at.surface || h.moving != id {
		h.moveOut()
	}
	if id == "" {
		return
	}
	h.moving, h.movingIn = id, at.surface
	m := map[string]any{"c": at.Col, "r": at.Row, "pointer": h.pointerKind()}
	if mods := modBits(keys); mods != 0 {
		m["mods"] = mods
	}
	if n := steps(on); at.step != nil && on == at.element {
		if n[0] > 0 {
			m["x"] = min(at.step[0], n[0])
		}
		if n[1] > 0 {
			m["y"] = min(at.step[1], n[1])
		}
	}
	h.event(at.surface, hotty.EventMove, id, m)
}

// moveOut tells the element the pointer was moving over that it left.
func (h *Host) moveOut() {
	if s, id := h.movingIn, h.moving; s != nil {
		h.moving, h.movingIn = "", nil
		if s.placed && !s.detached {
			h.event(s, hotty.EventMove, id, map[string]bool{"out": true})
		}
	}
}
