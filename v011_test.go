package hotty

import (
	"reflect"
	"strings"
	"testing"
)

// 0.11's wire: a precise drag's points and pressure, a dragend's tail, a
// command's times, steps on a press, a click, an auxclick and a
// contextmenu, a move and its out, pace, ack and a=ready go out and come
// back as they were.
func TestPacedWire(t *testing.T) {
	step := &Step{X: 6, Y: 3, HasX: true, HasY: true}
	c, r := 2, 1
	for _, e := range []Event{
		{Surface: "b", Kind: EventDrag, Target: "c", Drag: &Drag{Col: 3, Row: 4, X: 12, Y: 9, HasX: true, HasY: true,
			Points: []Point{{10, 8, 1}, {11, 9, 2}, {12, 9, 4}}, Pressure: []float64{0.25, 0.5, 0.75}}},
		{Surface: "b", Kind: EventDragEnd, Target: "c", Drag: &Drag{Col: 3, Row: 4, X: 13, Y: 9, HasX: true, HasY: true,
			Points: []Point{{13, 9, 5}}}},
		{Kind: EventCommand, Command: &Command{Name: "undo", Key: "ctrl+z", Times: 4}},
		{Surface: "b", Kind: EventPress, Target: "c", Pointer: PointerTouch, Step: step},
		{Surface: "b", Kind: EventClick, Target: "c", Pointer: PointerTouch, Count: 1, Step: step},
		{Surface: "b", Kind: EventAuxClick, Target: "c", Button: ButtonMiddle, C: &c, R: &r, At: &Cell{2, 1}, Step: step},
		{Surface: "b", Kind: EventContextMenu, Target: "c", Pointer: PointerPen, C: &c, R: &r, At: &Cell{2, 1}, Step: &Step{X: 1, HasX: true}},
		{Surface: "b", Kind: EventMove, Target: "m", Mods: ModCtrl, Pointer: PointerMouse, Move: &Move{Col: 4, Row: 2, X: 40, HasX: true}},
		{Surface: "b", Kind: EventMove, Target: "m", Move: &Move{Out: true}},
	} {
		e.Detail = nil
		got, ok := EventOf(decodeOne(t, EncodeEvent(e)))
		got.Detail = nil
		if !ok || !reflect.DeepEqual(got, e) {
			t.Errorf("%s: got %+v, want %+v", e.Kind, got, e)
		}
	}
	one, _ := EventOf(decodeOne(t, EncodeEvent(Event{Kind: EventCommand, Command: &Command{Name: "undo", Times: 1}})))
	if one.Command.Times != 1 {
		t.Errorf("a command without times is %d", one.Command.Times)
	}
	p, err := PlacementOf(decodeOne(t, Place("b", Placement{Cols: 10, Rows: 5, Hover: On, Pace: On})))
	if err != nil || p.Pace != On {
		t.Errorf("pace: %v %v", p.Pace, err)
	}
	if got := Place("b", Placement{Cols: 10, Rows: 5, Hover: On, Pace: On}); !strings.Contains(got, ":v=1:pace=1") {
		t.Errorf("pace goes after v: %q", got)
	}
	if got := Ready("b", Ack(7)); got != EncodePlain(Control{{"a", "ready"}, {"s", "b"}, {"q", "2"}, {"ack", "7"}}, nil) {
		t.Errorf("ready: %q", got)
	}
	if got := Ready(""); got != EncodePlain(Control{{"a", "ready"}, {"q", "2"}}, nil) {
		t.Errorf("the stream's ready: %q", got)
	}
	if got := Edit([]string{"undo", "redo"}, Pace(), N(3)); got != EncodePlain(Control{{"a", "edit"}, {"take", "undo,redo"}, {"pace", "1"}, {"n", "3"}}, nil) {
		t.Errorf("edit: %q", got)
	}
}

// A pen's pressure reads as any msgpack number: float32, float64, or an
// int for a whole 0 or 1 (a JavaScript encoder writes that); and a precise
// step's ints at any width.
func TestPacedPressureWidths(t *testing.T) {
	// {"c":0,"r":0,"x":300,"y":1,"pts":[[300,1,70000]],"pressure":[f32 0.5, f64 0.25, int 1]}
	b := []byte{0x86,
		0xa1, 'c', 0x00, 0xa1, 'r', 0x00,
		0xa1, 'x', 0xcd, 0x01, 0x2c, 0xa1, 'y', 0x01,
		0xa3, 'p', 't', 's', 0x91, 0x93, 0xcd, 0x01, 0x2c, 0x01, 0xce, 0x00, 0x01, 0x11, 0x70,
		0xa8, 'p', 'r', 'e', 's', 's', 'u', 'r', 'e', 0x93, 0xca, 0x3f, 0x00, 0x00, 0x00, 0xcb, 0x3f, 0xd0, 0, 0, 0, 0, 0, 0, 0x01,
	}
	e, ok := EventOf(Message{Control: Control{{"a", "ev"}, {"s", "b"}, {"e", EventDrag}, {"t", "c"}}, Payload: b})
	if !ok || e.Drag == nil {
		t.Fatalf("dropped: %v %+v", ok, e)
	}
	if want := []float64{0.5, 0.25, 1}; !reflect.DeepEqual(e.Drag.Pressure, want) {
		t.Errorf("pressure %v, want %v", e.Drag.Pressure, want)
	}
	if want := []Point{{300, 1, 70000}}; !reflect.DeepEqual(e.Drag.Points, want) {
		t.Errorf("points %v, want %v", e.Drag.Points, want)
	}
}

func TestAcksStampWhatTheProgramRead(t *testing.T) {
	var a Acks
	read := func(surface string, n int) {
		for range n {
			a.Read(Event{Surface: surface, Kind: EventDrag})
		}
	}
	read("s", 3)
	read("", 2)
	var noise strings.Builder
	x := uint32(1)
	for range 20000 {
		x = x*1664525 + 1013904223
		noise.WriteByte(byte('a' + x>>24%26))
	}
	html := "<p>" + noise.String() + "</p>"
	big := Doc("t", html)
	if !strings.Contains(big, ":m=1;") {
		t.Fatal("not chunked")
	}
	got := a.Stamp("text" + Delta("s", nil) + Query(1) + Menu(nil) + big + SetText("s", "x", "y", Ack(1)))
	want := "text" + Delta("s", nil, Ack(3)) + Query(1) + Menu(nil, Ack(2)) + Doc("t", html, Ack(0)) + SetText("s", "x", "y", Ack(1))
	if got != want {
		t.Errorf("stamp:\n%q\nwant\n%q", got, want)
	}
	// What is paced, and whose count rose since its last ack, gets a Ready.
	a.Stamp(Place("s", Placement{Cols: 1, Rows: 1, Pace: On}) + Place("t", Placement{Cols: 1, Rows: 1, Pace: On}) + Edit(nil, Pace()))
	if got := a.Ready(); got != "" {
		t.Errorf("nothing read since, yet %q", got)
	}
	read("s", 1)
	read("u", 1)
	read("", 1)
	if got, want := a.Ready(), Ready("s", Ack(4))+Ready("", Ack(3)); got != want {
		t.Errorf("ready %q, want %q", got, want)
	}
	if got := a.Ready(); got != "" {
		t.Errorf("readied twice: %q", got)
	}
	// A Del forgets the surface: its events in flight are not counted, and
	// the next Doc starts it from 0.
	a.Stamp(Del("s"))
	read("s", 2)
	if got := a.Stamp(Doc("s", "<p>a</p>")); got != Doc("s", "<p>a</p>", Ack(0)) {
		t.Errorf("doc after del: %q", got)
	}
	read("s", 1)
	a.Reset("s")
	a.ResetStream()
	if got := a.Stamp(Delta("s", nil) + Ready("")); got != Delta("s", nil, Ack(0))+Ready("", Ack(0)) {
		t.Errorf("reset: %q", got)
	}
	read("t", 1)
	a.Stamp(DelAll())
	if got := a.Stamp(Doc("t", "")); got != Doc("t", "", Ack(0)) {
		t.Errorf("doc after del all: %q", got)
	}
	read("t", 1)
	if got := a.Stamp("\x1bc" + Doc("t", "")); got != "\x1bc"+Doc("t", "", Ack(0)) {
		t.Errorf("doc after a full reset: %q", got)
	}
	// A 0.10 session stamps nothing.
	a.SetVersion("0.10")
	if got := a.Stamp(Delta("s", nil)); got != Delta("s", nil) {
		t.Errorf("0.10: %q", got)
	}
	if a.Ready() != "" {
		t.Error("0.10 ready")
	}
}

func TestAckOfAndWithAck(t *testing.T) {
	for _, c := range []struct {
		v  string
		n  int
		ok bool
	}{{"0", 0, true}, {"12", 12, true}, {"9007199254740991", 1<<53 - 1, true}, {"9007199254740992", 0, false}, {"-1", 0, false}, {"01", 0, false}, {"x", 0, false}} {
		n, ok := AckOf(Message{Control: Control{{"a", "ready"}, {"ack", c.v}}})
		if ok != c.ok || ok && n != c.n {
			t.Errorf("%s: %d %v", c.v, n, ok)
		}
	}
	if _, ok := AckOf(Message{Control: Control{{"a", "ready"}}}); ok {
		t.Error("an ack without one")
	}
	if got := WithAck(Control{{"a", "delta"}, {"s", "b"}, {"ack", "2"}}, 5); Get(got, "ack") != "5" || len(got) != 3 {
		t.Errorf("with ack: %v", got)
	}
}
