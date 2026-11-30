package hotty

import (
	"reflect"
	"testing"
)

// V11-01's provisional wire: a precise drag's points and pressures, a
// dragend's tail, a command's count, the P flag and a=ready go out and
// come back as they were.
func TestPacedWire(t *testing.T) {
	for _, e := range []Event{
		{Surface: "b", Kind: EventDrag, Target: "c", Drag: &Drag{Col: 3, Row: 4, X: 12, Y: 9, HasX: true, HasY: true,
			Points: []Point{{10, 8, 1}, {11, 9, 2}, {12, 9, 4}}, Pressures: []float32{0.25, 0.5, 0.75}}},
		{Surface: "b", Kind: EventDragEnd, Target: "c", Drag: &Drag{Col: 3, Row: 4, X: 13, Y: 9, HasX: true, HasY: true,
			Points: []Point{{13, 9, 5}}}},
		{Kind: EventCommand, Command: &Command{Name: "undo", Key: "ctrl+z", Count: 4}},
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
