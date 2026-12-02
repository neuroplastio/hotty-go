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

// settle is the window after run, rounds sent whenever there is room, at
// most one a frame, to a program oneway away that reads every round
// arrived, handles them in service, and answers once.
func settle(oneway, service, run time.Duration) (int, time.Duration) {
	return settleWith(oneway, run,
		func(time.Duration) time.Duration { return service },
		func(uint64) time.Duration { return 0 })
}

// settleWith is settle, with each read's service time given by how long
// into the run it starts.
func settleWith(oneway, run time.Duration, service func(time.Duration) time.Duration, jitter func(uint64) time.Duration) (int, time.Duration) {
	var reads uint64
	var w Window
	var arriving, answers []time.Time
	busyUntil := t0
	var worst time.Duration
	for now := t0; now.Before(t0.Add(run)); now = now.Add(ms(1)) {
		for len(answers) > 0 && !answers[0].After(now) {
			answers = answers[1:]
			w.Answer(now, frame)
		}
		if !now.Before(busyUntil) && len(arriving) > 0 && !arriving[0].After(now) {
			// Everything arrived is read at once; the oldest waited
			// longest.
			first := arriving[0]
			arriving = arriving[1:]
			worst = max(worst, now.Sub(first))
			for len(arriving) > 0 && !arriving[0].After(now) {
				arriving = arriving[1:]
			}
			busyUntil = now.Add(service(now.Sub(t0)))
			reads++
			// The link keeps order: a late answer holds those behind it.
			back := busyUntil.Add(oneway + jitter(reads))
			if n := len(answers); n > 0 && answers[n-1].After(back) {
				back = answers[n-1]
			}
			answers = append(answers, back)
		}
		if w.Room(now, frame) {
			w.Send(now, frame)
			arriving = append(arriving, now.Add(oneway))
		}
	}
	return w.W(), worst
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

func TestANearProgramIsNotHeldAFrame(t *testing.T) {
	// Answers in 4 ms: with one round out, the next goes once the round
	// trip has passed, not a frame.
	var w Window
	for k := range uint64(40) {
		at := t0.Add(ms(4 * k))
		w.Send(at, frame)
		w.Answer(at.Add(ms(4)), frame)
	}
	at := t0.Add(ms(200))
	w.Send(at, frame)
	if !w.Room(at.Add(ms(5)), frame) {
		t.Fatal("no room")
	}
}

func TestWhatGoesInOneFrameIsOneRound(t *testing.T) {
	var w Window
	for i := range uint64(4) {
		w.Send(t0.Add(ms(i)), frame)
	}
	w.Answer(t0.Add(ms(11)), frame)
	if !w.Room(t0.Add(ms(12)), frame) {
		t.Fatal("no room")
	}
}

func TestRoundsAnsweredTogetherDoNotHoldTheWindow(t *testing.T) {
	var w Window
	w.Send(t0, frame)
	w.Answer(t0.Add(ms(11)), frame)
	// Two rounds a frame apart, read and answered once.
	w.Send(t0.Add(ms(20)), frame)
	w.Send(t0.Add(ms(40)), frame)
	w.Answer(t0.Add(ms(52)), frame)
	// The window of two is full again; the round answered with the other
	// one expires rather than hold it.
	w.Send(t0.Add(ms(60)), frame)
	if w.Room(t0.Add(ms(70)), frame) {
		t.Fatal("room at 70 ms")
	}
	if !w.Room(t0.Add(ms(150)), frame) {
		t.Fatal("no room at 150 ms")
	}
}

func TestSparseRoundsDoNotGrowTheWindow(t *testing.T) {
	// A far program sent a round every 200 ms, as keys and clicks are: the
	// window never fills, so it doesn't grow past the first two.
	var w Window
	for k := range uint64(40) {
		at := t0.Add(ms(200 * k))
		if w.Room(at, frame) {
			w.Send(at, frame)
		}
		w.Answer(at.Add(ms(163)), frame)
	}
	if w.w > 2 {
		t.Fatal(w.w)
	}
}

func TestANearProgramThatKeepsUpHasARoundWaiting(t *testing.T) {
	if w, _ := settle(ms(1), ms(3), ms(3000)); w != 2 {
		t.Fatal(w)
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
	if w < 3 || w > 8 {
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
	p.Command(t0, decode(t, hotty.Place(surface, hotty.Placement{Cols: 10, Rows: 5, Paced: paced})))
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
	out := p.Pace(t0.Add(ms(1)), []hotty.Event{
		drag("s", "a", 2), wheel("s", 1, 2), drag("s", "a", 3), drag("s", "b", 4), wheel("s", 3, 4),
	}, nil, Meta{})
	if len(out) != 0 {
		t.Fatal(kinds(out))
	}
	p.Command(t0.Add(ms(10)), decode(t, hotty.Ready("s")))
	out = p.Pace(t0.Add(ms(10)), nil, nil, Meta{})
	if kinds(out) != "drag:a wheel:w drag:b " {
		t.Fatal(kinds(out))
	}
	if out[0].Drag.Col != 3 {
		t.Fatal(out[0].Drag.Col)
	}
	if w := wire(t, out[1]).Wheel; w.DX != 4 || w.DY != 6 {
		t.Fatal(w)
	}
	if len(flushes) != 1 || flushes[0] != (flushed{3, 5}) {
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
	p.Command(t0.Add(ms(10)), decode(t, hotty.Ready("s")))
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
	p.Command(t0.Add(ms(20)), decode(t, hotty.Ready("s")))
	out := p.Pace(t0.Add(ms(20)), nil, precise, Meta{})
	if len(out) != 1 {
		t.Fatal(kinds(out))
	}
	d := wire(t, out[0]).Drag
	if want := []hotty.Point{{X: 1, Y: 1, T: 16}, {X: 2, Y: 1, T: 32}}; !slices.Equal(d.Points, want) {
		t.Fatal(d.Points)
	}
	if !slices.Equal(d.Pressures, []float64{0.5, 0.75}) {
		t.Fatal(d.Pressures)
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
	if want := []hotty.Point{{X: 3, Y: 1, T: 40}, {X: 4, Y: 1, T: 22}, {X: 5, Y: 1, T: 50}}; !slices.Equal(d.Points, want) || d.Pressures != nil {
		t.Fatal(d.Points, d.Pressures)
	}
	if d := wire(t, out[1]).Drag; !slices.Equal(d.Points, []hotty.Point{{X: 6, Y: 1, T: 24}}) {
		t.Fatal(d.Points)
	}
}

func TestARoundOutLongEnoughGoesAtAPace(t *testing.T) {
	var p Pacer
	placed(t, &p, "s", hotty.On)
	p.Pace(t0, []hotty.Event{drag("s", "a", 1)}, nil, Meta{})
	p.Command(t0.Add(ms(10)), decode(t, hotty.Ready("s")))
	p.Pace(t0.Add(ms(30)), []hotty.Event{drag("s", "a", 2)}, nil, Meta{})
	if out := p.Pace(t0.Add(ms(31)), []hotty.Event{drag("s", "a", 3)}, nil, Meta{}); len(out) != 0 {
		t.Fatal(kinds(out))
	}
	// Unanswered, the round counts as answered with an earlier one once
	// no answer could take longer.
	if out := p.Pace(t0.Add(ms(200)), nil, nil, Meta{}); len(out) != 1 || out[0].Drag.Col != 3 {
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
	p.Command(t0.Add(ms(2)), decode(t, hotty.Delta("s", nil)))
	if out := p.Pace(t0.Add(ms(3)), []hotty.Event{drag("s", "a", 3)}, nil, Meta{}); kinds(out) != "drag:a " || out[0].Drag.Col != 2 {
		t.Fatal(kinds(out))
	}
	if !slices.Equal(windows, []int{2}) {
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
	p.Command(t0, decode(t, hotty.Ready("s")))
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
	now := t0.Add(ms(10))
	p.Command(now, decode(t, hotty.Ready("s")))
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
