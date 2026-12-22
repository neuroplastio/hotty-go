package hottytest

import (
	"errors"
	"math"
	"slices"

	"neuroplast.io/hotty-go"
)

// --- input over cells (SPEC §9.13) -------------------------------------------
//
// The input here is synthetic, a call for each thing the user does, and
// stands in for what a real host does over time:
//   - This host has no layout, so it puts no surface or stage over the
//     cells: its zones take input on cells outside every surface, and the
//     precedence of a surface that asks for the pointer, or a stage that
//     appears under a captured wheel, is a real host's to test.
//   - It keeps no clock. ZoneWheel is one wheel event, hit-tested on its
//     own: it does not group unphased wheels into a stream ended by 150 ms of
//     quiet (SPEC §9.11), so a stream's capture and its silent rest after the
//     area stops taking it are a real host's to test. ZonePad is a phased
//     stream: its end and cancel are the platform's, and PhaseMomentum stands
//     for the momentum after it, drained after a stream a zone took or a
//     wheel one did.
//   - It models no terminal focus: ZoneCancel stands for a focus loss or a
//     platform's cancel.

// ErrNoZones is a zone input refused because nothing is down or under way to
// take it.
var ErrNoZones = errors.New("hottytest: no such input in progress")

// The phases of a touchpad's direct scrolling and pinch, as a platform
// reports them (ZonePad, ZonePinch).
const (
	PhaseBegin    = "begin"
	PhaseUpdate   = "update"
	PhaseEnd      = "end"
	PhaseCancel   = "cancel"
	PhaseMomentum = "momentum"
)

// zoneSeq is a swipe or a gesture a zone owns, from its start to its end:
// its zone, where it began and where it is.
type zoneSeq struct {
	kind    string // "swipe" or "gesture"
	id      string // the zone
	screen  int    // the screen it began on
	pointer string
	c, r    int // a swipe's start cell, a gesture's centre cell now
	// A swipe's translation, a gesture's transform now, and where its
	// centre began, in CSS pixels from the screen's top left.
	tr      hotty.Vec2
	scale   float64
	rot     float64
	origin  hotty.Vec2
	centre  hotty.Vec2
	fingers int
}

// zoneFinger is a finger on the cells.
type zoneFinger struct {
	start, at hotty.Cell
	keys      []string
	moved     bool // past the tap slop
	drained   bool // what it does from now on reaches nothing
}

// zoneState is the host's input over cells: the program's zones, whether it
// has the terminal report the mouse, the fingers down, and the sequence a
// zone owns.
type zoneState struct {
	lists   [2][]hotty.Zone
	mouse   map[int]bool // the mouse modes the program set (?9, ?1000, ?1002, ?1003)
	fingers map[int]*zoneFinger
	seq     *zoneSeq
	pad     string // "taken" while a touchpad's scrolling a zone took is down, "drain" after it until the next begin
	wheel   bool   // the last wheel was a zone's: its momentum is drained
}

// zonesNegotiated reports whether the session has zones: the program asked,
// and the host answered in 0.13 with the feature (SPEC §9.13).
func (h *Host) zonesNegotiated() bool {
	return h.queried && h.version == hotty.Version && h.hears(hotty.FeatureZones)
}

// zonesLive reports whether the zones of the screen take input: negotiated,
// and while the program has the terminal report the mouse's buttons (SPEC
// §9.6).
func (h *Host) zonesLive() bool {
	return h.zonesNegotiated() && len(h.zs.mouse) > 0
}

// zonesCommand takes an a=zones: EINVAL without negotiation or for a bad
// list, which changes nothing; otherwise the screen's list, which cuts a
// sequence whose zone no longer takes it.
func (h *Host) zonesCommand(m hotty.Message) (code, detail string) {
	if !h.zonesNegotiated() {
		return hotty.EINVAL, "zones are not negotiated"
	}
	zones, err := hotty.ZonesOf(m)
	if e := (*hotty.Error)(nil); errors.As(err, &e) {
		return e.Code, e.Detail
	}
	h.zs.lists[h.screen()] = zones
	if s := h.zs.seq; s != nil && s.screen == h.screen() && !h.zoneTakes(s.id, s.kind) {
		h.cutZone()
	}
	return "", ""
}

// zoneTakes reports whether the screen's zone id asks for kind.
func (h *Host) zoneTakes(id, kind string) bool {
	for _, z := range h.zs.lists[h.screen()] {
		if z.ID == id {
			return kind == "swipe" && z.Swipe || kind == "gesture" && z.Gesture
		}
	}
	return false
}

// zoneAt is the id of the last zone of the screen over cell that asks for
// kind ("swipe", "gesture", or "wheel" with mods), "" for none or while the
// zones take nothing.
func (h *Host) zoneAt(cell hotty.Cell, kind string, mods int) string {
	if !h.zonesLive() {
		return ""
	}
	list := h.zs.lists[h.screen()]
	for i := len(list) - 1; i >= 0; i-- {
		z := list[i]
		if cell.Col < z.C || cell.Row < z.R || cell.Col-z.C >= z.W || cell.Row-z.R >= z.H {
			continue
		}
		switch {
		case kind == "swipe" && z.Swipe, kind == "gesture" && z.Gesture, kind == "wheel" && slices.Contains(z.Wheel, mods):
			return z.ID
		}
	}
	return ""
}

// zoneMouse follows the program's DECSET and DECRST of the mouse's modes;
// the last one off cuts a sequence (SPEC §9.13, Capture).
func (h *Host) zoneMouse(mode int, on bool) {
	switch mode {
	case 9, 1000, 1002, 1003:
	default:
		return
	}
	if h.zs.mouse == nil {
		h.zs.mouse = map[int]bool{}
	}
	if on {
		h.zs.mouse[mode] = true
		return
	}
	delete(h.zs.mouse, mode)
	if len(h.zs.mouse) == 0 {
		h.cutZone()
	}
}

// zoneScreen is the screen changing: leaving the alternate screen drops its
// zones, and a sequence in progress is cut (SPEC §9.13).
func (h *Host) zoneScreen(leaving bool) {
	h.cutZone()
	if leaving {
		h.zs.lists[1] = nil
	}
}

// zoneReset is RIS: both screens' zones go, and the input in progress is
// discarded with no event (SPEC §9.13).
func (h *Host) zoneReset() {
	h.zs = zoneState{}
}

// zoneSession is the session changing: without zones negotiated, both
// lists go, and a sequence in progress is cut.
func (h *Host) zoneSession() {
	if !h.zonesNegotiated() {
		h.cutZone()
		h.zs.lists = [2][]hotty.Zone{}
	}
}

// cutZone ends the sequence a zone owns with cut, once, and drains the rest
// of its input: the fingers down and a touchpad's scrolling.
func (h *Host) cutZone() {
	s := h.zs.seq
	if s == nil {
		return
	}
	h.zs.seq = nil
	for _, f := range h.zs.fingers {
		f.drained = true
	}
	if h.zs.pad == "taken" {
		h.zs.pad = "drain"
	}
	h.sendZone(s, s.kind+"end", true)
}

// ZoneCancel is the platform cancelling the input in progress, or the
// terminal losing focus: the sequence a zone owns ends cut (SPEC §9.13).
func (h *Host) ZoneCancel() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cutZone()
}

// Zones are the zones the program keeps on the screen it is on (a=zones,
// SPEC §9.13), as it listed them: nil when it has none.
func (h *Host) Zones() []hotty.Zone {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.zs.lists[h.screen()])
}

// cellPx is the middle of a cell, in CSS pixels from the screen's top left.
func (h *Host) cellPx(c hotty.Cell) hotty.Vec2 {
	cell := h.caps.CellCSS
	return hotty.Vec2{X: (float64(c.Col) + 0.5) * cell.W, Y: (float64(c.Row) + 0.5) * cell.H}
}

// pxCell is the cell under a point in CSS pixels from the screen's top left.
func (h *Host) pxCell(p hotty.Vec2) hotty.Cell {
	cell := h.caps.CellCSS
	return hotty.Cell{Col: int(math.Floor(p.X / cell.W)), Row: int(math.Floor(p.Y / cell.H))}
}

// sendZone sends one of a sequence's events: kind is its start, its change
// or its end.
func (h *Host) sendZone(s *zoneSeq, kind string, cut bool) {
	e := hotty.Event{Kind: kind, Target: s.id}
	switch s.kind {
	case "swipe":
		c, r, tr := s.c, s.r, s.tr
		e.C, e.R, e.Pointer, e.Translation = &c, &r, s.pointer, &tr
	default:
		e.Gesture = &hotty.Gesture{Col: s.c, Row: s.r, Scale: s.scale, Rotation: s.rot, Fingers: s.fingers}
		switch kind {
		case hotty.EventGestureStart:
			e.Pointer = s.pointer
		case hotty.EventGestureEnd:
			tr := hotty.Vec2{X: s.centre.X - s.origin.X, Y: s.centre.Y - s.origin.Y}
			origin := s.origin
			e.Translation, e.Origin = &tr, &origin
		}
	}
	e.Cut = cut
	h.send(hotty.EncodeEvent(e))
}

// --- fingers -------------------------------------------------------------------

// ZoneTouchDown touches the screen's cell c, r with a finger, the modifier
// keys held, and returns the finger: the lowest number no finger down
// holds. It is the first input of a swipe or a gesture a zone may take
// (SPEC §9.13): a second finger while the first is still within the tap
// slop, both in one zone with gesture, makes a gesture once one moves.
// Nothing else comes of a touch here: the terminal's scrolling, taps and
// the program's mouse are not modelled.
func (h *Host) ZoneTouchDown(c, r int, keys ...string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pointed(hotty.PointerTouch)
	if h.zs.fingers == nil {
		h.zs.fingers = map[int]*zoneFinger{}
	}
	n := 0
	for h.zs.fingers[n] != nil {
		n++
	}
	at := hotty.Cell{Col: c, Row: r}
	f := &zoneFinger{start: at, at: at, keys: keys}
	// A finger that comes down while a zone owns another's input reaches
	// nothing but a gesture's second finger, below.
	if h.zs.seq != nil {
		f.drained = true
	}
	if s := h.zs.seq; s != nil && s.kind == "swipe" && s.pointer == hotty.PointerTouch && len(h.zs.fingers) == 1 {
		// A gesture takes over from a swipe: the swipe is cut first.
		first := h.firstFinger()
		if id := h.zoneAt(first.start, "gesture", 0); id != "" && id == h.zoneAt(at, "gesture", 0) {
			h.cutZone()
			first.drained, f.drained = false, false
			first.start, first.moved = first.at, false
		}
	}
	// A second finger makes a gesture only while the first is within the
	// slop; a third reaches nothing.
	if first := h.firstFinger(); len(h.zs.fingers) == 1 && first.moved && h.zs.seq == nil || len(h.zs.fingers) > 1 {
		f.drained = true
	}
	h.zs.fingers[n] = f
	return n
}

// firstFinger is the one finger down.
func (h *Host) firstFinger() *zoneFinger {
	for _, f := range h.zs.fingers {
		return f
	}
	return nil
}

// ZoneTouchMove moves the finger to the screen's cell c, r. Past the tap
// slop, which any cell is, a single unmodified finger that began in a zone
// with swipe swipes it, and two fingers that began in one zone with gesture
// pinch it (SPEC §9.13); then each move reports the change.
func (h *Host) ZoneTouchMove(finger, c, r int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.zs.fingers[finger]
	if f == nil {
		return ErrNoZones
	}
	f.at = hotty.Cell{Col: c, Row: r}
	if f.drained {
		return nil
	}
	f.moved = f.moved || f.at != f.start
	s := h.zs.seq
	switch {
	case s == nil && len(h.zs.fingers) >= 2:
		h.startTouchGesture()
	case s == nil && len(h.zs.fingers) == 1 && f.moved && len(f.keys) == 0:
		id := h.zoneAt(f.start, "swipe", 0)
		if id == "" {
			f.drained = true // the ordinary path keeps it
			return nil
		}
		s = &zoneSeq{kind: "swipe", id: id, screen: h.screen(), pointer: hotty.PointerTouch, c: f.start.Col, r: f.start.Row}
		h.zs.seq = s
		h.sendZone(s, hotty.EventSwipeStart, false)
		h.moveSwipe(s, f)
	case s != nil && s.kind == "swipe":
		h.moveSwipe(s, f)
	case s != nil && s.kind == "gesture":
		h.moveTouchGesture(s)
	}
	return nil
}

// moveSwipe reports a finger's swipe where it changed.
func (h *Host) moveSwipe(s *zoneSeq, f *zoneFinger) {
	a, b := h.cellPx(f.start), h.cellPx(f.at)
	tr := hotty.Vec2{X: b.X - a.X, Y: b.Y - a.Y}
	if tr != s.tr {
		s.tr = tr
		h.sendZone(s, hotty.EventSwipe, false)
	}
}

// twoFingers are the two fingers down, lower number first.
func (h *Host) twoFingers() (a, b *zoneFinger) {
	for _, n := range slices.Sorted(func(yield func(int) bool) {
		for n := range h.zs.fingers {
			if !yield(n) {
				return
			}
		}
	}) {
		if h.zs.fingers[n].drained {
			continue
		}
		if a == nil {
			a = h.zs.fingers[n]
		} else {
			b = h.zs.fingers[n]
		}
	}
	return a, b
}

// startTouchGesture starts a gesture of two fingers that began in one zone
// with gesture, once one is past the slop: at their first centre, then its
// change since.
func (h *Host) startTouchGesture() {
	a, b := h.twoFingers()
	if a == nil || b == nil || !a.moved && !b.moved {
		return
	}
	id := h.zoneAt(a.start, "gesture", 0)
	if id == "" || id != h.zoneAt(b.start, "gesture", 0) {
		a.drained, b.drained = true, true
		return
	}
	pa, pb := h.cellPx(a.start), h.cellPx(b.start)
	origin := hotty.Vec2{X: (pa.X + pb.X) / 2, Y: (pa.Y + pb.Y) / 2}
	start := h.pxCell(origin)
	s := &zoneSeq{kind: "gesture", id: id, screen: h.screen(), pointer: hotty.PointerTouch, c: start.Col, r: start.Row,
		scale: 1, origin: origin, centre: origin, fingers: 2}
	h.zs.seq = s
	h.sendZone(s, hotty.EventGestureStart, false)
	h.moveTouchGesture(s)
}

// moveTouchGesture reports the two fingers' transform since they began, and
// their centre now, where it changed.
func (h *Host) moveTouchGesture(s *zoneSeq) {
	a, b := h.twoFingers()
	if a == nil || b == nil {
		return
	}
	a0, b0, a1, b1 := h.cellPx(a.start), h.cellPx(b.start), h.cellPx(a.at), h.cellPx(b.at)
	d0, d1 := math.Hypot(b0.X-a0.X, b0.Y-a0.Y), math.Hypot(b1.X-a1.X, b1.Y-a1.Y)
	scale := 1.0
	if d0 > 0 {
		scale = d1 / d0
	}
	rot := (math.Atan2(b1.Y-a1.Y, b1.X-a1.X) - math.Atan2(b0.Y-a0.Y, b0.X-a0.X)) * 180 / math.Pi
	centre := hotty.Vec2{X: (a1.X + b1.X) / 2, Y: (a1.Y + b1.Y) / 2}
	cell := h.pxCell(centre)
	if scale == s.scale && rot == s.rot && centre == s.centre {
		return
	}
	s.scale, s.rot, s.centre, s.c, s.r = scale, rot, centre, cell.Col, cell.Row
	h.sendZone(s, hotty.EventGesture, false)
}

// ZoneTouchUp lifts the finger: a swipe it made ends, and a gesture ends
// with fewer than two fingers left (SPEC §9.13). A finger whose input was
// cut reaches nothing.
func (h *Host) ZoneTouchUp(finger int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.zs.fingers[finger]
	if f == nil {
		return ErrNoZones
	}
	delete(h.zs.fingers, finger)
	s := h.zs.seq
	if s == nil || f.drained || s.pointer != hotty.PointerTouch {
		return nil
	}
	h.zs.seq = nil
	h.sendZone(s, s.kind+"end", false)
	for _, other := range h.zs.fingers {
		other.drained = true
	}
	return nil
}

// --- the wheel, a touchpad's scrolling and pinch -------------------------------

// ZoneWheel turns the wheel over the screen's cell w.Col, w.Row with the
// modifier keys held (SPEC §9.13): the last zone there whose Wheel has
// exactly those modifiers takes it, as a wheel event with no surface.
// ErrNoReport where none does: the wheel goes on to the terminal, as an
// unmodified wheel always does. Each call is a single event, hit-tested on
// its own: this host groups no wheels into a stream (see above).
func (h *Host) ZoneWheel(w hotty.Wheel, keys ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.zoneWheel(w, keys)
}

func (h *Host) zoneWheel(w hotty.Wheel, keys []string) error {
	h.pointed(hotty.PointerMouse)
	mods := modBits(keys)
	id := ""
	if mods != 0 {
		id = h.zoneAt(hotty.Cell{Col: w.Col, Row: w.Row}, "wheel", mods)
	}
	h.zs.wheel = id != ""
	if id == "" {
		return ErrNoReport
	}
	w.X, w.Y, w.HasX, w.HasY = 0, 0, false, false
	h.send(hotty.EncodeEvent(hotty.Event{Kind: hotty.EventWheel, Target: id, Mods: mods, Pointer: hotty.PointerMouse, Wheel: &w}))
	return nil
}

// ZonePad is a touchpad's direct scrolling over the screen's cell w.Col,
// w.Row by w.DX and w.DY, in the phase given (SPEC §9.13). On a host with
// FeaturePadSwipe, an unmodified stream that begins in a zone with swipe is
// its swipe, the content's motion its translation, from PhaseBegin to
// PhaseEnd, or cut at PhaseCancel; PhaseMomentum after a stream a zone took,
// or a wheel one did, is drained. Any other phase is the wheel's (ZoneWheel),
// as a host without the feature takes every one: ErrNoReport where it goes
// on to the terminal.
func (h *Host) ZonePad(phase string, w hotty.Wheel, keys ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case phase == PhaseMomentum && (h.zs.pad == "drain" || h.zs.wheel):
		return nil
	case phase == PhaseBegin:
		h.zs.pad = ""
		if len(keys) == 0 && h.hears(hotty.FeaturePadSwipe) && h.zs.seq == nil {
			at := hotty.Cell{Col: w.Col, Row: w.Row}
			if id := h.zoneAt(at, "swipe", 0); id != "" {
				h.pointed(hotty.PointerMouse)
				s := &zoneSeq{kind: "swipe", id: id, screen: h.screen(), pointer: hotty.PointerMouse, c: at.Col, r: at.Row}
				h.zs.seq, h.zs.pad = s, "taken"
				h.sendZone(s, hotty.EventSwipeStart, false)
				h.padMove(s, w)
				return nil
			}
		}
	case h.zs.pad == "drain":
		if phase == PhaseEnd || phase == PhaseCancel {
			h.zs.pad = ""
		}
		return nil
	case h.zs.pad == "taken":
		s := h.zs.seq
		switch phase {
		case PhaseUpdate:
			h.padMove(s, w)
		case PhaseEnd:
			s.tr.X -= w.DX
			s.tr.Y -= w.DY
			h.zs.seq, h.zs.pad = nil, "drain"
			h.sendZone(s, hotty.EventSwipeEnd, false)
		case PhaseCancel:
			h.cutZone()
		}
		return nil
	}
	return h.zoneWheel(w, keys)
}

// padMove reports a touchpad's swipe moved by a scroll of w: the content's
// motion, the scroll's opposite.
func (h *Host) padMove(s *zoneSeq, w hotty.Wheel) {
	if w.DX == 0 && w.DY == 0 {
		return
	}
	s.tr.X -= w.DX
	s.tr.Y -= w.DY
	h.sendZone(s, hotty.EventSwipe, false)
}

// ZonePinch is a touchpad's pinch with the pointer over the screen's cell
// g.Col, g.Row, in the phase given (SPEC §9.13): from PhaseBegin, where the
// last zone there with gesture takes it, with the modifier keys held, to
// PhaseEnd, or cut at PhaseCancel. PhaseUpdate gives the transform since the
// begin, g.Scale and g.Rotation; the cell stays the pointer's. ErrNoReport
// where no zone takes it.
func (h *Host) ZonePinch(phase string, g hotty.Gesture, keys ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.zs.seq
	switch phase {
	case PhaseBegin:
		h.pointed(hotty.PointerMouse)
		at := hotty.Cell{Col: g.Col, Row: g.Row}
		id := h.zoneAt(at, "gesture", 0)
		if id == "" || s != nil {
			return ErrNoReport
		}
		centre := h.cellPx(at)
		s = &zoneSeq{kind: "gesture", id: id, screen: h.screen(), pointer: hotty.PointerMouse, c: at.Col, r: at.Row,
			scale: 1, origin: centre, centre: centre, fingers: 2}
		h.zs.seq = s
		e := hotty.Event{Kind: hotty.EventGestureStart, Target: id, Mods: modBits(keys), Pointer: hotty.PointerMouse,
			Gesture: &hotty.Gesture{Col: at.Col, Row: at.Row, Scale: 1, Fingers: 2}}
		h.send(hotty.EncodeEvent(e))
		return nil
	}
	if s == nil || s.kind != "gesture" || s.pointer != hotty.PointerMouse {
		return ErrNoReport
	}
	switch phase {
	case PhaseUpdate:
		if g.Scale != s.scale || g.Rotation != s.rot {
			s.scale, s.rot = g.Scale, g.Rotation
			h.sendZone(s, hotty.EventGesture, false)
		}
	case PhaseEnd:
		h.zs.seq = nil
		h.sendZone(s, hotty.EventGestureEnd, false)
	case PhaseCancel:
		h.cutZone()
	}
	return nil
}
