package hotty

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tinylib/msgp/msgp"
)

// The commands of a stage go out as SPEC §9.12 has them, and read back.
func TestStageCommands(t *testing.T) {
	src := decodeOne(t, Source("frame", "scene", 80, 24, "<p>hi</p>", N(3)))
	if want := (Control{{"a", "doc"}, {"s", "frame"}, {"c", "80"}, {"r", "24"}, {"source", "scene"}, {"n", "3"}}); !slices.Equal(src.Control, want) || string(src.Payload) != "<p>hi</p>" {
		t.Errorf("Source: %v %q", src.Control, src.Payload)
	}
	if stage, c, r, ok, err := SourceOf(src); stage != "scene" || c != 80 || r != 24 || !ok || err != nil {
		t.Errorf("SourceOf: %q %d %d %v %v", stage, c, r, ok, err)
	}
	if _, _, _, ok, err := SourceOf(decodeOne(t, Doc("frame", "x"))); ok || err != nil {
		t.Errorf("an ordinary doc is a source: %v %v", ok, err)
	}
	for _, bad := range []string{Source("a", "a", 1, 1, ""), Source("a", "b", 0, 1, ""), Source("a", "b", 1, 1001, ""), Source("a", "b.c", 1, 1, "")} {
		if _, _, _, ok, err := SourceOf(decodeOne(t, bad)); ok || err == nil {
			t.Errorf("%q is a source", bad)
		}
	}
	if got := decodeOne(t, Cells("grid", Ack(2))); !slices.Equal(got.Control, Control{{"a", "cells"}, {"s", "grid"}, {"ack", "2"}}) || len(got.Payload) != 0 {
		t.Errorf("Cells: %v", got)
	}
}

func ptr[T any](v T) *T { return &v }

func aPlan() MotionPlan {
	return MotionPlan{
		Rev: 2, MS: ptr(0), Reveal: "forest", Ack: "enter", Shift: Vec2{X: -0.5, Y: 10},
		Views: []MotionView{
			{ID: "back", Src: "rail", R: &Rect{0, 0, 80, 40}, Clip: &Rect{0, 0, 40.5, 40}, Alpha: ptr(0.0), Scroll: "rail"},
			{ID: "pane", Cells: "grid", Src: "ink", Hit: &MotionHit{Tap: "go", Left: "enter", Right: "r", Up: "u", Down: "d", Reorder: "o", Resize: "z", Tip: "t"}},
		},
		Routes: map[string]MotionRoute{
			"enter":  {Views: []MotionView{{ID: "pane", Src: "ink", R: &Rect{12.5, 20, 900, 540}}}, Shift: Vec2{X: -300}, Distance: ptr(300.0), Threshold: ptr(0.0)},
			"forest": {Views: []MotionView{{ID: "pane", Src: "ink", World: true, R: &Rect{-1e6, 0, 1e6, 1}}}, Camera: &Camera{1, 2.25, 0.5}},
		},
	}
}

// A plan goes out and comes back as it was, always the same bytes, its
// whole numbers as ints.
func TestMotionPlan(t *testing.T) {
	p := aPlan()
	out := Motion("scene", 120, 36, p)
	m := decodeOne(t, out)
	if want := (Control{{"a", "place"}, {"s", "scene"}, {"c", "120"}, {"r", "36"}, {"C", "1"}, {"motion", "1"}}); !slices.Equal(m.Control, want) {
		t.Errorf("Motion: %v", m.Control)
	}
	got, err := MotionOf(m)
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Errorf("got %+v (%v), want %+v", got, err, p)
	}
	for range 20 {
		if Motion("scene", 120, 36, p) != out {
			t.Fatal("a plan is not always the same bytes")
		}
	}
	if got := MotionHome("scene", 120, 36, p); got != "\x1b7\x1b[H"+out+"\x1b8" {
		t.Errorf("MotionHome is not Motion at home: %q", got)
	}
	if MotionBody("scene", 120, 36, m.Payload) != out {
		t.Error("MotionBody is not Motion")
	}
	small := decodeOne(t, Motion("s", 1, 1, MotionPlan{Rev: 1, Views: []MotionView{{ID: "a", R: &Rect{0, 0, 8, 4}}}}))
	// Compared as values: body writes a JSON object's keys in map order.
	want := body(`{"rev":1,"views":[{"id":"a","r":[0,0,8,4]}]}`)
	gv, _, gerr := msgp.ReadIntfBytes(small.Payload)
	wv, _, werr := msgp.ReadIntfBytes(want)
	if gerr != nil || werr != nil || !reflect.DeepEqual(gv, wv) {
		t.Errorf("a small plan: %x, want %x", small.Payload, want)
	}
}

// MotionOf takes ints and floats, and refuses what a host does.
func TestMotionOf(t *testing.T) {
	of := func(plan string) error {
		_, err := MotionOf(decodeOne(t, MotionBody("scene", 10, 10, body(plan))))
		return err
	}
	for _, ok := range []string{
		`{"rev":1,"views":[]}`,
		`{"rev":1,"views":[{"id":"a.b-c_D","r":[0.5,-1,2.0,3],"alpha":1,"later":[1]}],"more":{}}`,
		`{"rev":1,"views":[{"id":"a","cells":"grid","alpha":1.0}]}`,
		`{"rev":1,"views":[{"id":"a","world":true,"r":[0,0,1,1]}],"camera":[0,0,1.5],"routes":{"x":{"views":[],"distance":0,"threshold":1000000}}}`,
	} {
		if err := of(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	view := func(fields string) string { return `{"rev":1,"views":[{"id":"a",` + fields + `}]}` }
	long := strings.Repeat("a", 65)
	for _, bad := range []string{
		`{"views":[]}`, `{"rev":0,"views":[]}`, `{"rev":1.0,"views":[]}`, `{"rev":1,"views":{}}`,
		`{"rev":1,"views":[],"ms":-1}`, `{"rev":1,"views":[],"ms":2001}`, `{"rev":1,"views":[],"ack":"a b"}`, `{"rev":1,"views":[],"reveal":"` + long + `"}`,
		`{"rev":1,"views":[],"shift":[1]}`, `{"rev":1,"views":[],"shift":[1,1000001]}`, `{"rev":1,"views":[],"camera":[0,0,0.03]}`, `{"rev":1,"views":[],"camera":[0,0,1.6]}`,
		`{"rev":1,"views":[],"routes":[]}`, `{"rev":1,"views":[],"routes":{"":{"views":[]}}}`, `{"rev":1,"views":[],"routes":{"x":[]}}`,
		`{"rev":1,"views":[],"routes":{"x":{"views":[],"distance":-1}}}`, `{"rev":1,"views":[],"routes":{"x":{"views":[],"threshold":-0.5}}}`,
		`{"rev":1,"views":[],"routes":{"x":{"views":[{"id":"a","cells":"grid"}]}}}`,
		`{"rev":1,"views":[{"id":"a","r":[0,0,1,1]},{"id":"a","r":[0,0,1,1]}]}`, `{"rev":1,"views":[{"id":"","r":[0,0,1,1]}]}`,
		`{"rev":1,"views":[{"id":"a","cells":"g"},{"id":"b","cells":"h"}]}`,
		view(`"src":"b"`), view(`"r":[0,0,0,1]`), view(`"r":[0,0,1]`), view(`"r":[0,0,1,"x"]`), view(`"r":[0,0,1,1],"src":"a/b"`),
		view(`"r":[0,0,1,1],"clip":[0,0,1,-1]`), view(`"r":[0,0,1,1],"alpha":1.5`), view(`"r":[0,0,1,1],"world":true`), view(`"r":[0,0,1,1],"hit":{"tap":"a:b"}`),
		view(`"cells":["grid"]`), view(`"cells":"a.b"`), view(`"cells":"g","alpha":0.5`), view(`"cells":"g","scroll":"s"`), view(`"cells":"g","clip":[0,0,1,1]`),
	} {
		var e *Error
		if err := of(bad); !errors.As(err, &e) || e.Code != EINVAL || e.Detail == "" {
			t.Errorf("%s: %v", bad, err)
		}
	}
	nan := aPlan()
	zero := 0.0
	nan.Views[0].R = &Rect{0, 0, 1, zero / zero}
	many := MotionPlan{Rev: 1, Views: make([]MotionView, MotionViewsMax+1)}
	routes := MotionPlan{Rev: 1, Routes: map[string]MotionRoute{}}
	for i := range MotionRoutesMax + 1 {
		routes.Routes[strings.Repeat("a", i%64+1)+strings.Repeat("b", i/64)] = MotionRoute{}
	}
	for name, m := range map[string]string{
		"a NaN":        Motion("s", 1, 1, nan),
		"many views":   Motion("s", 1, 1, many),
		"many routes":  Motion("s", 1, 1, routes),
		"a long body":  MotionBody("s", 1, 1, make([]byte, MotionPlanMax+1)),
		"no body":      MotionBody("s", 1, 1, nil),
		"no columns":   MotionBody("s", 0, 1, body(`{"rev":1,"views":[]}`)),
		"too tall":     MotionBody("s", 1, 1001, body(`{"rev":1,"views":[]}`)),
		"no motion":    Place("s", Placement{Cols: 1, Rows: 1}),
		"cursor moved": Encode(Control{{"a", "place"}, {"s", "s"}, {"c", "1"}, {"r", "1"}, {"motion", "1"}}, body(`{"rev":1,"views":[]}`)),
	} {
		if _, err := MotionOf(decodeOne(t, m)); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
}

func aPartsPlan() MotionPlan {
	head, body := &Part{0, 0, 60, 2}, &Part{0, 2, 120, 33}
	return MotionPlan{
		Rev: 3, MS: ptr(140), Ease: &Ease{0.25, -1, 0.5, 2},
		Views: []MotionView{
			{ID: "body", Cells: "grid", Part: body, Pin: PinTopLeft, Fill: "#20304f"},
			{ID: "other", Cells: "grid", Part: &Part{0, 0, 1, 1}},
			{ID: "head", Held: "heads", Part: head},
		},
		Via: &MotionRoute{Shift: Vec2{X: -480}, Views: []MotionView{
			{ID: "left", R: &Rect{-480, 32, 480, 528}, When: &[2]float64{0.5, 1}},
			{ID: "body", Cells: "grid", Part: body, From: &ViewStart{R: &Rect{960, 32, 960, 528}, Alpha: ptr(0.0)}, Clip: &Rect{0, 0, 10, 10}, Alpha: ptr(0.5)},
		}},
	}
}

// What parts add to a plan goes out and comes back, and a host's rules for
// it are checked.
func TestMotionParts(t *testing.T) {
	p := aPartsPlan()
	got, err := MotionOf(decodeOne(t, Motion("scene", 120, 35, p)))
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Errorf("got %+v (%v), want %+v", got, err, p)
	}
	at := MotionAt("scene", 30, 1, 120, 35, 9, p)
	inner, ok := strings.CutPrefix(at, "\x1b7\x1b[2;31H")
	inner, ok2 := strings.CutSuffix(inner, "\x1b8")
	if !ok || !ok2 {
		t.Fatalf("MotionAt: %q", at)
	}
	if m := decodeOne(t, inner); Get(m.Control, "z") != "9" || Get(m.Control, "motion") != "1" {
		t.Errorf("MotionAt: %v", m.Control)
	}
	for name, change := range map[string]func(*MotionPlan){
		"two whole":      func(p *MotionPlan) { p.Views[1].Part = nil },
		"two surfaces":   func(p *MotionPlan) { p.Views[1].Cells = "more" },
		"held alone":     func(p *MotionPlan) { p.Views, p.Via = p.Views[2:], nil },
		"held and cells": func(p *MotionPlan) { p.Views[2].Cells = "grid" },
		"an empty part":  func(p *MotionPlan) { p.Views[1].Part = &Part{0, 0, 0, 1} },
		"a bad pin":      func(p *MotionPlan) { p.Views[0].Pin = "top" },
		"a named fill":   func(p *MotionPlan) { p.Views[0].Fill = "red" },
		"an empty start": func(p *MotionPlan) { p.Via.Views[1].From.R = &Rect{} },
		"a bad when":     func(p *MotionPlan) { p.Via.Views[0].When = &[2]float64{1, 0.5} },
		"a bad ease":     func(p *MotionPlan) { p.Ease.X1 = 2 },
		"via scrolls":    func(p *MotionPlan) { p.Via.Views[1].Scroll = "s" },
		"cells in route": func(p *MotionPlan) { p.Routes = map[string]MotionRoute{"x": {Views: p.Views[:1]}} },
	} {
		bad := aPartsPlan()
		change(&bad)
		if _, err := MotionOf(decodeOne(t, Motion("scene", 120, 35, bad))); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
	m := decodeOne(t, Scrub("scene", "go", ScrubTo{At: 0.5, MS: 175, Ease: &Ease{0, 0, 1, 1}}))
	b, _, err := msgp.ReadIntfBytes(m.Payload)
	want, _, _ := msgp.ReadIntfBytes(body(`{"at":0.5,"ease":[0,0,1,1],"ms":175}`))
	if err != nil || !reflect.DeepEqual(b, want) || !slices.Equal(m.Control, Control{{"a", "scrub"}, {"s", "scene"}, {"t", "go"}}) {
		t.Errorf("Scrub: %v %v (%v)", m.Control, b, err)
	}
	for _, to := range []ScrubTo{{}, {At: 0.5, MS: 175, Ease: &Ease{0, 0, 1, 1}}} {
		if route, got, err := ScrubOf(decodeOne(t, Scrub("scene", "go", to))); route != "go" || err != nil || !reflect.DeepEqual(got, to) {
			t.Errorf("ScrubOf: %q %+v (%v), want %+v", route, got, err, to)
		}
	}
	for _, to := range []ScrubTo{{At: 1.5}, {MS: -1}, {MS: 2001}, {Ease: &Ease{X1: 2}}} {
		if _, _, err := ScrubOf(decodeOne(t, Scrub("scene", "go", to))); err == nil {
			t.Errorf("%+v is taken", to)
		}
	}
	if m := decodeOne(t, Live("scene", "")); len(m.Payload) > 0 || Has(m.Control, "t") {
		t.Errorf("Live of all: %v %q", m.Control, m.Payload)
	}
	if m := decodeOne(t, Live("scene", "body")); !slices.Equal(m.Control, Control{{"a", "live"}, {"s", "scene"}, {"t", "body"}}) {
		t.Errorf("Live: %v", m.Control)
	}
}

// A motion and a camera go out and come back, and a detail whose numbers
// are not floats does not decode.
func TestMotionEvents(t *testing.T) {
	for _, e := range []Event{
		{Surface: "scene", Kind: EventMotion, Target: "enter", Rev: 3, Travel: &Vec2{-120.5, 0}, Camera: &Camera{0, 0, 1}},
		{Surface: "scene", Kind: EventMotion, Target: "sort", Rev: 3, Travel: &Vec2{0, 40}, Drop: "b", Camera: &Camera{10, 2, 0.5}},
		{Surface: "scene", Kind: EventLanded, Rev: 4},
		{Surface: "scene", Kind: EventCamera, Rev: 4, Camera: &Camera{-3.5, 8, 0.035}},
		{Surface: "scene", Kind: EventCamera, Rev: 4, Camera: &Camera{-3.5, 8, 0.035}, Phase: PhaseHeld},
		{Surface: "scene", Kind: EventCamera, Rev: 4, Camera: &Camera{-3.5, 8, 1.5}, Phase: PhaseRest, Cut: true},
	} {
		got, ok := EventOf(decodeOne(t, EncodeEvent(e)))
		got.Detail = nil
		if !ok || !reflect.DeepEqual(got, e) {
			t.Errorf("%s: got %+v, want %+v", e.Kind, got, e)
		}
	}
	ev := func(kind, detail string) Event {
		e, _ := EventOf(host(Control{{"a", "ev"}, {"s", "scene"}, {"e", kind}, {"t", "x"}}, detail))
		return e
	}
	if e := ev("motion", `{"rev":2,"travel":[1,2],"camera":[0.0,0.0,1.0]}`); e.Rev != 0 || e.Travel != nil || e.Camera != nil {
		t.Errorf("a travel of ints: %+v", e)
	}
	if e := ev("motion", `{"rev":2,"later":1}`); e.Rev != 2 || e.Travel != nil || e.Camera != nil || e.Drop != "" {
		t.Errorf("a short motion: %+v", e)
	}
	if e := ev("camera", `{"rev":2,"camera":[1.0,2.0,0.5],"travel":[0.0,0.0],"drop":""}`); e.Rev != 2 || e.Travel != nil || *e.Camera != (Camera{1, 2, 0.5}) {
		t.Errorf("a camera: %+v", e)
	}
	if e := ev("camera", `{"rev":2,"camera":[1.0,2.0,0.5],"phase":"later"}`); e.Phase != "later" {
		t.Errorf("a camera in a later phase: %+v", e)
	}
	if e := ev("camera", `{"rev":2,"camera":[1.0,2.0,0.5],"phase":1}`); e.Rev != 0 || e.Camera != nil || e.Phase != "" {
		t.Errorf("a phase of an int: %+v", e)
	}
	if e := ev("motion", `{"rev":2,"phase":"held","cut":true}`); e.Rev != 2 || e.Phase != "" || e.Cut {
		t.Errorf("a motion with a phase: %+v", e)
	}
	if e := ev("camera", `{"rev":2,"camera":[1.0,2.0,1.5],"phase":"rest","cut":true}`); e.Phase != PhaseRest || !e.Cut {
		t.Errorf("a camera whose input was cancelled: %+v", e)
	}
	if e := ev("camera", `{"rev":2,"camera":[1.0,2.0,1.5],"phase":"rest"}`); e.Phase != PhaseRest || e.Cut {
		t.Errorf("a camera let go: %+v", e)
	}
}

// Motion and cells are 0.13's: an answer in an older version leaves them
// out, in Raw too, and keeps the rest.
func TestStageFeaturesNeed013(t *testing.T) {
	for _, c := range []struct {
		lists string
		has   []string
		want  []string
	}{
		{"0.11,0.12,0.13", []string{FeatureHover, FeatureMotion, FeatureCells}, []string{FeatureHover, FeatureMotion, FeatureCells}},
		{"0.11,0.12", []string{FeatureHover, FeatureMotion, FeatureCells}, []string{FeatureHover}},
		{"0.11", []string{FeatureMotion, FeatureCells}, nil},
		{"0.12", []string{FeatureFeedback}, []string{FeatureFeedback}},
	} {
		caps, _ := CapsOf(encodeBody(&Caps{V: Version, Scale: 2, Features: c.has}))
		r, _ := ReplyOf(decodeOne(t, ReplyQuery(Control{{"a", "q"}, {"n", "1"}, {"v", c.lists}}, caps)))
		if r.Caps == nil || !slices.Equal(r.Caps.Features, c.want) || r.Caps.Scale != 2 || !strings.HasSuffix(c.lists, r.Caps.V) {
			t.Errorf("v=%s: %+v, want features %v", c.lists, r.Caps, c.want)
		}
	}
}

// A plan's body is decoded within bounds whatever it claims to hold.
func TestMotionBounds(t *testing.T) {
	b := msgp.AppendMapHeader(nil, 2)
	b = msgp.AppendInt(msgp.AppendString(b, "rev"), 1)
	b = msgp.AppendArrayHeader(msgp.AppendString(b, "views"), 1<<30)
	if _, err := MotionOf(decodeOne(t, MotionBody("s", 1, 1, b))); err == nil {
		t.Error("an array longer than the body is taken")
	}
}
