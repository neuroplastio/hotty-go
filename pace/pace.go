// Package pace paces a surface's frequent events by the program's answers,
// as a host does for a surface placed with pace=1 (SPEC §9.10). While a
// surface has its window of rounds out, its next drag, move, wheel,
// gesture, hover, caret, view, fit, input and scrollsnapchanging are held,
// and merged, until a command to the surface carries an ack that covers a
// round (a=ready when nothing changed). The terminal's stream, the events
// with no surface, is paced the same way after an a=edit with pace=1: its
// held kind is a repeated command, merged with Times. Every other event,
// and anything the host writes to the program's input (Flush), sends what
// is held first, for every surface and the stream, so a merged event never
// jumps one.
//
// The pacer counts the events it sends each surface, and the stream, as
// the program's acks count them: every event with the surface's s from
// the a=doc that creates it, paced or not, a merged event as one. So it
// sees every event the host sends (Pace) and every command the program
// sends (Command).
//
// Drags merge per element and finger: coalesced, the last step; precise
// (path beside drag in the element's data-on), every step since the last
// sent, in Drag.Points, with MS the milliseconds since the drag's
// dragstart. A dragend carries the steps since the last sent.
//
// On a far link one round out bounds the input rate by the round trip, so
// a surface keeps up to a window of rounds out (Window, HOST.md §6).
// Locally, or for a program slower than its link, that is one.
//
// The time is always passed in: nothing here reads the clock. A caller
// calls Pace with the host's events as they come; with none right after each
// Command, which may release what was held; and with none at Next, when held
// events may go without an answer.
package pace

import (
	"math"
	"slices"
	"time"

	"neuroplast.io/hotty-go"
)

// DefaultFrame is a frame at 60 Hz, the frame of a Pacer whose Frame is 0.
const DefaultFrame = time.Second / 60

// held are the kinds a paced surface holds while its window is full. A
// hover and a move with Out are never held.
var held = [...]string{
	hotty.EventDrag, hotty.EventMove, hotty.EventWheel, hotty.EventGesture,
	hotty.EventHover, hotty.EventCaret, hotty.EventView, hotty.EventFit,
	hotty.EventInput, hotty.EventScrollSnapChanging,
}

// isHeld reports whether e is of a held kind: on a surface, one of held;
// on the stream, a repeated command.
func isHeld(e hotty.Event, repeat bool) bool {
	switch {
	case e.Surface == "":
		return e.Kind == hotty.EventCommand && e.Command != nil && repeat
	case e.Kind == hotty.EventHover && e.Hover != nil && e.Hover.Out,
		e.Kind == hotty.EventMove && e.Move != nil && e.Move.Out:
		return false
	}
	return slices.Contains(held[:], e.Kind)
}

// Meta is what the device said of the input under way: its event time in
// ms, on a clock of the platform's, a pen's pressure, and whether a key is
// a held key's repeat. With a dragstart, Press is when the drag's press
// (a touch's touch-down) was: on the platform's clock in PressTime where
// it timed it, and on the pacer's in PressedAt, zero for now. A precise
// drag's MS count from it.
type Meta struct {
	Time        uint32
	HasTime     bool
	Pressure    float64
	HasPressure bool
	Repeat      bool

	PressTime    uint32
	HasPressTime bool
	PressedAt    time.Time
}

// start is when a drag started: on the pacer's clock, and on the device's.
type start struct {
	at        time.Time
	device    uint32
	hasDevice bool
}

type dragKey struct {
	surface, target string
	finger          int
}

type fingerKey struct {
	target string
	finger int
}

// Pacer paces the events of the surfaces placed with pace=1, and of the
// terminal's stream after an a=edit with pace=1. Its zero value is ready
// to use. It is not safe for concurrent use.
type Pacer struct {
	// Frame is how long a frame of the display shows: a surface sends at
	// most one round a frame while another is out. 0 is DefaultFrame.
	Frame time.Duration
	// Window, when above 0, is the most rounds a surface keeps out, as a
	// test host keeps it at one (SPEC §16).
	Window int

	// OnFlush, when set, is told of each flush: the events that went, how
	// many events they stand for, and how long the oldest was held. The
	// stream's surface is "".
	OnFlush func(surface string, events, merged int, hold time.Duration)
	// OnWindow, when set, is told when a surface's window changes, with
	// the latency and the program's pace it was set from.
	OnWindow func(surface string, w int, base, gap time.Duration)

	// surfaces are the paced ones, by name; the stream is "".
	surfaces map[string]*paced
	// counts are the events sent each surface, and the stream under "":
	// what an ack counts.
	counts map[string]int
	// starts are when each drag started, by surface, element and finger:
	// a precise step's MS counts from it.
	starts map[dragKey]start
	// released is what answers released, to go out first at the next Pace,
	// counted.
	released []hotty.Event
}

type paced struct {
	// win holds the rounds out that the program hasn't answered.
	win  Window
	held []heldEvent
	// since is when the oldest held event started waiting.
	since    time.Time
	hasSince bool
	// precise are the drags that are precise, by element and finger.
	precise map[fingerKey]bool
	// hovered is the t of the last hover sent, which a merged hover that
	// ends where it began does not repeat.
	hovered string
}

type heldEvent struct {
	event  hotty.Event
	finger int
	// merged is how many events it stands for.
	merged int
}

func (p *Pacer) frame() time.Duration {
	if p.Frame <= 0 {
		return DefaultFrame
	}
	return p.Frame
}

// Paced reports whether surface s is paced; "" is the terminal's stream.
func (p *Pacer) Paced(s string) bool {
	_, ok := p.surfaces[s]
	return ok
}

// Any reports whether there is anything to pace: a paced surface or
// stream, or released events still to go.
func (p *Pacer) Any() bool { return len(p.surfaces) > 0 || len(p.released) > 0 }

// Sent is how many events the pacer has sent surface s, "" for the stream:
// what the program's ack counts.
func (p *Pacer) Sent(s string) int { return p.counts[s] }

// Next is when the earliest surface holding events may send them without an
// answer, for a timer to call Pace(at, nil, …) at; false when none waits on
// time. Events already released go at the next Pace, so Next is now.
func (p *Pacer) Next(now time.Time) (time.Time, bool) {
	if len(p.released) > 0 {
		return now, true
	}
	frame := p.frame()
	var at time.Time
	ok := false
	for _, s := range p.surfaces {
		if len(s.held) == 0 {
			continue
		}
		if t, has := s.win.next(now, frame, p.Window); has && (!ok || t.Before(at)) {
			at, ok = t, true
		}
	}
	return at, ok
}

// Pass takes events already paced, to go out first at the next Pace.
func (p *Pacer) Pass(events []hotty.Event) {
	for _, e := range events {
		p.released = p.emit(p.released, e)
	}
}

// Command takes a command from the program at now. An a=doc that creates a
// surface starts its count, and an a=del forgets it; a placement's pace,
// and an a=edit's for the stream, turn pacing on or off. Its ack answers
// the rounds it covers, of the surface it names or of the stream, which
// releases what is held to the next Pace when the window has room.
func (p *Pacer) Command(now time.Time, m hotty.Message) {
	act := hotty.Get(m.Control, "a")
	surface, named := hotty.Lookup(m.Control, "s")
	switch {
	case act == "":
		return
	case act == "q":
		// The stream counts from each reply to a query.
		p.restart("")
		return
	case act == "del" && named:
		delete(p.counts, surface)
		delete(p.surfaces, surface)
		return
	case act == "del" && !hotty.Has(m.Control, "id"):
		// A Del with neither s nor id drops every surface; one of a
		// resource drops none.
		for s := range p.surfaces {
			if s != "" {
				delete(p.surfaces, s)
			}
		}
		stream, ok := p.counts[""]
		clear(p.counts)
		if ok {
			p.counts[""] = stream
		}
		return
	case act == "doc" && named:
		if _, ok := p.counts[surface]; !ok {
			p.restart(surface)
		}
	case act == "place" && named, act == "edit" && !named:
		v, ok := hotty.Lookup(m.Control, "pace")
		if act == "edit" {
			ok = true // an a=edit without pace turns it off
		}
		switch {
		case ok && v == "1":
			if p.surfaces == nil {
				p.surfaces = map[string]*paced{}
			}
			if p.surfaces[surface] == nil {
				p.surfaces[surface] = &paced{precise: map[fingerKey]bool{}}
			}
		case ok:
			if s := p.surfaces[surface]; s != nil {
				// What was held goes as one round that needs no answer.
				delete(p.surfaces, surface)
				p.released = p.flushAll(now, surface, s, p.released, false)
			}
			return
		}
	}
	ack, ok := hotty.AckOf(m)
	s := p.surfaces[surface]
	if !ok || s == nil {
		return
	}
	frame := p.frame()
	if w, changed := s.win.Answer(now, frame, ack, p.counts[surface]); changed && p.OnWindow != nil {
		p.OnWindow(surface, w, s.win.base(), s.win.gap)
	}
	if len(s.held) > 0 && s.win.room(now, frame, p.Window) {
		p.released = p.flushAll(now, surface, s, p.released, true)
	}
}

// Flush releases what every paced surface and the stream hold, at now, for
// what the host writes to the program's input that is no event: a key's
// bytes, a paste, a mouse report, which must not overtake them.
func (p *Pacer) Flush(now time.Time) []hotty.Event {
	out := p.released
	p.released = nil
	return p.flushEvery(now, out)
}

// restart starts surface's count again at 0, with its last ack 0 and no
// round out: a surface created, or the stream at a query's reply.
func (p *Pacer) restart(surface string) {
	p.count(surface, 0)
	if s := p.surfaces[surface]; s != nil {
		s.win.acked, s.win.sent = 0, nil
	}
}

func (p *Pacer) count(surface string, n int) {
	if p.counts == nil {
		p.counts = map[string]int{}
	}
	p.counts[surface] = n
}

// emit appends e to out, counting it.
func (p *Pacer) emit(out []hotty.Event, e hotty.Event) []hotty.Event {
	p.count(e.Surface, p.counts[e.Surface]+1)
	return append(out, e)
}

// Pace takes the events the host made, at now, and returns them paced:
// what a paced surface holds stays here until the program answers, or the
// window has room at a later Pace. precise reports whether an element of
// a surface asks for precise drags; nil is never. meta is what the device
// said of the input the events come from.
func (p *Pacer) Pace(now time.Time, events []hotty.Event, precise func(surface, target string) bool, meta Meta) []hotty.Event {
	out := p.released
	p.released = nil
	if len(p.surfaces) == 0 {
		for _, e := range events {
			out = p.emit(out, e)
		}
		return out
	}
	frame := p.frame()
	// What waited out a frame goes now, before anything newer.
	for _, name := range p.names() {
		s := p.surfaces[name]
		if len(s.held) > 0 && s.win.room(now, frame, p.Window) {
			out = p.flushAll(now, name, s, out, true)
		}
	}
	for _, e := range events {
		s := p.surfaces[e.Surface]
		if !isHeld(e, meta.Repeat) {
			// Anything not held goes after what every paced surface and the
			// stream hold, so that order is kept across them.
			out = p.flushEvery(now, out)
		}
		if s == nil {
			out = p.emit(out, e)
			continue
		}
		finger := -1
		if e.HasFinger {
			finger = e.Finger
		}
		dk := dragKey{e.Surface, e.Target, finger}
		fk := fingerKey{e.Target, finger}
		switch {
		case e.Kind == hotty.EventDragStart:
			if p.starts == nil {
				p.starts = map[dragKey]start{}
			}
			st := start{at: now, device: meta.Time, hasDevice: meta.HasTime}
			if !meta.PressedAt.IsZero() {
				st.at = meta.PressedAt
			}
			if meta.HasPressTime {
				st.device, st.hasDevice = meta.PressTime, true
			}
			p.starts[dk] = st
			if precise != nil && precise(e.Surface, e.Target) {
				s.precise[fk] = true
			}
		case e.Kind == hotty.EventDragEnd:
			st, hasStart := p.starts[dk]
			delete(p.starts, dk)
			if s.precise[fk] {
				delete(s.precise, fk)
				addPoint(&e, st, hasStart, now, meta)
			}
		case isHeld(e, meta.Repeat):
			if e.Kind == hotty.EventDrag && s.precise[fk] {
				st, hasStart := p.starts[dk]
				addPoint(&e, st, hasStart, now, meta)
			}
			if len(s.held) == 0 && s.win.room(now, frame, p.Window) {
				break
			}
			p.hold(now, s, e, finger)
			continue
		}
		out = p.emit(out, e)
		if e.Kind == hotty.EventHover {
			s.hovered = e.Target
		}
		s.win.Send(now, frame, p.Window, p.counts[e.Surface])
	}
	return out
}

// hold holds e on s: merged into the newest event held for its finger when
// that one is of its kind and element, with the same modifiers (SPEC
// §9.10), else after it.
func (p *Pacer) hold(now time.Time, s *paced, e hotty.Event, finger int) {
	for i := len(s.held) - 1; i >= 0; i-- {
		h := &s.held[i]
		if h.finger != finger {
			continue
		}
		if mergeable(h.event, e) {
			merge(&h.event, e)
			h.merged++
			return
		}
		break
	}
	if !s.hasSince {
		s.since, s.hasSince = now, true
	}
	s.held = append(s.held, heldEvent{event: e, finger: finger, merged: 1})
}

// mergeable reports whether next merges into h: the same kind and element
// with the same modifiers, a wheel of the same precision, a repeat of the
// same command and key; or a caret into its field's input.
func mergeable(h, next hotty.Event) bool {
	if h.Kind == hotty.EventInput && next.Kind == hotty.EventCaret {
		return h.Target == next.Target
	}
	if h.Kind == hotty.EventHover && next.Kind == hotty.EventHover {
		return true // a hover says a state, whatever its element
	}
	if h.Kind != next.Kind || h.Target != next.Target || h.Mods != next.Mods {
		return false
	}
	switch h.Kind {
	case hotty.EventWheel:
		return h.Wheel == nil || next.Wheel == nil || h.Wheel.Precise == next.Wheel.Precise
	case hotty.EventCommand:
		return h.Command != nil && next.Command != nil &&
			h.Command.Name == next.Command.Name && h.Command.Key == next.Command.Key
	}
	return true
}

func (p *Pacer) names() []string {
	names := make([]string, 0, len(p.surfaces))
	for name := range p.surfaces {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// flushEvery appends what every paced surface and the stream hold to out.
func (p *Pacer) flushEvery(now time.Time, out []hotty.Event) []hotty.Event {
	for _, name := range p.names() {
		if s := p.surfaces[name]; len(s.held) > 0 {
			out = p.flushAll(now, name, s, out, true)
		}
	}
	return out
}

// flushAll appends what s holds to out, in the order each first came, as
// a round out when out is true.
func (p *Pacer) flushAll(now time.Time, surface string, s *paced, out []hotty.Event, round bool) []hotty.Event {
	if len(s.held) == 0 {
		return out
	}
	var hold time.Duration
	if s.hasSince {
		hold = since(now, s.since)
	}
	s.hasSince = false
	merged, before := 0, len(out)
	for _, h := range s.held {
		merged += h.merged
		if h.event.Kind == hotty.EventHover {
			// Merged back to where the program last heard the pointer is
			// no news.
			if h.merged > 1 && h.event.Target == s.hovered {
				continue
			}
			s.hovered = h.event.Target
		}
		out = p.emit(out, h.event)
	}
	n := len(s.held)
	s.held = nil
	if round && len(out) > before {
		s.win.Send(now, p.frame(), p.Window, p.counts[surface])
	}
	if p.OnFlush != nil {
		p.OnFlush(surface, n, merged, hold)
	}
	return out
}

// addPoint puts a precise drag's step into e: Points with its X and Y, 0
// on an axis without steps, and the milliseconds since the drag's press,
// by the device's times where both have one, and Pressure with a pen's
// pressure.
func addPoint(e *hotty.Event, st start, hasStart bool, now time.Time, meta Meta) {
	if e.Drag == nil || !e.Drag.HasX && !e.Drag.HasY {
		return
	}
	var t int64
	switch {
	case hasStart && st.hasDevice && meta.HasTime:
		t = int64(meta.Time - st.device)
	case hasStart:
		t = since(now, st.at).Milliseconds()
	}
	d := *e.Drag
	d.Points = []hotty.Point{{X: d.X, Y: d.Y, MS: int(t)}}
	if meta.HasPressure {
		d.Pressure = []float64{meta.Pressure}
	}
	e.Drag, e.Detail = &d, nil
}

// merge merges next into h: a precise drag's steps add up, a wheel's moves
// sum, a command's times add up, a caret becomes its input's selection,
// and of everything else the last one stands. A merged event loses its
// Detail, so that hotty.EncodeEvent writes it from its fields.
func merge(h *hotty.Event, next hotty.Event) {
	switch {
	case h.Kind == hotty.EventInput && next.Kind == hotty.EventCaret:
		h.Sel, h.Detail = next.Sel, nil
	case h.Kind == hotty.EventDrag:
		if next.Drag == nil {
			*h = next
			return
		}
		var pts []hotty.Point
		var pr []float64
		if old := h.Drag; old != nil {
			if old.Points != nil {
				pts = append(slices.Clip(old.Points), next.Drag.Points...)
			}
			// Pressure goes with the steps only while every step has one.
			if old.Pressure != nil && next.Drag.Pressure != nil {
				pr = append(slices.Clip(old.Pressure), next.Drag.Pressure...)
			}
		}
		d := *next.Drag
		if pts != nil {
			d.Points = pts
		}
		d.Pressure = pr
		*h = next
		h.Drag, h.Detail = &d, nil
	case h.Kind == hotty.EventWheel:
		if next.Wheel == nil {
			*h = next
			return
		}
		w := *next.Wheel
		if h.Wheel != nil {
			w.DX += h.Wheel.DX
			w.DY += h.Wheel.DY
		}
		*h = next
		h.Wheel, h.Detail = &w, nil
	case h.Kind == hotty.EventCommand && h.Command != nil && next.Command != nil:
		c := *next.Command
		c.Times = max(h.Command.Times, 1) + max(c.Times, 1)
		*h = next
		h.Command, h.Detail = &c, nil
	default:
		*h = next
	}
}

// since is now - at, never negative.
func since(now, at time.Time) time.Duration {
	return max(now.Sub(at), 0)
}

// Window is the rounds a surface has out, and how many it may have
// (HOST.md §6).
//
// Each round ends at a count of the surface's events, and an answer's ack
// answers every round it covers: the count pairs them exactly, however the
// program reads and writes. A round's latency is from when it went to the
// answer that covers it, and the base is the shortest lately. An answer's
// round waited at the program when its latency passes the base by more
// than half a frame. The pace is measured from answers: one whose round
// waited, after one whose round waited too, gives the gap between the two,
// the program busy across both; one to a round that went while the window
// was full and did not wait gives 0, the program keeping up. The pace is
// the median of the latest, once there are a few. The window is the base
// over the larger of the pace and a frame: a far link holds that many
// rounds, and more would only queue in the program. On a link longer than
// a frame it is two at least while the program keeps up, a round waiting
// while it renders the last; where the base is under a frame it is one. It
// grows by one on an answer to a round that went while the window was
// full, and only then, and shrinks at once. A round out stays out until an
// answer covers it.
//
// Its zero value is ready to use.
type Window struct {
	// sent are the rounds out, oldest first.
	sent []round
	// acked is the highest ack heard.
	acked int
	// w is the rounds that may be out; 0 counts as 1.
	w int
	// latencies are the latest answer latencies.
	latencies []time.Duration
	// paces are the program's latest paces, and gap their median, measured
	// at gapAt.
	paces  []time.Duration
	gap    time.Duration
	gapAt  time.Time
	hasGap bool
	// lastAt is when the last answer came, and waited whether its round
	// waited at the program.
	lastAt  time.Time
	hasLast bool
	waited  bool
}

type round struct {
	at time.Time
	// end is the surface's count with the round's last event.
	end int
	// full is whether the window was full with it.
	full bool
}

const (
	// latencyCount is how many latencies the latency is taken over, and
	// quickestLeftOut how many of the quickest it leaves out once it has
	// them all.
	latencyCount    = 32
	quickestLeftOut = 3
	// paceCount is how many paces the median is taken over, and
	// pacesTrusted how many it needs: one slow read is not the program's
	// pace.
	paceCount    = 8
	pacesTrusted = 3
	// windowMax is the most rounds out.
	windowMax = 16
	// gapStale is when a gap is old enough to be measured again.
	gapStale = 5 * time.Second
)

// W is the rounds that may be out, at least 1.
func (w *Window) W() int { return max(w.w, 1) }

// most is the rounds that may be out under a cap above 0.
func (w *Window) most(limit int) int {
	if limit > 0 {
		return min(w.W(), limit)
	}
	return w.W()
}

// Room reports whether a round may go at now: fewer than the window are
// out, and while one is, the gate passed since the last went.
func (w *Window) Room(now time.Time, frame time.Duration) bool { return w.room(now, frame, 0) }

func (w *Window) room(now time.Time, frame time.Duration, limit int) bool {
	if len(w.sent) == 0 {
		return true
	}
	last := w.sent[len(w.sent)-1].at
	return len(w.sent) < w.most(limit) && since(now, last) >= w.gate(frame)
}

// gate is how far apart rounds go while one is out: a frame, or the round
// trip when it is shorter, so a near program that answers in less than a
// frame isn't held for one. Never under a quarter frame: what comes at
// once is one round.
func (w *Window) gate(frame time.Duration) time.Duration {
	if len(w.latencies) == 0 {
		return frame
	}
	return max(min(frame, w.base()), frame/4)
}

// next is the earliest Room may be true without an answer: now with nothing
// out, the gate after the last round with room in the window. False when
// only an answer can make room.
func (w *Window) next(now time.Time, frame time.Duration, limit int) (time.Time, bool) {
	if len(w.sent) == 0 {
		return now, true
	}
	if len(w.sent) < w.most(limit) {
		return w.sent[len(w.sent)-1].at.Add(w.gate(frame)), true
	}
	return time.Time{}, false
}

// Send records that events went at now, the surface's count at end after
// them: a round, or part of the last one when it went within the gate.
func (w *Window) Send(now time.Time, frame time.Duration, limit, end int) {
	if end <= w.acked {
		return // answered already: an ack past what was sent
	}
	if n := len(w.sent); n > 0 && since(now, w.sent[n-1].at) < w.gate(frame) {
		w.sent[n-1].end = end
		return
	}
	full := len(w.sent)+1 >= w.most(limit)
	w.sent = append(w.sent, round{at: now, end: end, full: full})
}

// Answer records an answer at now with its ack: it answers every round out
// that ack covers, and one past sent, the surface's count, covers them
// all. An ack no greater than the last answers nothing. It returns the
// window, and whether it changed.
func (w *Window) Answer(now time.Time, frame time.Duration, ack, sent int) (int, bool) {
	ack = min(ack, sent) // past what was sent is all of it, and kept as that
	if ack <= w.acked {
		return w.w, false
	}
	w.acked = ack
	n := 0
	for n < len(w.sent) && w.sent[n].end <= ack {
		n++
	}
	if n == 0 {
		return w.w, false
	}
	answered := w.sent[:n]
	w.sent = slices.Clone(w.sent[n:])
	full := false
	for _, r := range answered {
		w.latencies = push(w.latencies, since(now, r.at), latencyCount)
		full = full || r.full
	}
	// Between two answers whose rounds both waited, the program was busy:
	// their gap is its pace. A round that went while the window was full
	// and did not wait was read at once. Any other gap is the host's own
	// spacing. The median of the latest needs a few, so one slow read, or a
	// late answer on a jittery link, does not set the pace.
	waited := since(now, answered[0].at) > w.base()+frame/2
	sample, sampled := time.Duration(0), false
	switch {
	case w.hasLast && waited && w.waited:
		sample, sampled = since(now, w.lastAt), true
	case full && !waited:
		sampled = true
	}
	w.waited = waited
	if sampled {
		w.paces = push(w.paces, sample, paceCount)
		if len(w.paces) >= pacesTrusted {
			sorted := slices.Clone(w.paces)
			slices.Sort(sorted)
			w.gap, w.gapAt, w.hasGap = sorted[len(sorted)/2], now, true
		}
	}
	w.lastAt, w.hasLast = now, true
	target := w.target(now, frame)
	next := min(target, w.W())
	if full {
		next = min(target, w.W()+1)
	}
	if next == w.w {
		return w.w, false
	}
	w.w = next
	return next, true
}

// push appends d to ds, keeping the last n.
func push(ds []time.Duration, d time.Duration, n int) []time.Duration {
	ds = append(ds, d)
	if len(ds) > n {
		ds = ds[len(ds)-n:]
	}
	return ds
}

// base is the answer latency: the shortest of the latest, but the
// quickest few once there are all of them.
func (w *Window) base() time.Duration {
	if len(w.latencies) == 0 {
		return 0
	}
	sorted := slices.Clone(w.latencies)
	slices.Sort(sorted)
	skip := 0
	if len(sorted) >= latencyCount {
		skip = quickestLeftOut
	}
	return sorted[skip]
}

func (w *Window) target(now time.Time, frame time.Duration) int {
	base := w.base()
	over := func(d time.Duration, least int) int {
		v := math.Round(float64(base) / float64(max(d, frame)))
		switch {
		case !(v >= float64(least)):
			return least
		case v > windowMax:
			return windowMax
		}
		return int(v)
	}
	// On a link longer than a frame, a program that keeps up has a round
	// waiting while it renders the last, as it would unpaced. Where the
	// base is under a frame, one round out is answered within it.
	far := base > frame
	if w.hasGap && since(now, w.gapAt) < gapStale {
		least := 1
		if far && w.gap <= frame {
			least = 2
		}
		return over(w.gap, least)
	}
	if far {
		return over(frame, 2)
	}
	return over(frame, 1)
}
