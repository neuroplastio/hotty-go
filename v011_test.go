package hotty

import (
	"reflect"
	"testing"
)

// V11-01's provisional wire: a precise drag's points and pressures, a
// dragend's tail, a command's count, a tap's steps on its press, the P
// flag and a=ready go out and come back as they were.
func TestPacedWire(t *testing.T) {
	for _, e := range []Event{
		{Surface: "b", Kind: EventDrag, Target: "c", Drag: &Drag{Col: 3, Row: 4, X: 12, Y: 9, HasX: true, HasY: true,
			Points: []Point{{10, 8, 1}, {11, 9, 2}, {12, 9, 4}}, Pressures: []float64{0.25, 0.5, 0.75}}},
		{Surface: "b", Kind: EventDragEnd, Target: "c", Drag: &Drag{Col: 3, Row: 4, X: 13, Y: 9, HasX: true, HasY: true,
			Points: []Point{{13, 9, 5}}}},
		{Kind: EventCommand, Command: &Command{Name: "undo", Key: "ctrl+z", Count: 4}},
		// A tap's press with its steps in t.
		{Surface: "b", Kind: EventPress, Target: "c", Pointer: PointerTouch, Drag: &Drag{X: 6, Y: 3, HasX: true, HasY: true}},
	} {
		e.Detail = nil
		got, ok := EventOf(decodeOne(t, EncodeEvent(e)))
		got.Detail = nil
		if !ok || !reflect.DeepEqual(got, e) {
			t.Errorf("%s: got %+v %+v, want %+v %+v", e.Kind, got, got.Drag, e, e.Drag)
		}
	}
	one, _ := EventOf(decodeOne(t, EncodeEvent(Event{Surface: "b", Kind: EventCommand, Command: &Command{Name: "undo", Count: 1}})))
	if one.Command.Count != 1 {
		t.Errorf("a command without a count counts %d", one.Command.Count)
	}
	p, err := PlacementOf(decodeOne(t, Place("b", Placement{Cols: 10, Rows: 5, Paced: On})))
	if err != nil || p.Paced != On {
		t.Errorf("P: %v %v", p.Paced, err)
	}
	if got := Ready("b"); got != EncodePlain(Control{{"a", "ready"}, {"s", "b"}, {"q", "2"}}, nil) {
		t.Errorf("ready: %q", got)
	}
}

// A pen's pressures read as any msgpack number: float32, float64, or an
// int for a whole 0 or 1 (a JavaScript encoder writes that); and a precise
// step's ints at any width.
func TestPacedPressureWidths(t *testing.T) {
	// {"c":0,"r":0,"x":300,"y":1,"pts":[[300,1,70000]],"pr":[f32 0.5, f64 0.25, int 1]}
	b := []byte{0x86,
		0xa1, 'c', 0x00, 0xa1, 'r', 0x00,
		0xa1, 'x', 0xcd, 0x01, 0x2c, 0xa1, 'y', 0x01,
		0xa3, 'p', 't', 's', 0x91, 0x93, 0xcd, 0x01, 0x2c, 0x01, 0xce, 0x00, 0x01, 0x11, 0x70,
		0xa2, 'p', 'r', 0x93, 0xca, 0x3f, 0x00, 0x00, 0x00, 0xcb, 0x3f, 0xd0, 0, 0, 0, 0, 0, 0, 0x01,
	}
	e, ok := EventOf(Message{Control: Control{{"a", "ev"}, {"s", "b"}, {"e", EventDrag}, {"t", "c"}}, Payload: b})
	if !ok || e.Drag == nil {
		t.Fatalf("dropped: %v %+v", ok, e)
	}
	if want := []float64{0.5, 0.25, 1}; !reflect.DeepEqual(e.Drag.Pressures, want) {
		t.Errorf("pressures %v, want %v", e.Drag.Pressures, want)
	}
	if want := []Point{{300, 1, 70000}}; !reflect.DeepEqual(e.Drag.Points, want) {
		t.Errorf("points %v, want %v", e.Drag.Points, want)
	}
}
