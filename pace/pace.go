// Package pace paces a surface's frequent events by the program's answers,
// as a host does for a surface placed with P=1. After a round of events
// goes out, the next drag, wheel, gesture, hover, caret, view, fit and
// input are held, and merged, until the program sends the surface anything
// (a=ready when nothing changed). One answer releases all of them. Every
// other event, of any surface or none, sends what is held first, then
// itself, so a merged event never jumps one.
//
// Drags merge per element and finger: coalesced, the last step; precise
// (path beside drag in the element's data-on), every step since the last
// sent, in Drag.Points, with T the milliseconds since the drag's
// dragstart. A dragend carries the steps since the last sent.
//
// On a far link one round in flight bounds the input rate by the round
// trip, so a surface keeps up to a window of rounds in flight (Window):
// the shortest answer latency over the pace the program answers at, at
// most one round a frame. Locally, or for a program slower than its link,
// that is one.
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

// held are the kinds a paced surface holds while the program hasn't
// answered.
var held = [...]string{
	hotty.EventDrag, hotty.EventWheel, hotty.EventGesture, hotty.EventHover,
	hotty.EventCaret, hotty.EventView, hotty.EventFit, hotty.EventInput,
}

func isHeld(kind string) bool { return slices.Contains(held[:], kind) }

// Meta is what the device said of the input under way: its event time in
// ms, on a clock of the platform's, and a pen's pressure.
type Meta struct {
	Time        uint32
	HasTime     bool
	Pressure    float64
	HasPressure bool
}

// start is when a drag started: on the pacer's clock, and on the device's.
type start struct {
	at        time.Time
	device    uint32
	hasDevice bool
}

// key is what an event merges with: its kind, element and finger, -1 for
// none.
type key struct {
	kind, target string
	finger       int
}

type dragKey struct {
	surface, target string
	finger          int
}

type fingerKey struct {
	target string
	finger int
}

// Pacer paces the events of the surfaces placed with P=1. Its zero value
// is ready to use. It is not safe for concurrent use.
type Pacer struct {
	// Frame is how long a frame of the display shows: a surface sends at
	// most one round a frame while another is in flight. 0 is DefaultFrame.
	Frame time.Duration

	// OnFlush, when set, is told of each flush: the events that went, how
	// many events they stand for, and how long the oldest was held.
	OnFlush func(surface string, events, merged int, hold time.Duration)
	// OnWindow, when set, is told when a surface's window changes, with
	// the latency and the program's pace it was set from.
	OnWindow func(surface string, w int, base, gap time.Duration)

	surfaces map[string]*paced
	// starts are when each drag started, by surface, element and finger:
	// a precise step's T counts from it.
	starts map[dragKey]start
	// released is what answers released, to go out first at the next Pace.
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
}

type heldEvent struct {
	event hotty.Event
	key   key
	// merged is how many events it stands for.
	merged int
}

func (p *Pacer) frame() time.Duration {
	if p.Frame <= 0 {
		return DefaultFrame
	}
	return p.Frame
}

// Paced reports whether surface s is paced.
func (p *Pacer) Paced(s string) bool {
	_, ok := p.surfaces[s]
	return ok
}

// Any reports whether there is anything to pace: a paced surface, or
// released events still to go.
func (p *Pacer) Any() bool { return len(p.surfaces) > 0 || len(p.released) > 0 }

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
		if t, has := s.win.next(now, frame); has && (!ok || t.Before(at)) {
			at, ok = t, true
		}
	}
	return at, ok
}

// Pass takes events already paced, to go out first at the next Pace.
func (p *Pacer) Pass(events []hotty.Event) { p.released = append(p.released, events...) }

// Command takes a command from the program at now. It answers the surface
// it names, which releases what that surface held to the next Pace; a
// placement turns pacing on or off (P).
func (p *Pacer) Command(now time.Time, m hotty.Message) {
	surface, ok := hotty.Lookup(m.Control, "s")
	if !ok {
		return
	}
	if hotty.Get(m.Control, "a") == "place" {
		switch v, ok := hotty.Lookup(m.Control, "P"); {
		case ok && v == "1":
			if p.surfaces == nil {
				p.surfaces = map[string]*paced{}
			}
			if p.surfaces[surface] == nil {
				p.surfaces[surface] = &paced{precise: map[fingerKey]bool{}}
			}
		case ok && v == "0":
			if s := p.surfaces[surface]; s != nil {
				delete(p.surfaces, surface)
				p.released = p.flush(now, surface, s, p.released)
			}
			return
		}
	}
	s := p.surfaces[surface]
	if s == nil {
		return
	}
	frame := p.frame()
	if w, changed := s.win.Answer(now, frame); changed && p.OnWindow != nil {
		p.OnWindow(surface, w, s.win.base(), s.win.gap)
	}
	if len(s.held) > 0 && s.win.Room(now, frame) {
		p.released = p.flush(now, surface, s, p.released)
		s.win.Send(now, frame)
	}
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
		return append(out, events...)
	}
	frame := p.frame()
	// What waited out a frame goes now, before anything newer.
	names := make([]string, 0, len(p.surfaces))
	for name := range p.surfaces {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		s := p.surfaces[name]
		if len(s.held) > 0 && s.win.Room(now, frame) {
			out = p.flush(now, name, s, out)
			s.win.Send(now, frame)
		}
	}
	for _, e := range events {
		s := p.surfaces[e.Surface]
		if s == nil {
			// An event of no paced surface (a command from a key, one on
			// another surface) goes after what every paced surface holds, so
			// that order is kept across them too.
			if !isHeld(e.Kind) {
				for _, name := range names {
					if h := p.surfaces[name]; len(h.held) > 0 {
						out = p.flush(now, name, h, out)
						h.win.Send(now, frame)
					}
				}
			}
			out = append(out, e)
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
			out = p.flush(now, e.Surface, s, out)
			if p.starts == nil {
				p.starts = map[dragKey]start{}
			}
			p.starts[dk] = start{at: now, device: meta.Time, hasDevice: meta.HasTime}
			if precise != nil && precise(e.Surface, e.Target) {
				s.precise[fk] = true
			}
			out = append(out, e)
			s.win.Send(now, frame)
		case e.Kind == hotty.EventDragEnd:
			st, hasStart := p.starts[dk]
			delete(p.starts, dk)
			// The held drag of this element and finger goes first, and the
			// dragend carries the step it ends on.
			out = p.flush(now, e.Surface, s, out)
			if s.precise[fk] {
				delete(s.precise, fk)
				addPoint(&e, st, hasStart, now, meta)
			}
			out = append(out, e)
			s.win.Send(now, frame)
		case isHeld(e.Kind):
			if e.Kind == hotty.EventDrag && s.precise[fk] {
				st, hasStart := p.starts[dk]
				addPoint(&e, st, hasStart, now, meta)
			}
			if len(s.held) == 0 && s.win.Room(now, frame) {
				out = append(out, e)
				s.win.Send(now, frame)
				continue
			}
			k := key{e.Kind, e.Target, finger}
			if i := slices.IndexFunc(s.held, func(h heldEvent) bool { return h.key == k }); i >= 0 {
				merge(&s.held[i].event, e)
				s.held[i].merged++
			} else {
				if !s.hasSince {
					s.since, s.hasSince = now, true
				}
				s.held = append(s.held, heldEvent{event: e, key: k, merged: 1})
			}
		default:
			out = p.flush(now, e.Surface, s, out)
			out = append(out, e)
			s.win.Send(now, frame)
		}
	}
	return out
}

// flush appends what s holds to out, in the order each first came.
func (p *Pacer) flush(now time.Time, surface string, s *paced, out []hotty.Event) []hotty.Event {
	if len(s.held) == 0 {
		return out
	}
	var hold time.Duration
	if s.hasSince {
		hold = since(now, s.since)
	}
	s.hasSince = false
	merged := 0
	for _, h := range s.held {
		merged += h.merged
		out = append(out, h.event)
	}
	n := len(s.held)
	s.held = nil
	if p.OnFlush != nil {
		p.OnFlush(surface, n, merged, hold)
	}
	return out
}

// addPoint puts a precise drag's step into e: Points with its X and Y and
// the milliseconds since the drag started, by the device's times where
// both have one, and Pressures with a pen's pressure.
func addPoint(e *hotty.Event, st start, hasStart bool, now time.Time, meta Meta) {
	if e.Drag == nil || !e.Drag.HasX || !e.Drag.HasY {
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
	d.Points = []hotty.Point{{X: d.X, Y: d.Y, T: int(t)}}
	if meta.HasPressure {
		d.Pressures = []float64{meta.Pressure}
	}
	e.Drag, e.Detail = &d, nil
}

// merge merges next into h: a precise drag's steps add up, a wheel's moves
// sum, and of everything else the last one stands. A merged drag or wheel
// loses its Detail, so that hotty.EncodeEvent writes it from its fields.
func merge(h *hotty.Event, next hotty.Event) {
	switch h.Kind {
	case hotty.EventDrag:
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
			// Pressures go with the steps only while every step has one.
			if old.Pressures != nil && next.Drag.Pressures != nil {
				pr = append(slices.Clip(old.Pressures), next.Drag.Pressures...)
			}
		}
		d := *next.Drag
		if pts != nil {
			d.Points = pts
		}
		d.Pressures = pr
		*h = next
		h.Drag, h.Detail = &d, nil
	case hotty.EventWheel:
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
	default:
		*h = next
	}
}

// since is now - at, never negative.
func since(now, at time.Time) time.Duration {
	return max(now.Sub(at), 0)
}

// Window is the rounds a surface has in flight, and how many it may have.
//
// The window is the answer latency lately over the program's pace, or a
// frame if that is longer: a far link holds that many rounds, and more
// would only queue in the program. The pace is measured from rounds out
// together: an answer more than a frame later than the usual shortest
// latency waited in the program, so the gap since the answer before is its
// pace (the median of the latest). While no answer waited lately, the
// program keeps up, and the window is the latency over a frame (two at
// least, so a round that waits shows), or one if the latency is under a
// frame. It grows by one on an answer to a round that went while the
// window was full, and only then, and shrinks at once.
//
// Answers are counted in order, one a round, but a program may read
// several rounds at once and answer them once. So what goes within the
// gate of the last round is part of it, and a round out longer than any
// answer could take counts as answered. An answer then paired with a
// later round looks quick, so the latency is the shortest but the
// quickest few.
//
// Its zero value is ready to use.
type Window struct {
	// sent are the rounds in flight, oldest first.
	sent []round
	// w is the rounds that may be in flight; 0 counts as 1.
	w int
	// latencies are the latest answer latencies.
	latencies []time.Duration
	// paces are the program's latest paces, and gap their median, measured
	// at gapAt.
	paces  []time.Duration
	gap    time.Duration
	gapAt  time.Time
	hasGap bool
	// lastAt is when the last answer came, and lastLatency its latency.
	lastAt      time.Time
	lastLatency time.Duration
	hasLast     bool
}

type round struct {
	at time.Time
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
	// windowMax is the most rounds in flight.
	windowMax = 16
	// gapStale is when a gap is old enough to be measured again.
	gapStale = 5 * time.Second
)

// W is the rounds that may be in flight, at least 1.
func (w *Window) W() int { return max(w.w, 1) }

// Room reports whether a round may go at now: fewer than the window are in
// flight, and while one is, the gate passed since the last went.
func (w *Window) Room(now time.Time, frame time.Duration) bool {
	w.expire(now, frame)
	if len(w.sent) == 0 {
		return true
	}
	last := w.sent[len(w.sent)-1].at
	return len(w.sent) < w.W() && since(now, last) >= w.gate(frame)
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
// out; the gate after the last round with room in the window; else once the
// oldest round expires, and the gate after the last. False when only an
// answer can make room.
func (w *Window) next(now time.Time, frame time.Duration) (time.Time, bool) {
	if len(w.sent) == 0 {
		return now, true
	}
	gated := w.sent[len(w.sent)-1].at.Add(w.gate(frame))
	if len(w.sent) < w.W() {
		return gated, true
	}
	limit, ok := w.expired(frame)
	if !ok {
		return time.Time{}, false
	}
	at := w.sent[0].at.Add(limit + time.Nanosecond)
	if gated.After(at) {
		at = gated
	}
	return at, true
}

// Send records a round that went at now, unless it is part of the last.
func (w *Window) Send(now time.Time, frame time.Duration) {
	if n := len(w.sent); n == 0 || since(now, w.sent[n-1].at) >= w.gate(frame) {
		full := len(w.sent)+1 >= w.W()
		w.sent = append(w.sent, round{at: now, full: full})
	}
}

// expired is how long a round can be out before its answer must have
// come: twice the latency, a queue of a full window at the program's
// pace, and a frame. False before the first answer.
func (w *Window) expired(frame time.Duration) (time.Duration, bool) {
	if len(w.latencies) == 0 {
		return 0, false
	}
	pace := frame
	if w.hasGap {
		pace = max(w.gap, frame)
	}
	return w.base()*2 + pace*time.Duration(w.W()+1) + frame, true
}

// expire drops the rounds out past expired: they were answered together
// with an earlier one.
func (w *Window) expire(now time.Time, frame time.Duration) {
	limit, ok := w.expired(frame)
	if !ok {
		return
	}
	i := 0
	for i < len(w.sent) && since(now, w.sent[i].at) > limit {
		i++
	}
	w.sent = w.sent[i:]
}

// Answer records an answer at now. It returns the window, and whether it
// changed.
func (w *Window) Answer(now time.Time, frame time.Duration) (int, bool) {
	w.expire(now, frame)
	if len(w.sent) == 0 {
		return w.w, false
	}
	r := w.sent[0]
	w.sent = w.sent[1:]
	latency := since(now, r.at)
	w.latencies = push(w.latencies, latency, latencyCount)
	// Each round that went out before the last answer came says how the
	// program keeps up. One that came back later than that one by more
	// than a frame, and later than the link takes, waited in the program
	// behind it: the time between the two answers is the program's. One
	// that didn't wait shows the program kept up. The median says which
	// most rounds did, so a late answer on a jittery link, or one slow
	// read, does not set the pace.
	if w.hasLast && r.at.Before(w.lastAt) {
		pace := frame
		if latency > w.lastLatency+frame && latency > w.base()+frame {
			pace = max(since(now, w.lastAt), frame)
		}
		w.paces = push(w.paces, pace, paceCount)
		if len(w.paces) >= pacesTrusted {
			sorted := slices.Clone(w.paces)
			slices.Sort(sorted)
			w.gap, w.gapAt, w.hasGap = sorted[len(sorted)/2], now, true
		}
	}
	w.lastAt, w.lastLatency, w.hasLast = now, latency, true
	target := w.target(now, frame)
	next := min(target, w.W())
	if r.full {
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
		v := math.Round(float64(base) / float64(d))
		switch {
		case !(v >= float64(least)):
			return least
		case v > windowMax:
			return windowMax
		}
		return int(v)
	}
	// A program that keeps up has a round waiting while it renders the
	// last, as it would unpaced: it never waits for the host.
	if w.hasGap && since(now, w.gapAt) < gapStale && w.gap != 0 {
		least := 1
		if w.gap <= frame {
			least = 2
		}
		return over(w.gap, least)
	}
	return over(frame, 2)
}
