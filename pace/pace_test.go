package pace

import (
	"slices"
	"testing"
	"time"

	"neuroplast.io/hotty-go"
)

const frame = 16_667 * time.Microsecond

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func ms(n uint64) time.Duration { return time.Duration(n) * time.Millisecond }

// settle is the window over the last 2 s of run (its median: a window
// probes up and back), rounds sent whenever there is room, at most one a
// frame, to a program oneway away that reads every round arrived, handles
// them in service, and answers once; and the longest a round waited at the
// program.
func settle(oneway, service, run time.Duration) (int, time.Duration) {
	return settleWith(oneway, run,
		func(time.Duration) time.Duration { return service },
		func(uint64) time.Duration { return 0 })
}

// settleWith is settle, with each read's service time given by how long
// into the run it starts.
func settleWith(oneway, run time.Duration, service func(time.Duration) time.Duration, jitter func(uint64) time.Duration) (int, time.Duration) {
	type arrival struct {
		at    time.Time
		count int
	}
	var reads uint64
	var w Window
	var arriving, answers []arrival
	busyUntil := t0
	var worst time.Duration
	var windows []int
	count := 0
	for now := t0; now.Before(t0.Add(run)); now = now.Add(ms(1)) {
		for len(answers) > 0 && !answers[0].at.After(now) {
			w.Answer(now, frame, answers[0].count, count)
			answers = answers[1:]
		}
		if !now.Before(busyUntil) && len(arriving) > 0 && !arriving[0].at.After(now) {
			// Everything arrived is read at once; the oldest waited
			// longest.
			worst = max(worst, now.Sub(arriving[0].at))
			read := 0
			for len(arriving) > 0 && !arriving[0].at.After(now) {
				read = arriving[0].count
				arriving = arriving[1:]
			}
			busyUntil = now.Add(service(now.Sub(t0)))
			reads++
			// The link keeps order: a late answer holds those behind it.
			back := busyUntil.Add(oneway + jitter(reads))
			if n := len(answers); n > 0 && answers[n-1].at.After(back) {
				back = answers[n-1].at
			}
			answers = append(answers, arrival{back, read})
		}
		if w.Room(now, frame) {
			count++
			w.Send(now, frame, 0, count)
			arriving = append(arriving, arrival{now.Add(oneway), count})
		}
		if !now.Add(ms(2000)).Before(t0.Add(run)) {
			windows = append(windows, w.W())
		}
	}
	slices.Sort(windows)
	return windows[len(windows)/2], worst
}

func TestOneSlowReadDoesNotHoldAFarWindowShut(t *testing.T) {
	// A far program that keeps up stalls once, 120 ms on one read: the
	// window gets back what the link holds.
	w, _ := settleWith(ms(80), ms(2000),
		func(at time.Duration) time.Duration {
			if at >= ms(300) && at < ms(310) {
				return ms(120)
			}
			return ms(4)
		},
		func(uint64) time.Duration { return 0 })
	if w < 9 || w > 11 {
		t.Fatal(w)
	}
}

func TestAJitteryFarLinkIsNotTheProgramsPace(t *testing.T) {
	// 80 ms away, up to 20 ms late each way back, a program that keeps up:
	// answers are spread by the link, not by the program.
	w, _ := settleWith(ms(80), ms(5000),
		func(time.Duration) time.Duration { return ms(4) },
		func(k uint64) time.Duration { return ms(k * 2_654_435_761 % 21) })
	if w < 8 {
		t.Fatal(w)
	}
}

// windowAt is the window after rounds sent one at a time, each answered
// latency later before the next goes: a base and no pace.
func windowAt(latency time.Duration) int {
	var w Window
	for k := range 40 {
		at := t0.Add(ms(100 * uint64(k)))
		w.Send(at, frame, 0, k+1)
		w.Answer(at.Add(latency), frame, k+1, k+1)
	}
	return w.W()
}

func TestTheWindowIsOneWhereTheBaseIsUnderAFrameAndTwoPastIt(t *testing.T) {
	if w := windowAt(ms(4)); w != 1 {
		t.Error(w)
	}
	if w := windowAt(ms(14)); w != 1 {
		t.Error(w)
	}
	// The base over a frame rounds to one past a frame: two all the same.
	if w := windowAt(ms(22)); w != 2 {
		t.Error(w)
	}
}

// late is up to max ms late each way back, the same lateness for the same
// read.
func late(max uint64) func(uint64) time.Duration {
	return func(k uint64) time.Duration { return ms(k * 2_654_435_761 % (max + 1)) }
}

func TestALinkJitteringPastTwoFramesIsNotTheProgramsPace(t *testing.T) {
	// Answers that come late together with the ones behind them are the
	// link's, not the program's: the window still fills the link.
	keepsUp := func(time.Duration) time.Duration { return ms(4) }
	if w, _ := settleWith(ms(80), ms(8000), keepsUp, late(40)); w < 9 || w > 11 {
		t.Error(w)
	}
	if w, _ := settleWith(ms(20), ms(8000), keepsUp, late(40)); w != 3 {
		t.Error(w)
	}
}

func TestAFarWindowGrowsBackOnceTheProgramKeepsUp(t *testing.T) {
	// 50 ms a read for 2 s, then 3 ms: answers that no longer wait are the
	// program keeping up, though they come as the host sent.
	service := func(at time.Duration) time.Duration {
		if at < ms(2000) {
			return ms(50)
		}
		return ms(3)
	}
	if w, _ := settleWith(ms(80), ms(5000), service, late(0)); w < 9 || w > 11 {
		t.Error(w)
	}
	if w, _ := settleWith(ms(80), ms(5000), service, late(20)); w < 9 || w > 11 {
		t.Error(w)
	}
}

func TestAFarWindowShrinksOnceTheProgramSlows(t *testing.T) {
	service := func(at time.Duration) time.Duration {
		if at < ms(2000) {
			return ms(3)
		}
		return ms(50)
	}
	w, worst := settleWith(ms(80), ms(5000), service, late(0))
	if w < 3 || w > 5 {
		t.Error(w)
	}
	if worst >= ms(50*2+17) {
		t.Error(worst)
	}
}

func TestANearProgramGetsItsNextRoundAtItsAnswer(t *testing.T) {
	var w Window
	for k := range 40 {
		at := t0.Add(ms(4 * uint64(k)))
		w.Send(at, frame, 0, k+1)
		w.Answer(at.Add(ms(4)), frame, k+1, k+1)
	}
	at := t0.Add(ms(200))
	w.Send(at, frame, 0, 41)
	if w.Room(at.Add(ms(1)), frame) {
		t.Fatal("room with its one round out")
	}
	w.Answer(at.Add(ms(4)), frame, 41, 41)
	if !w.Room(at.Add(ms(4)), frame) {
		t.Fatal("no room at its answer")
	}
}

func TestWhatGoesInOneFrameIsOneRound(t *testing.T) {
	var w Window
	for i := range uint64(4) {
		w.Send(t0.Add(ms(i)), frame, 0, int(i)+1)
	}
	w.Answer(t0.Add(ms(11)), frame, 4, 4)
	if !w.Room(t0.Add(ms(12)), frame) {
		t.Fatal("no room")
	}
}

func TestOneAnswerCoversEveryRoundItsAckDoes(t *testing.T) {
	var w Window
	w.Send(t0, frame, 0, 1)
	w.Answer(t0.Add(ms(11)), frame, 1, 1)
	// Two rounds a frame apart, read and answered once.
	w.Send(t0.Add(ms(20)), frame, 0, 2)
	w.Send(t0.Add(ms(40)), frame, 0, 3)
	// An ack within the first answers only it; one no greater than the
	// last answers nothing.
	w.Answer(t0.Add(ms(50)), frame, 2, 3)
	w.Answer(t0.Add(ms(51)), frame, 2, 3)
	if len(w.sent) != 1 || w.sent[0].end != 3 {
		t.Fatal(w.sent)
	}
	// One past what was sent answers all of it.
	w.Answer(t0.Add(ms(52)), frame, 9, 3)
	if len(w.sent) != 0 {
		t.Fatal(w.sent)
	}
}

func TestARoundOutStaysOutUntilAnAckCoversIt(t *testing.T) {
	var w Window
	w.Send(t0, frame, 0, 1)
	w.Answer(t0.Add(ms(11)), frame, 1, 1)
	w.Send(t0.Add(ms(20)), frame, 0, 2)
	w.Send(t0.Add(ms(40)), frame, 0, 3)
	if w.Room(t0.Add(ms(5000)), frame) {
		t.Fatal("room with the window full and no answer")
	}
	if _, ok := w.next(t0.Add(ms(5000)), frame, 0); ok {
		t.Fatal("a time with the window full and no answer")
	}
}

func TestSparseRoundsDoNotGrowTheWindow(t *testing.T) {
	// A far program sent a round every 200 ms, as keys and clicks are: the
	// window never fills, so it doesn't grow past the first two.
	var w Window
	for k := range uint64(40) {
		at := t0.Add(ms(200 * k))
		if w.Room(at, frame) {
			w.Send(at, frame, 0, int(k)+1)
		}
		w.Answer(at.Add(ms(163)), frame, int(k)+1, int(k)+1)
	}
	if w.w > 2 {
		t.Fatal(w.w)
	}
}

func TestAProgramAnsweringWithinAFrameHasOneRoundOut(t *testing.T) {
	// A base of about 5 ms, and of about 14 ms: both under a frame.
	if w, _ := settle(ms(1), ms(3), ms(3000)); w != 1 {
		t.Error(w)
	}
	if w, _ := settle(ms(5), ms(4), ms(3000)); w != 1 {
		t.Error(w)
	}
}

func TestANearSlowProgramHasOneRoundOut(t *testing.T) {
	if w, _ := settle(ms(1), ms(50), ms(3000)); w != 1 {
		t.Fatal(w)
	}
}

func TestASlowerProgramThanItsLinkQueuesAtMostARound(t *testing.T) {
	// 20 ms away and 60 ms a round: rounds must not wait in it.
	w, worst := settle(ms(20), ms(60), ms(5000))
	if w > 2 {
		t.Fatal(w)
	}
	if worst >= ms(60*2+17) {
		t.Fatal(worst)
	}
}

func TestAFarProgramThatKeepsUpFillsTheLinkARoundAFrame(t *testing.T) {
	if w, _ := settle(ms(80), ms(3), ms(5000)); w < 9 || w > 11 {
		t.Fatal(w)
	}
}

func TestAFarSlowProgramGetsWhatTheLinkHoldsAtItsPace(t *testing.T) {
	// A program that reads every round arrived takes a round more than the
	// link holds into its next read: the wait is what counts.
	w, worst := settle(ms(80), ms(50), ms(5000))
	if w < 3 || w > 5 {
		t.Fatal(w, worst)
	}
	if worst >= ms(50*2+17) {
		t.Fatal(worst)
	}
}

func decode(t *testing.T, seq string) hotty.Message {
	t.Helper()
	var d hotty.Decoder
	m, r := d.Feed(seq)
	if r != hotty.Complete {
		t.Fatalf("%q: %v", seq, r)
	}
	return m
}

// wire is e as a program reads it.
func wire(t *testing.T, e hotty.Event) hotty.Event {
	t.Helper()
	got, ok := hotty.EventOf(decode(t, hotty.EncodeEvent(e)))
	if !ok {
		t.Fatal("not an event")
	}
	return got
}

func placed(t *testing.T, p *Pacer, surface string, paced hotty.Flag) {
	t.Helper()
	p.Command(t0, decode(t, hotty.Place(surface, hotty.Placement{Cols: 10, Rows: 5, Pace: paced})))
}

func drag(surface, target string, col int) hotty.Event {
	return hotty.Event{Surface: surface, Kind: hotty.EventDrag, Target: target, Drag: &hotty.Drag{Col: col, X: col, Y: 1, HasX: true, HasY: true}}
}

func wheel(surface string, dx, dy float64) hotty.Event {
	return hotty.Event{Surface: surface, Kind: hotty.EventWheel, Target: "w", Wheel: &hotty.Wheel{DX: dx, DY: dy}}
}

func kinds(es []hotty.Event) string {
	s := ""
	for _, e := range es {
		s += e.Kind + ":" + e.Target + " "
	}
	return s
}

func TestHeldEventsMergeUntilTheProgramAnswers(t *testing.T) {
	var p Pacer
	type flushed struct{ events, merged int }
	var flushes []flushed
	p.OnFlush = func(_ string, events, merged int, _ time.Duration) {
		flushes = append(flushes, flushed{events, merged})
	}
	placed(t, &p, "s", hotty.On)
	if !p.Paced("s") || !p.Any() {
		t.Fatal("not paced")
	}
	if out := p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{}); kinds(out) != "drag:a " {
		t.Fatal(kinds(out))
	}
	// Each merges into the newest held only: the drag of b goes after the
	// wheels, and the drag of a after it does not merge into the first.
	out := p.Pace(t0.Add(ms(1)), []hotty.Event{
		drag("s", "a", 2), drag("s", "a", 3), wheel("s", 1, 2), wheel("s", 3, 4), drag("s", "b", 4), drag("s", "a", 5),
	}, nil, Meta{})
	if len(out) != 0 {
		t.Fatal(kinds(out))
	}
	p.Command(t0.Add(ms(10)), decode(t, hotty.Ready("s", hotty.Ack(p.Sent("s")))))
	out = p.Pace(t0.Add(ms(10)), nil, nil, Meta{})
	if kinds(out) != "drag:a wheel:w drag:b drag:a " {
		t.Fatal(kinds(out))
	}
	if out[0].Drag.Col != 3 {
		t.Fatal(out[0].Drag.Col)
	}
	if w := wire(t, out[1]).Wheel; w.DX != 4 || w.DY != 6 {
		t.Fatal(w)
	}
	if len(flushes) != 1 || flushes[0] != (flushed{4, 6}) {
		t.Fatal(flushes)
	}
}

func TestOtherEventsFlushFirst(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	click := hotty.Event{Surface: "s", Kind: hotty.EventClick, Target: "k"}
	other := hotty.Event{Surface: "t", Kind: hotty.EventDrag, Target: "a"}
	out := p.Pace(t0.Add(ms(1)), []hotty.Event{drag("s", "a", 2), other, click}, nil, Meta{})
	if kinds(out) != "drag:a drag:a click:k " || out[0].Surface != "t" || out[1].Drag.Col != 2 {
		t.Fatal(kinds(out))
	}
}

func TestFingersAreHeldApart(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	f0, f1 := drag("s", "a", 2), drag("s", "a", 3)
	f0.HasFinger = true
	f1.Finger, f1.HasFinger = 1, true
	p.Pace(t0.Add(ms(1)), []hotty.Event{f0, f1, f0}, nil, Meta{})
	p.Command(t0.Add(ms(10)), decode(t, hotty.Ready("s", hotty.Ack(p.Sent("s")))))
	if out := p.Pace(t0.Add(ms(10)), nil, nil, Meta{}); len(out) != 2 || out[0].Finger != 0 || out[1].Finger != 1 {
		t.Fatal(kinds(out))
	}
}

func TestPreciseDragsCarryTheirSteps(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	precise := func(s, t string) bool { return s == "s" && t == "a" }
	start := hotty.Event{Surface: "s", Kind: hotty.EventDragStart, Target: "a", Drag: &hotty.Drag{}}
	if out := p.Pace(t0, []hotty.Event{start}, precise, Meta{Time: 1000, HasTime: true}); len(out) != 1 {
		t.Fatal(kinds(out))
	}
	// The dragstart is the round out: the drags are held.
	p.Pace(t0.Add(ms(1)), []hotty.Event{drag("s", "a", 1)}, precise, Meta{Time: 1016, HasTime: true, Pressure: 0.5, HasPressure: true})
	p.Pace(t0.Add(ms(2)), []hotty.Event{drag("s", "a", 2)}, precise, Meta{Time: 1032, HasTime: true, Pressure: 0.75, HasPressure: true})
	p.Command(t0.Add(ms(20)), decode(t, hotty.Ready("s", hotty.Ack(p.Sent("s")))))
	out := p.Pace(t0.Add(ms(20)), nil, precise, Meta{})
	if len(out) != 1 {
		t.Fatal(kinds(out))
	}
	d := wire(t, out[0]).Drag
	if want := []hotty.Point{{X: 1, Y: 1, MS: 16}, {X: 2, Y: 1, MS: 32}}; !slices.Equal(d.Points, want) {
		t.Fatal(d.Points)
	}
	if !slices.Equal(d.Pressure, []float64{0.5, 0.75}) {
		t.Fatal(d.Pressure)
	}
	// A step without a pressure drops them all; one without the device's
	// time counts on the pacer's clock.
	p.Pace(t0.Add(ms(21)), []hotty.Event{drag("s", "a", 3)}, precise, Meta{Time: 1040, HasTime: true, Pressure: 1, HasPressure: true})
	p.Pace(t0.Add(ms(22)), []hotty.Event{drag("s", "a", 4)}, precise, Meta{})
	p.Pace(t0.Add(ms(23)), []hotty.Event{drag("s", "a", 5)}, precise, Meta{Time: 1050, HasTime: true, Pressure: 1, HasPressure: true})
	end := drag("s", "a", 6)
	end.Kind = hotty.EventDragEnd
	out = p.Pace(t0.Add(ms(24)), []hotty.Event{end}, precise, Meta{})
	if kinds(out) != "drag:a dragend:a " {
		t.Fatal(kinds(out))
	}
	d = wire(t, out[0]).Drag
	if want := []hotty.Point{{X: 3, Y: 1, MS: 40}, {X: 4, Y: 1, MS: 22}, {X: 5, Y: 1, MS: 50}}; !slices.Equal(d.Points, want) || d.Pressure != nil {
		t.Fatal(d.Points, d.Pressure)
	}
	if d := wire(t, out[1]).Drag; !slices.Equal(d.Points, []hotty.Point{{X: 6, Y: 1, MS: 24}}) {
		t.Fatal(d.Points)
	}
}

func TestHeldEventsWaitForAnAckThatCoversTheirRound(t *testing.T) {
	p := Pacer{Window: 1}
	placed(t, &p, "s", hotty.On)
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	p.Command(t0.Add(ms(10)), decode(t, hotty.Ready("s", hotty.Ack(p.Sent("s")))))
	p.Pace(t0.Add(ms(30)), []hotty.Event{drag("s", "a", 2)}, nil, Meta{})
	if out := p.Pace(t0.Add(ms(31)), []hotty.Event{drag("s", "a", 3)}, nil, Meta{}); len(out) != 0 {
		t.Fatal(kinds(out))
	}
	if out := p.Pace(t0.Add(ms(2000)), nil, nil, Meta{}); len(out) != 0 {
		t.Fatal("went without an answer:", kinds(out))
	}
	// A command without ack, and an ack of the round before, answer nothing.
	p.Command(t0.Add(ms(2001)), decode(t, hotty.Delta("s", nil)))
	p.Command(t0.Add(ms(2001)), decode(t, hotty.Ready("s", hotty.Ack(1))))
	if out := p.Pace(t0.Add(ms(2002)), nil, nil, Meta{}); len(out) != 0 {
		t.Fatal(kinds(out))
	}
	p.Command(t0.Add(ms(2003)), decode(t, hotty.Delta("s", nil, hotty.Ack(2))))
	if out := p.Pace(t0.Add(ms(2003)), nil, nil, Meta{}); len(out) != 1 || out[0].Drag.Col != 3 {
		t.Fatal(kinds(out))
	}
}

func TestUnpacingReleasesWhatIsHeld(t *testing.T) {
	var p Pacer
	var windows []int
	p.OnWindow = func(_ string, w int, _, _ time.Duration) { windows = append(windows, w) }
	placed(t, &p, "s", hotty.On)
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	p.Pace(t0.Add(ms(1)), []hotty.Event{drag("s", "a", 2)}, nil, Meta{})
	p.Command(t0.Add(ms(2)), decode(t, hotty.Delta("s", nil, hotty.Ack(1))))
	if out := p.Pace(t0.Add(ms(3)), []hotty.Event{drag("s", "a", 3)}, nil, Meta{}); kinds(out) != "drag:a " || out[0].Drag.Col != 2 {
		t.Fatal(kinds(out))
	}
	// Answered within a frame: one round out.
	if !slices.Equal(windows, []int{1}) {
		t.Fatal(windows)
	}
	placed(t, &p, "s", hotty.Off)
	if p.Paced("s") || !p.Any() {
		t.Fatal("still paced")
	}
	p.Pass([]hotty.Event{{Surface: "x", Kind: hotty.EventClick}})
	out := p.Pace(t0.Add(ms(4)), []hotty.Event{drag("s", "a", 4)}, nil, Meta{})
	if len(out) != 3 || out[0].Drag.Col != 3 || out[1].Surface != "x" || out[2].Drag.Col != 4 {
		t.Fatal(kinds(out))
	}
	if p.Any() {
		t.Fatal("any")
	}
	// A command to no paced surface answers nothing.
	p.Command(t0, decode(t, hotty.Ready("s", hotty.Ack(p.Sent("s")))))
	p.Command(t0, hotty.Message{Control: hotty.Control{{K: "a", V: "ready"}}})
}

func TestMergeKeepsWhatItCannotRead(t *testing.T) {
	held := drag("s", "a", 1)
	held.Drag.Points = []hotty.Point{{X: 1}}
	next := hotty.Event{Kind: hotty.EventDrag, Detail: []byte{0x80}}
	merge(&held, next)
	if held.Drag != nil {
		t.Fatal(held.Drag)
	}
	h := wheel("s", 1, 1)
	merge(&h, hotty.Event{Kind: hotty.EventWheel})
	if h.Wheel != nil {
		t.Fatal(h.Wheel)
	}
	h = hotty.Event{Kind: hotty.EventWheel}
	merge(&h, wheel("s", 1, 2))
	if h.Wheel.DX != 1 || h.Wheel.DY != 2 {
		t.Fatal(h.Wheel)
	}
	h = hotty.Event{Kind: hotty.EventHover, Hover: &hotty.Hover{Col: 1}}
	merge(&h, hotty.Event{Kind: hotty.EventHover, Hover: &hotty.Hover{Out: true}})
	if !h.Hover.Out {
		t.Fatal(h.Hover)
	}
}

func TestNextIsWhenHeldEventsMayGo(t *testing.T) {
	var p Pacer
	if _, ok := p.Next(t0); ok {
		t.Fatal("nothing paced, yet a time")
	}
	placed(t, &p, "s", hotty.On)
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	p.Pace(t0.Add(ms(1)), []hotty.Event{drag("s", "a", 2)}, nil, Meta{})
	// One round out and no latency yet: only an answer makes room.
	if _, ok := p.Next(t0.Add(ms(1))); ok {
		t.Fatal("a time before any answer")
	}
	// Answered past a frame: two rounds out, a frame apart.
	now := t0.Add(ms(30))
	p.Command(now, decode(t, hotty.Ready("s", hotty.Ack(p.Sent("s")))))
	if at, ok := p.Next(now); !ok || !at.Equal(now) {
		t.Fatal("released, yet not now:", at, ok)
	}
	if out := p.Pace(now, nil, nil, Meta{}); len(out) != 1 {
		t.Fatal(kinds(out))
	}
	p.Pace(now.Add(ms(1)), []hotty.Event{drag("s", "a", 3)}, nil, Meta{})
	at, ok := p.Next(now.Add(ms(1)))
	if !ok || !at.After(now.Add(ms(1))) {
		t.Fatal("held, yet no later time:", at, ok)
	}
	if out := p.Pace(at.Add(-time.Nanosecond), nil, nil, Meta{}); len(out) != 0 {
		t.Fatal("went before Next:", kinds(out))
	}
	if out := p.Pace(at, nil, nil, Meta{}); len(out) != 1 || out[0].Drag.Col != 3 {
		t.Fatal("not at Next:", kinds(out))
	}
}

// A command from a key names no surface: what a paced surface holds goes
// before it.
func TestAnEventOfNoPacedSurfaceGoesAfterWhatIsHeld(t *testing.T) {
	var p Pacer
	placed(t, &p, "x", hotty.On)
	if out := p.Pace(t0, []hotty.Event{drag("x", "c", 1)}, nil, Meta{}); kinds(out) != "drag:c " {
		t.Fatal(kinds(out))
	}
	if out := p.Pace(t0, []hotty.Event{drag("x", "c", 2)}, nil, Meta{}); len(out) != 0 {
		t.Fatal(kinds(out))
	}
	out := p.Pace(t0, []hotty.Event{{Kind: hotty.EventCommand, Command: &hotty.Command{Name: "undo"}}}, nil, Meta{})
	if kinds(out) != "drag:c command: " {
		t.Fatal(kinds(out))
	}
}

func TestCountsStartAtTheDocThatCreatesASurface(t *testing.T) {
	var p Pacer
	p.Pace(t0, []hotty.Event{drag("s", "a", 1), drag("s", "a", 2)}, nil, Meta{})
	p.Command(t0, decode(t, hotty.Doc("s", "<p>again</p>")))
	if p.Sent("s") != 2 {
		t.Fatal("a doc that replaces one started the count again:", p.Sent("s"))
	}
	p.Command(t0, decode(t, hotty.Del("s")))
	p.Command(t0, decode(t, hotty.Doc("s", "<p>new</p>")))
	p.Pace(t0, []hotty.Event{drag("s", "a", 3), {Kind: hotty.EventCaps}}, nil, Meta{})
	if p.Sent("s") != 1 || p.Sent("") != 1 {
		t.Fatal(p.Sent("s"), p.Sent(""))
	}
	p.Command(t0, decode(t, hotty.DelAll()))
	if p.Sent("s") != 0 || p.Sent("") != 1 {
		t.Fatal("del all:", p.Sent("s"), p.Sent(""))
	}
}

func TestHeldRepeatsMergeWithTimes(t *testing.T) {
	var p Pacer
	p.Command(t0, decode(t, hotty.Edit([]string{"undo"}, hotty.Pace())))
	if !p.Paced("") {
		t.Fatal("the stream is not paced")
	}
	undo := hotty.Event{Kind: hotty.EventCommand, Command: &hotty.Command{Name: "undo", Key: "ctrl+z", Times: 1}}
	redo := hotty.Event{Kind: hotty.EventCommand, Command: &hotty.Command{Name: "redo", Key: "ctrl+y", Times: 1}}
	if out := p.Pace(t0, []hotty.Event{undo}, nil, Meta{}); len(out) != 1 {
		t.Fatal(kinds(out))
	}
	if out := p.Pace(t0.Add(ms(1)), []hotty.Event{undo, undo, undo, redo}, nil, Meta{Repeat: true}); len(out) != 0 {
		t.Fatal(kinds(out))
	}
	p.Command(t0.Add(ms(10)), decode(t, hotty.Ready("", hotty.Ack(p.Sent("")))))
	out := p.Pace(t0.Add(ms(10)), nil, nil, Meta{})
	if len(out) != 2 || wire(t, out[0]).Command.Times != 3 || wire(t, out[1]).Command.Times != 1 {
		t.Fatal(kinds(out))
	}
	// A key that is no repeat sends what is held first.
	p.Pace(t0.Add(ms(11)), []hotty.Event{undo}, nil, Meta{Repeat: true})
	if out := p.Pace(t0.Add(ms(12)), []hotty.Event{redo}, nil, Meta{}); len(out) != 2 || out[0].Command.Name != "undo" {
		t.Fatal(kinds(out))
	}
	// An a=edit without pace turns it off.
	p.Command(t0.Add(ms(13)), decode(t, hotty.Edit([]string{"undo"})))
	if p.Paced("") {
		t.Fatal("still paced")
	}
}

func TestAnOutIsNeverHeld(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	move := func(col int) hotty.Event {
		return hotty.Event{Surface: "s", Kind: hotty.EventMove, Target: "m", Move: &hotty.Move{Col: col}}
	}
	p.Pace(t0, []hotty.Event{move(1)}, nil, Meta{})
	out := p.Pace(t0.Add(ms(1)), []hotty.Event{
		move(2), {Surface: "s", Kind: hotty.EventMove, Target: "m", Move: &hotty.Move{Out: true}},
		{Surface: "s", Kind: hotty.EventHover, Hover: &hotty.Hover{Out: true}},
	}, nil, Meta{})
	if kinds(out) != "move:m move:m hover: " || !out[1].Move.Out {
		t.Fatal(kinds(out))
	}
}

func TestACaretMergesIntoItsInputAndFlushReleasesAll(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	sel := [2]int{1, 2}
	p.Pace(t0.Add(ms(1)), []hotty.Event{
		{Surface: "s", Kind: hotty.EventInput, Target: "f", Value: "ab"},
		{Surface: "s", Kind: hotty.EventCaret, Target: "f", Sel: &sel},
	}, nil, Meta{})
	out := p.Flush(t0.Add(ms(2)))
	if kinds(out) != "input:f " || *wire(t, out[0]).Sel != sel {
		t.Fatal(kinds(out))
	}
	if p.Sent("s") != 2 {
		t.Fatal(p.Sent("s"))
	}
}

func TestHoversMergeAcrossElements(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	hover := func(target string) hotty.Event {
		return hotty.Event{Surface: "s", Kind: hotty.EventHover, Target: target, Hover: &hotty.Hover{}}
	}
	p.Pace(t0, []hotty.Event{hover("a")}, nil, Meta{})
	p.Pace(t0.Add(ms(1)), []hotty.Event{hover("b"), hover("c")}, nil, Meta{})
	p.Command(t0.Add(ms(10)), decode(t, hotty.Ready("s", hotty.Ack(p.Sent("s")))))
	if out := p.Pace(t0.Add(ms(10)), nil, nil, Meta{}); kinds(out) != "hover:c " {
		t.Fatal(kinds(out))
	}
	// Back where the program last heard it: nothing to say.
	p.Pace(t0.Add(ms(11)), []hotty.Event{hover("d"), hover("c")}, nil, Meta{})
	p.Command(t0.Add(ms(20)), decode(t, hotty.Ready("s", hotty.Ack(p.Sent("s")))))
	if out := p.Pace(t0.Add(ms(20)), nil, nil, Meta{}); len(out) != 0 {
		t.Fatal(kinds(out))
	}
	if p.Sent("s") != 2 {
		t.Fatal(p.Sent("s"))
	}
}

func TestCountsRestartWithNoRoundOut(t *testing.T) {
	p := Pacer{Window: 1}
	p.Command(t0, decode(t, hotty.Doc("s", "")))
	placed(t, &p, "s", hotty.On)
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	// An over-ack is kept as the count sent: the next round is answered
	// by the next count, not by one past the over-ack.
	p.Command(t0.Add(ms(10)), decode(t, hotty.Ready("s", hotty.Ack(50))))
	p.Pace(t0.Add(ms(30)), []hotty.Event{drag("s", "a", 2)}, nil, Meta{})
	p.Pace(t0.Add(ms(31)), []hotty.Event{drag("s", "a", 3)}, nil, Meta{})
	p.Command(t0.Add(ms(40)), decode(t, hotty.Ready("s", hotty.Ack(2))))
	if out := p.Pace(t0.Add(ms(40)), nil, nil, Meta{}); len(out) != 1 {
		t.Fatal(kinds(out))
	}
	// Deleted and created again, the surface counts from 0 with nothing out.
	p.Command(t0.Add(ms(41)), decode(t, hotty.Del("s")))
	p.Command(t0.Add(ms(41)), decode(t, hotty.Doc("s", "")))
	placed(t, &p, "s", hotty.On)
	if out := p.Pace(t0.Add(ms(42)), []hotty.Event{drag("s", "a", 4)}, nil, Meta{}); len(out) != 1 || p.Sent("s") != 1 {
		t.Fatal(kinds(out), p.Sent("s"))
	}
	// The stream counts from each reply to a query.
	p.Pace(t0, []hotty.Event{{Kind: hotty.EventCaps}}, nil, Meta{})
	p.Command(t0, hotty.Message{Control: hotty.Control{{K: "a", V: "q"}, {K: "v", V: "0.11"}}})
	if p.Sent("") != 0 {
		t.Fatal(p.Sent(""))
	}
}

func TestAPointCountsFromThePressAndAnAxisWithoutStepsIsZero(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	precise := func(string, string) bool { return true }
	start := hotty.Event{Surface: "s", Kind: hotty.EventDragStart, Target: "a", Drag: &hotty.Drag{}}
	p.Pace(t0, []hotty.Event{start}, precise, Meta{Time: 1010, HasTime: true, PressTime: 1000, HasPressTime: true})
	d := hotty.Event{Surface: "s", Kind: hotty.EventDragEnd, Target: "a", Drag: &hotty.Drag{X: 7, HasX: true}}
	out := p.Pace(t0.Add(ms(1)), []hotty.Event{d}, precise, Meta{Time: 1030, HasTime: true})
	if got := out[0].Drag.Points; !slices.Equal(got, []hotty.Point{{X: 7, Y: 0, MS: 30}}) {
		t.Fatal(got)
	}
}

func TestAHeadingIsHeldAsTheLastAndADragendIsNot(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	heading := func(to string) hotty.Event {
		return hotty.Event{Surface: "s", Kind: hotty.EventHeading, Target: "a", Heading: &hotty.Heading{To: to}}
	}
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	out := p.Pace(t0.Add(ms(1)), []hotty.Event{heading("left"), heading("right")}, nil, Meta{})
	if len(out) != 0 {
		t.Fatal(kinds(out))
	}
	end := drag("s", "a", 2)
	end.Kind = hotty.EventDragEnd
	out = p.Pace(t0.Add(ms(2)), []hotty.Event{end}, nil, Meta{})
	if kinds(out) != "heading:a dragend:a " || wire(t, out[0]).Heading.To != "right" {
		t.Fatal(kinds(out))
	}
}

func TestAPreciseDragendKeepsItsRelease(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	precise := func(s, t string) bool { return s == "s" && t == "a" }
	start := hotty.Event{Surface: "s", Kind: hotty.EventDragStart, Target: "a", Drag: &hotty.Drag{}}
	p.Pace(t0, []hotty.Event{start}, precise, Meta{})
	end := drag("s", "a", 6)
	end.Kind = hotty.EventDragEnd
	end.Drag.Translation, end.Drag.HasTranslation = [2]float64{-40, 2.5}, true
	end.Drag.Velocity, end.Drag.HasVelocity = [2]float64{-1.5, 0}, true
	end.Drag.To = "left"
	end = wire(t, end)
	out := p.Pace(t0.Add(ms(5)), []hotty.Event{end}, precise, Meta{})
	if kinds(out) != "dragend:a " {
		t.Fatal(kinds(out))
	}
	d := wire(t, out[0]).Drag
	if !d.HasTranslation || d.Translation != [2]float64{-40, 2.5} || !d.HasVelocity || d.Velocity != [2]float64{-1.5, 0} || d.To != "left" || len(d.Points) != 1 {
		t.Fatal(d)
	}
}

func TestACoastendIsNotHeldAndAMergedWheelKeepsTheLastOffset(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	at := func(dx, x float64) hotty.Event {
		w := wheel("s", dx, 0)
		w.Wheel.Offset, w.Wheel.HasOffset = [2]float64{x, 20}, true
		return w
	}
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	if out := p.Pace(t0.Add(ms(1)), []hotty.Event{at(1, 10), at(2, 30)}, nil, Meta{}); len(out) != 0 {
		t.Fatal(kinds(out))
	}
	coast := hotty.Event{Surface: "s", Kind: hotty.EventCoastEnd, Target: "w", Drag: &hotty.Drag{Translation: [2]float64{-80, 4}, HasTranslation: true}}
	out := p.Pace(t0.Add(ms(2)), []hotty.Event{coast}, nil, Meta{})
	if kinds(out) != "wheel:w coastend:w " {
		t.Fatal(kinds(out))
	}
	if w := wire(t, out[0]).Wheel; w.DX != 3 || !w.HasOffset || w.Offset != [2]float64{30, 20} {
		t.Fatal(w)
	}
	if d := wire(t, out[1]).Drag; !d.HasTranslation || d.Translation != [2]float64{-80, 4} {
		t.Fatal(d)
	}
}

func TestAWheelendIsNotHeldAndGoesAfterTheWheels(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	w := wheel("s", 0, -40)
	if out := p.Pace(t0.Add(ms(1)), []hotty.Event{w, w}, nil, Meta{}); len(out) != 0 {
		t.Fatal(kinds(out))
	}
	end := hotty.Event{Surface: "s", Kind: hotty.EventWheelEnd, Target: "w",
		Drag: &hotty.Drag{Translation: [2]float64{0, -80}, HasTranslation: true, To: "full"}}
	out := p.Pace(t0.Add(ms(151)), []hotty.Event{wire(t, end)}, nil, Meta{})
	if kinds(out) != "wheel:w wheelend:w " {
		t.Fatal(kinds(out))
	}
	if d := wire(t, out[1]).Drag; !d.HasTranslation || d.Translation != [2]float64{0, -80} || d.To != "full" {
		t.Fatal(d)
	}
}
