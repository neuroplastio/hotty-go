package hotty

import (
	"reflect"
	"testing"
)

// 0.12's wire: a dragend's translation, velocity and to, a gesture's
// rotation, and the scroll snap events go out and come back as they were.
func TestFeedbackWire(t *testing.T) {
	for _, e := range []Event{
		{Surface: "b", Kind: EventDragEnd, Target: "card", Drag: &Drag{Col: 3, Row: 4,
			Translation: [2]float64{-120.5, 8}, HasTranslation: true, Velocity: [2]float64{-1.25, 0}, HasVelocity: true, To: "left"}},
		{Surface: "b", Kind: EventDragEnd, Target: "card", Cut: true, Drag: &Drag{Col: 1, Row: 0,
			Translation: [2]float64{0, 0}, HasTranslation: true, Velocity: [2]float64{0, 0}, HasVelocity: true}},
		{Surface: "b", Kind: EventDragEnd, Target: "pen", Drag: &Drag{Col: 2, Row: 2, X: 13, Y: 9, HasX: true, HasY: true,
			Points: []Point{{13, 9, 5}}, Translation: [2]float64{4, 2.5}, HasTranslation: true, Velocity: [2]float64{0.5, 0.25}, HasVelocity: true}},
		{Surface: "b", Kind: EventGesture, Target: "map", Gesture: &Gesture{Col: 6, Row: 1, Scale: 1.5, Rotation: -22.5, Fingers: 2}},
		{Surface: "b", Kind: EventScrollSnapChanging, Target: "sheet", Snap: &Snap{Block: "half"}},
		{Surface: "b", Kind: EventScrollSnapChanging, Target: "card", Snap: &Snap{To: "right"}},
		{Surface: "b", Kind: EventScrollSnapChange, Target: "pages", Snap: &Snap{Block: "p2", Inline: "c1"}},
		{Surface: "b", Kind: EventScrollSnapChange, Target: "pages", Snap: &Snap{}},
	} {
		got, ok := EventOf(decodeOne(t, EncodeEvent(e)))
		got.Detail = nil
		if !ok || !reflect.DeepEqual(got, e) {
			t.Errorf("%s: got %+v, want %+v", e.Kind, got, e)
		}
	}
}

// A dragend from a 0.11 host has no translation or velocity, and one
// whose pair is not two floats is read without it; a gesture's angle is
// not its rotation.
func TestFeedbackDetails(t *testing.T) {
	old, _ := EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", "dragend"}, {"t", "c"}}, `{"c":1,"r":2}`))
	if d := old.Drag; d == nil || d.HasTranslation || d.HasVelocity || d.To != "" {
		t.Errorf("a 0.11 dragend: %+v", old.Drag)
	}
	short, _ := EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", "dragend"}, {"t", "c"}}, `{"c":1,"r":2,"translation":[1.5],"velocity":[0.5,0.25,1.5]}`))
	if d := short.Drag; d == nil || d.Col != 1 || d.HasTranslation || d.HasVelocity {
		t.Errorf("a dragend with short pairs: %+v", short.Drag)
	}
	both, _ := EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", "dragend"}, {"t", "c"}}, `{"c":1,"r":2,"translation":[-3.5,10.0],"velocity":[0.0,-2.5],"to":"down"}`))
	if d := both.Drag; d == nil || d.Translation != [2]float64{-3.5, 10} || d.Velocity != [2]float64{0, -2.5} || d.To != "down" {
		t.Errorf("a dragend with translation, velocity and to: %+v", both.Drag)
	}
	g, _ := EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", "gesture"}, {"t", "m"}}, `{"c":1,"r":1,"angle":30.0,"fingers":2}`))
	if g.Gesture == nil || g.Gesture.Rotation != 0 {
		t.Errorf("a gesture's angle: %+v", g.Gesture)
	}
	r, _ := EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", "gesture"}, {"t", "m"}}, `{"c":1,"r":1,"rotation":30.0,"fingers":2}`))
	if r.Gesture == nil || r.Gesture.Rotation != 30 {
		t.Errorf("a gesture's rotation: %+v", r.Gesture)
	}
	sn, _ := EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", "scrollsnapchange"}, {"t", "pages"}}, `{"inline":"c3"}`))
	if sn.Snap == nil || *sn.Snap != (Snap{Inline: "c3"}) {
		t.Errorf("a scrollsnapchange: %+v", sn.Snap)
	}
}
