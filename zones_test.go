package hotty

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/tinylib/msgp/msgp"
)

// Zones writes a=zones with its areas, the opt-ins it does not ask for
// left out, and ZonesOf reads them back (SPEC §9.13).
func TestZonesRoundTrip(t *testing.T) {
	zones := []Zone{
		{ID: "work", C: 2, R: 1, W: 20, H: 10, Gesture: true, Wheel: []int{ModSuper}},
		{ID: "head", C: 3, R: 2, W: 8, H: 1, Swipe: true},
	}
	m := decodeOne(t, Zones(zones, N(7)))
	if Get(m.Control, "a") != "zones" || Get(m.Control, "n") != "7" {
		t.Fatalf("control %v", m.Control)
	}
	if want := body(`{"areas":[{"id":"work","c":2,"r":1,"w":20,"h":10,"gesture":true,"wheel":[8]},{"id":"head","c":3,"r":2,"w":8,"h":1,"swipe":true}]}`); !sameValue(t, m.Payload, want) {
		t.Errorf("body %x, want %x", m.Payload, want)
	}
	got, err := ZonesOf(m)
	if err != nil || !reflect.DeepEqual(got, zones) {
		t.Errorf("ZonesOf: %+v (%v), want %+v", got, err, zones)
	}
	for _, clear := range []string{Zones(nil), Zones([]Zone{})} {
		m := decodeOne(t, clear)
		if len(m.Payload) != 0 {
			t.Errorf("a clear has a body: %x", m.Payload)
		}
		if got, err := ZonesOf(m); got != nil || err != nil {
			t.Errorf("a clear reads as %v (%v)", got, err)
		}
	}
	empty := Message{Control: Control{{"a", "zones"}}, Payload: body(`{"areas":[]}`)}
	if got, err := ZonesOf(empty); got != nil || err != nil {
		t.Errorf("an empty list reads as %v (%v)", got, err)
	}
}

// ZonesOf refuses a list that is wrong anywhere, as EINVAL (SPEC §9.13).
func TestZonesOfInvalid(t *testing.T) {
	ok := `{"id":"a","c":0,"r":0,"w":1,"h":1,"swipe":true}`
	many := make([]string, ZonesMax+1)
	for i := range many {
		many[i] = strings.Replace(ok, `"a"`, `"a`+string(rune('a'+i%26))+strings.Repeat("x", i/26)+`"`, 1)
	}
	for _, tc := range []struct{ name, js string }{
		{"no map", `[1]`},
		{"no areas", `{}`},
		{"areas no array", `{"areas":1}`},
		{"no id", `{"areas":[{"c":0,"r":0,"w":1,"h":1,"swipe":true}]}`},
		{"no h", `{"areas":[{"id":"a","c":0,"r":0,"w":1,"swipe":true}]}`},
		{"id no str", `{"areas":[{"id":1,"c":0,"r":0,"w":1,"h":1,"swipe":true}]}`},
		{"bad id", `{"areas":[{"id":"a:b","c":0,"r":0,"w":1,"h":1,"swipe":true}]}`},
		{"empty id", `{"areas":[{"id":"","c":0,"r":0,"w":1,"h":1,"swipe":true}]}`},
		{"id twice", `{"areas":[` + ok + `,` + ok + `]}`},
		{"c under 0", `{"areas":[{"id":"a","c":-1,"r":0,"w":1,"h":1,"swipe":true}]}`},
		{"r under 0", `{"areas":[{"id":"a","c":0,"r":-1,"w":1,"h":1,"swipe":true}]}`},
		{"w 0", `{"areas":[{"id":"a","c":0,"r":0,"w":0,"h":1,"swipe":true}]}`},
		{"h 0", `{"areas":[{"id":"a","c":0,"r":0,"w":1,"h":0,"swipe":true}]}`},
		{"c past 2^53-1", `{"areas":[{"id":"a","c":9007199254740992,"r":0,"w":1,"h":1,"swipe":true}]}`},
		{"no opt-in", `{"areas":[{"id":"a","c":0,"r":0,"w":1,"h":1}]}`},
		{"false opt-ins", `{"areas":[{"id":"a","c":0,"r":0,"w":1,"h":1,"swipe":false,"gesture":false,"wheel":[]}]}`},
		{"swipe no bool", `{"areas":[{"id":"a","c":0,"r":0,"w":1,"h":1,"swipe":1}]}`},
		{"mask 0", `{"areas":[{"id":"a","c":0,"r":0,"w":1,"h":1,"wheel":[0]}]}`},
		{"mask 16", `{"areas":[{"id":"a","c":0,"r":0,"w":1,"h":1,"wheel":[16]}]}`},
		{"mask twice", `{"areas":[{"id":"a","c":0,"r":0,"w":1,"h":1,"wheel":[8,8]}]}`},
		{"mask float", `{"areas":[{"id":"a","c":0,"r":0,"w":1,"h":1,"wheel":[8.0]}]}`},
		{"too many", `{"areas":[` + strings.Join(many, ",") + `]}`},
	} {
		m := Message{Control: Control{{"a", "zones"}, {"n", "1"}}, Payload: body(tc.js)}
		got, err := ZonesOf(m)
		var e *Error
		if !errors.As(err, &e) || e.Code != EINVAL || e.Re != "zones" || got != nil {
			t.Errorf("%s: %v (%v), want EINVAL", tc.name, got, err)
		}
	}
	if _, err := ZonesOf(Message{Control: Control{{"a", "touch"}}}); err == nil {
		t.Error("ZonesOf took a touch command")
	}
	// The largest cells a body holds, and every mask once.
	big := Message{Control: Control{{"a", "zones"}}, Payload: body(`{"areas":[{"id":"a","c":9007199254740991,"r":0,"w":9007199254740991,"h":1,"wheel":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15]}]}`)}
	// Clamped to the largest int where int has 32 bits.
	far := int(min(int64(1<<53-1), math.MaxInt))
	if got, err := ZonesOf(big); err != nil || len(got) != 1 || got[0].C != far || got[0].W != far || got[0].R != 0 || len(got[0].Wheel) != 15 {
		t.Errorf("the largest zone: %+v (%v)", got, err)
	}
	if got, err := ZonesOf(Message{Control: Control{{"a", "zones"}}, Payload: body(`{"areas":[` + strings.Join(many[:ZonesMax], ",") + `]}`)}); err != nil || len(got) != ZonesMax {
		t.Errorf("256 zones: %d (%v)", len(got), err)
	}
}

// A zone's events name no surface, and its swipe and cut ends read back as
// they were written (SPEC §9.13).
func TestZoneEvents(t *testing.T) {
	c, r := 7, 2
	for _, e := range []Event{
		{Kind: EventSwipeStart, Target: "head", C: &c, R: &r, Pointer: PointerTouch, Translation: &Vec2{}},
		{Kind: EventSwipe, Target: "head", C: &c, R: &r, Pointer: PointerMouse, Translation: &Vec2{X: -61.5, Y: 2}},
		{Kind: EventSwipeEnd, Target: "head", C: &c, R: &r, Pointer: PointerTouch, Translation: &Vec2{X: 2}, Cut: true},
		{Kind: EventSwipeEnd, Target: "head", C: &c, R: &r, Pointer: PointerTouch, Translation: &Vec2{X: 2}},
		{Kind: EventSwipeEnd, Target: "head", C: &c, R: &r, Pointer: PointerTouch, Translation: &Vec2{X: 2}, Velocity: &Vec2{X: 0.75, Y: -0.125}},
		{Kind: EventGestureEnd, Target: "work", Gesture: &Gesture{Col: 7, Row: 2, Scale: 0.75, Fingers: 2}, Translation: &Vec2{X: 9}, Origin: &Vec2{X: 70, Y: 40}, Cut: true},
		{Kind: EventWheel, Target: "work", Mods: ModSuper, Pointer: PointerMouse, Wheel: &Wheel{DY: 36, Col: 7, Row: 2}},
	} {
		s := EncodeEvent(e)
		if strings.Contains(s, ":s=") || !strings.HasPrefix(s, "\x1b]7279;a=ev:e="+e.Kind+":t=") {
			t.Errorf("%s: %q names a surface", e.Kind, s)
		}
		m := decodeOne(t, s)
		got, ok := EventOf(m)
		if !ok || got.Surface != "" || got.Target != e.Target || got.Cut != e.Cut || got.Pointer != e.Pointer ||
			!reflect.DeepEqual(got.Translation, e.Translation) || !reflect.DeepEqual(got.Velocity, e.Velocity) || !reflect.DeepEqual(got.Gesture, e.Gesture) || !reflect.DeepEqual(got.Wheel, e.Wheel) {
			t.Errorf("%s: read back as %+v", e.Kind, got)
		}
		if e.C != nil && (got.C == nil || *got.C != c || *got.R != r || got.At == nil || *got.At != (Cell{Col: c, Row: r})) {
			t.Errorf("%s: start cell %v %v", e.Kind, got.C, got.R)
		}
	}
	// A swipe with no translation set starts at [0, 0]; one with no cell
	// has no detail; At stands for C and R.
	m := decodeOne(t, EncodeEvent(Event{Kind: EventSwipeStart, Target: "head", At: &Cell{Col: 3, Row: 4}, Pointer: PointerTouch}))
	if got, _ := EventOf(m); got.Translation == nil || *got.Translation != (Vec2{}) || *got.C != 3 || *got.R != 4 {
		t.Errorf("a bare swipestart reads as %+v", got)
	}
	if m := decodeOne(t, EncodeEvent(Event{Kind: EventSwipe, Target: "head"})); len(m.Payload) != 0 {
		t.Errorf("a swipe with no cell has a detail: %x", m.Payload)
	}
	// Cut is a swipeend's and a gestureend's only, as written and as read,
	// and a swipe's velocity its end's.
	m = decodeOne(t, EncodeEvent(Event{Kind: EventSwipe, Target: "head", C: &c, R: &r, Velocity: &Vec2{X: 1}, Cut: true}))
	if strings.Contains(string(m.Payload), "cut") || strings.Contains(string(m.Payload), "velocity") {
		t.Errorf("a swipe writes cut or velocity: %x", m.Payload)
	}
	odd := Message{Control: Control{{"a", "ev"}, {"e", EventGesture}, {"t", "work"}}, Payload: body(`{"c":1,"r":1,"fingers":2,"cut":true}`)}
	if got, _ := EventOf(odd); got.Cut {
		t.Error("a gesture read as cut")
	}
	// A surface's event still names it.
	if s := EncodeEvent(Event{Surface: "x", Kind: EventGestureEnd, Target: "g", Gesture: &Gesture{Scale: 1, Fingers: 2}, Cut: true}); !strings.HasPrefix(s, "\x1b]7279;a=ev:s=x:e=gestureend:t=g;") {
		t.Errorf("a surface's gestureend: %q", s)
	}
}

// sameValue reports whether two msgpack bodies hold the same value, keys
// in any order.
func sameValue(t *testing.T, a, b []byte) bool {
	t.Helper()
	av, _, aerr := msgp.ReadIntfBytes(a)
	bv, _, berr := msgp.ReadIntfBytes(b)
	if aerr != nil || berr != nil {
		t.Fatalf("bodies %x %x: %v %v", a, b, aerr, berr)
	}
	return reflect.DeepEqual(av, bv)
}
