package hotty

import (
	"reflect"
	"slices"
	"testing"
)

// 0.12's wire: a dragend's translation, velocity and to, a gesture's
// rotation, and a heading go out and come back as they were.
func TestFeedbackWire(t *testing.T) {
	for _, e := range []Event{
		{Surface: "b", Kind: EventDragEnd, Target: "card", Drag: &Drag{Col: 3, Row: 4,
			Translation: [2]float64{-120.5, 8}, HasTranslation: true, Velocity: [2]float64{-1.25, 0}, HasVelocity: true, To: "left"}},
		{Surface: "b", Kind: EventDragEnd, Target: "card", Cut: true, Drag: &Drag{Col: 1, Row: 0,
			Translation: [2]float64{0, 0}, HasTranslation: true, Velocity: [2]float64{0, 0}, HasVelocity: true}},
		{Surface: "b", Kind: EventDragEnd, Target: "pen", Drag: &Drag{Col: 2, Row: 2, X: 13, Y: 9, HasX: true, HasY: true,
			Points: []Point{{13, 9, 5}}, Translation: [2]float64{4, 2.5}, HasTranslation: true, Velocity: [2]float64{0.5, 0.25}, HasVelocity: true}},
		{Surface: "b", Kind: EventGesture, Target: "map", Gesture: &Gesture{Col: 6, Row: 1, Scale: 1.5, Rotation: -22.5, Fingers: 2}},
		{Surface: "b", Kind: EventHeading, Target: "card", Heading: &Heading{To: "right"}},
		{Surface: "b", Kind: EventHeading, Target: "card", Heading: &Heading{}},
		{Surface: "b", Kind: EventCoastEnd, Target: "world", Drag: &Drag{Translation: [2]float64{-310.25, 42}, HasTranslation: true}},
		{Surface: "b", Kind: EventCoastEnd, Target: "world", Drag: &Drag{}},
		{Surface: "b", Kind: EventWheelEnd, Target: "sheet", Drag: &Drag{Translation: [2]float64{0, -240.5}, HasTranslation: true, To: "full"}},
		{Surface: "b", Kind: EventWheelEnd, Target: "sheet", Drag: &Drag{Translation: [2]float64{12, 0}, HasTranslation: true}},
		{Surface: "b", Kind: EventWheelEnd, Target: "sheet", Drag: &Drag{}},
		{Surface: "b", Kind: EventGestureEnd, Target: "world", Gesture: &Gesture{Col: 6, Row: 1, Scale: 2.25, Rotation: 0, Fingers: 1,
			Translation: [2]float64{12.5, -3}, HasTranslation: true, Origin: [2]float64{140, 96.5}, HasOrigin: true}},
		{Surface: "b", Kind: EventGestureEnd, Target: "world", Gesture: &Gesture{Col: 6, Row: 1, Scale: 0.3, Fingers: 1,
			Translation: [2]float64{4, 2}, HasTranslation: true, Origin: [2]float64{100, 50}, HasOrigin: true, To: "0.25"}},
		{Surface: "b", Kind: EventWheel, Target: "world", Mods: ModCtrl, Wheel: &Wheel{DY: -120, Col: 4, Row: 2,
			Offset: [2]float64{88.5, 40}, HasOffset: true}},
		{Surface: "b", Kind: EventWheel, Target: "world", Wheel: &Wheel{DX: 3, DY: 1.5, Col: 4, Row: 2, Precise: true}},
	} {
		got, ok := EventOf(decodeOne(t, EncodeEvent(e)))
		got.Detail = nil
		if !ok || !reflect.DeepEqual(got, e) {
			t.Errorf("%s: got %+v, want %+v", e.Kind, got, e)
		}
	}
}

// A dragend from a 0.11 host has no translation or velocity, and one
// whose pair is not two floats is read without it; a gesture's angle,
// from a host before 0.12, is its rotation, and rotation wins over it.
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
	if g.Gesture == nil || g.Gesture.Rotation != 30 {
		t.Errorf("a gesture's angle: %+v", g.Gesture)
	}
	g, _ = EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", "gesture"}, {"t", "m"}}, `{"c":1,"r":1,"rotation":-15.0,"angle":30.0,"fingers":2}`))
	if g.Gesture == nil || g.Gesture.Rotation != -15 {
		t.Errorf("a gesture's rotation and angle: %+v", g.Gesture)
	}
	r, _ := EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", "gesture"}, {"t", "m"}}, `{"c":1,"r":1,"rotation":30.0,"fingers":2}`))
	if r.Gesture == nil || r.Gesture.Rotation != 30 {
		t.Errorf("a gesture's rotation: %+v", r.Gesture)
	}
	hd, _ := EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", "heading"}, {"t", "card"}}, `{"to":"up"}`))
	if hd.Heading == nil || *hd.Heading != (Heading{To: "up"}) {
		t.Errorf("a heading: %+v", hd.Heading)
	}
}

// A coastend reads where the coast stopped; a wheelend the wheels' sum and
// where a release settled; a gestureend its centre's translation and
// origin; a wheel the pointer's offset. A pair that is not
// two floats is read without it, and a 0.11 host's details have none.
func TestCanvasDetails(t *testing.T) {
	ev := func(kind, target, detail string) Event {
		e, _ := EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", kind}, {"t", target}}, detail))
		return e
	}
	if c := ev("coastend", "world", `{"translation":[-12.5,300.0]}`); c.Drag == nil || !c.Drag.HasTranslation || c.Drag.Translation != [2]float64{-12.5, 300} {
		t.Errorf("a coastend: %+v", c.Drag)
	}
	if c := ev("coastend", "world", `{"translation":[1.5]}`); c.Drag == nil || c.Drag.HasTranslation {
		t.Errorf("a coastend with a short pair: %+v", c.Drag)
	}
	if w := ev("wheelend", "sheet", `{"translation":[0.0,-96.5],"to":"half"}`); w.Drag == nil || !w.Drag.HasTranslation || w.Drag.Translation != [2]float64{0, -96.5} || w.Drag.To != "half" {
		t.Errorf("a wheelend: %+v", w.Drag)
	}
	if w := ev("wheelend", "sheet", `{"translation":[4.0,1.0,2.0]}`); w.Drag == nil || w.Drag.HasTranslation || w.Drag.To != "" {
		t.Errorf("a wheelend with a bad pair and no policy: %+v", w.Drag)
	}
	g := ev("gestureend", "world", `{"c":1,"r":1,"scale":2.0,"rotation":0.0,"fingers":1,"translation":[-4.0,7.5],"origin":[120.0,64.25]}`)
	if d := g.Gesture; d == nil || d.Scale != 2 || !d.HasTranslation || d.Translation != [2]float64{-4, 7.5} || !d.HasOrigin || d.Origin != [2]float64{120, 64.25} {
		t.Errorf("a gestureend with translation and origin: %+v", g.Gesture)
	}
	g = ev("gestureend", "world", `{"c":1,"r":1,"fingers":1,"translation":[1.0,2.0,3.0],"origin":[]}`)
	if d := g.Gesture; d == nil || d.HasTranslation || d.HasOrigin {
		t.Errorf("a gestureend with bad pairs: %+v", g.Gesture)
	}
	g = ev("gestureend", "world", `{"c":1,"r":1,"fingers":1}`)
	if d := g.Gesture; d == nil || d.HasTranslation || d.HasOrigin {
		t.Errorf("a 0.11 gestureend: %+v", g.Gesture)
	}
	w := ev("wheel", "world", `{"dx":0.0,"dy":-100.0,"c":3,"r":2,"mods":4,"precise":false,"offset":[33.5,18.0]}`)
	if d := w.Wheel; d == nil || d.DY != -100 || !d.HasOffset || d.Offset != [2]float64{33.5, 18} {
		t.Errorf("a wheel with offset: %+v", w.Wheel)
	}
	w = ev("wheel", "world", `{"dx":0.0,"dy":-100.0,"c":3,"r":2,"precise":false,"offset":[33.5]}`)
	if d := w.Wheel; d == nil || d.HasOffset {
		t.Errorf("a wheel with a short offset: %+v", w.Wheel)
	}
}

// A gesture goes with angle in a session before 0.12 and with rotation in
// one of 0.12, and reads back the same; a Detail goes as it came.
func TestEncodeEventForVersion(t *testing.T) {
	e := Event{Surface: "b", Kind: EventGestureEnd, Target: "map", Gesture: &Gesture{Col: 6, Row: 1, Scale: 1.5, Rotation: -22.5, Fingers: 1}}
	for v, key := range map[string]string{"0.10": "angle", "0.11": "angle", "0.12": "rotation", "": "rotation"} {
		enc := EncodeEventFor(e, v)
		m := decodeOne(t, enc)
		fields := rawFields(m.Payload)
		if !slices.ContainsFunc(fields, func(f rawField) bool { return f.key == key }) ||
			slices.ContainsFunc(fields, func(f rawField) bool { return f.key != key && (f.key == "angle" || f.key == "rotation") }) {
			t.Errorf("v=%q: %v, want %s", v, fields, key)
		}
		got, _ := EventOf(m)
		if got.Detail = nil; !reflect.DeepEqual(got, e) {
			t.Errorf("v=%q: got %+v", v, got)
		}
		if got, _ := EventOf(m); EncodeEventFor(got, "0.12") != enc {
			t.Errorf("v=%q: a Detail is written again", v)
		}
	}
	if EncodeEvent(e) != EncodeEventFor(e, Version) {
		t.Error("EncodeEvent is not EncodeEventFor in Version")
	}
}
