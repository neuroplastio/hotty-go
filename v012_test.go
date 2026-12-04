package hotty

import (
	"reflect"
	"slices"
	"testing"
)

// 0.12's wire: a dragend's translation, velocity and to, a gesture's
// rotation, a gestureend's translation, origin and to, a wheel's offset,
// a wheelend, a coastcancel and an aim go out and come back as they were.
func TestFeedbackWire(t *testing.T) {
	for _, e := range []Event{
		{Surface: "b", Kind: EventDragEnd, Target: "card", Drag: &Drag{Col: 3, Row: 4},
			Translation: &Vec2{-120.5, 8}, Velocity: &Vec2{-1.25, 0}, To: "left"},
		{Surface: "b", Kind: EventDragEnd, Target: "card", Cut: true, Drag: &Drag{Col: 1, Row: 0},
			Translation: &Vec2{0, 0}, Velocity: &Vec2{0, 0}},
		{Surface: "b", Kind: EventDragEnd, Target: "pen", Drag: &Drag{Col: 2, Row: 2, X: 13, Y: 9, HasX: true, HasY: true,
			Points: []Point{{13, 9, 5}}}, Translation: &Vec2{4, 2.5}, Velocity: &Vec2{0.5, 0.25}},
		{Surface: "b", Kind: EventGesture, Target: "map", Gesture: &Gesture{Col: 6, Row: 1, Scale: 1.5, Rotation: -22.5, Fingers: 2}},
		{Surface: "b", Kind: EventAim, Target: "card", To: "right"},
		{Surface: "b", Kind: EventAim, Target: "card"},
		{Surface: "b", Kind: EventCoastCancel, Target: "world", Translation: &Vec2{-310.25, 42}},
		{Surface: "b", Kind: EventCoastCancel, Target: "world"},
		{Surface: "b", Kind: EventWheelEnd, Target: "sheet", Translation: &Vec2{0, -240.5}, To: "full"},
		{Surface: "b", Kind: EventWheelEnd, Target: "sheet", Translation: &Vec2{12, 0}},
		{Surface: "b", Kind: EventWheelEnd, Target: "sheet"},
		{Surface: "b", Kind: EventGestureEnd, Target: "world", Gesture: &Gesture{Col: 6, Row: 1, Scale: 2.25, Rotation: 0, Fingers: 1},
			Translation: &Vec2{12.5, -3}, Origin: &Vec2{140, 96.5}},
		{Surface: "b", Kind: EventGestureEnd, Target: "world", Gesture: &Gesture{Col: 6, Row: 1, Scale: 0.3, Fingers: 1},
			Translation: &Vec2{4, 2}, Origin: &Vec2{100, 50}, To: "0.25"},
		{Surface: "b", Kind: EventWheel, Target: "world", Mods: ModCtrl, Wheel: &Wheel{DY: -120, Col: 4, Row: 2}, Offset: &Vec2{88.5, 40}},
		{Surface: "b", Kind: EventWheel, Target: "world", Wheel: &Wheel{DX: 3, DY: 1.5, Col: 4, Row: 2, Precise: true}},
	} {
		got, ok := EventOf(decodeOne(t, EncodeEvent(e)))
		got.Detail = nil
		if !ok || !reflect.DeepEqual(got, e) {
			t.Errorf("%s: got %+v, want %+v", e.Kind, got, e)
		}
	}
}

// A detail from a 0.11 host has none of 0.12's fields; one with a pair
// that is not two floats does not decode (SPEC §3.3); a gesture's angle,
// from a 0.11 host, is its rotation, and rotation wins over it.
func TestFeedbackDetails(t *testing.T) {
	ev := func(kind, target, detail string) Event {
		e, _ := EventOf(host(Control{{"a", "ev"}, {"s", "b"}, {"e", kind}, {"t", target}}, detail))
		return e
	}
	if e := ev("dragend", "c", `{"c":1,"r":2}`); e.Drag == nil || e.Translation != nil || e.Velocity != nil || e.To != "" {
		t.Errorf("a 0.11 dragend: %+v", e)
	}
	if e := ev("dragend", "c", `{"c":1,"r":2,"translation":[1.5],"velocity":[0.5,0.25]}`); e.Drag != nil || e.Translation != nil || e.Velocity != nil {
		t.Errorf("a dragend with a short pair: %+v", e)
	}
	if e := ev("dragend", "c", `{"c":1,"r":2,"translation":[-3.5,10.0],"velocity":[0.0,-2.5],"to":"down"}`); e.Drag == nil ||
		*e.Translation != (Vec2{-3.5, 10}) || *e.Velocity != (Vec2{0, -2.5}) || e.To != "down" {
		t.Errorf("a dragend with translation, velocity and to: %+v", e)
	}
	for detail, want := range map[string]float64{
		`{"c":1,"r":1,"angle":30.0,"fingers":2}`:                  30,
		`{"c":1,"r":1,"rotation":30.0,"fingers":2}`:               30,
		`{"c":1,"r":1,"rotation":-15.0,"angle":30.0,"fingers":2}`: -15,
	} {
		if g := ev("gesture", "m", detail).Gesture; g == nil || g.Rotation != want {
			t.Errorf("%s: %+v", detail, g)
		}
	}
	if e := ev("aim", "card", `{"to":"up"}`); e.To != "up" {
		t.Errorf("an aim: %+v", e)
	}
	if e := ev("coastcancel", "world", `{"translation":[-12.5,300.0]}`); e.Translation == nil || *e.Translation != (Vec2{-12.5, 300}) || e.Drag != nil {
		t.Errorf("a coastcancel: %+v", e)
	}
	if e := ev("coastcancel", "world", `{"translation":[1.5]}`); e.Translation != nil {
		t.Errorf("a coastcancel with a short pair: %+v", e)
	}
	if e := ev("wheelend", "sheet", `{"translation":[0.0,-96.5],"to":"half"}`); e.Translation == nil || *e.Translation != (Vec2{0, -96.5}) || e.To != "half" {
		t.Errorf("a wheelend: %+v", e)
	}
	if e := ev("wheelend", "sheet", `{"translation":[4.0,1.0,2.0],"to":"half"}`); e.Translation != nil || e.To != "" {
		t.Errorf("a wheelend with a long pair: %+v", e)
	}
	e := ev("gestureend", "world", `{"c":1,"r":1,"scale":2.0,"rotation":0.0,"fingers":1,"translation":[-4.0,7.5],"origin":[120.0,64.25]}`)
	if e.Gesture == nil || e.Gesture.Scale != 2 || *e.Translation != (Vec2{-4, 7.5}) || *e.Origin != (Vec2{120, 64.25}) {
		t.Errorf("a gestureend with translation and origin: %+v", e)
	}
	if e := ev("gestureend", "world", `{"c":1,"r":1,"fingers":1,"translation":[1.0,2.0,3.0]}`); e.Gesture != nil || e.Translation != nil {
		t.Errorf("a gestureend with a long pair: %+v", e)
	}
	if e := ev("gestureend", "world", `{"c":1,"r":1,"fingers":1}`); e.Gesture == nil || e.Translation != nil || e.Origin != nil {
		t.Errorf("a 0.11 gestureend: %+v", e)
	}
	if e := ev("wheel", "world", `{"dx":0.0,"dy":-100.0,"c":3,"r":2,"mods":4,"precise":false,"offset":[33.5,18.0]}`); e.Wheel == nil || e.Wheel.DY != -100 || *e.Offset != (Vec2{33.5, 18}) {
		t.Errorf("a wheel with offset: %+v", e)
	}
	if e := ev("wheel", "world", `{"dx":0.0,"dy":-100.0,"c":3,"r":2,"precise":false,"offset":[33.5]}`); e.Wheel != nil || e.Offset != nil {
		t.Errorf("a wheel with a short offset: %+v", e)
	}
}

// A gesture goes with angle in a session before 0.12 and with rotation in
// one of 0.12, and reads back the same; a Detail goes as it came.
func TestEncodeEventForVersion(t *testing.T) {
	e := Event{Surface: "b", Kind: EventGestureEnd, Target: "map", Gesture: &Gesture{Col: 6, Row: 1, Scale: 1.5, Rotation: -22.5, Fingers: 1}}
	for v, key := range map[string]string{"0.11": "angle", "0.12": "rotation", "": "rotation"} {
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
