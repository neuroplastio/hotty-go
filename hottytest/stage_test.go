package hottytest

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"neuroplast.io/hotty-go"
)

func num(f float64) *float64 { return &f }

const altHome = "\x1b[?1049h\x1b[H"

// aStage is a host showing a stage of two sources over the program's cells.
func aStage(t *testing.T, opts ...Option) *Host {
	t.Helper()
	h := New(t, opts...)
	query(h, "0.11,0.12,0.13")
	send(h, altHome, hotty.Doc("scene", "<p>still</p>"),
		hotty.Source("ink", "scene", 10, 4, "<p>Ink</p>"), hotty.Source("rail", "scene", 4, 4, "<p>Rail</p>"),
		hotty.Cells("grid"), hotty.PlaceAt("grid", 4, 1, hotty.Placement{Cols: 10, Rows: 4}))
	sent(h)
	return h
}

// aPlan shows the cells beside a rail, whose gestures lead elsewhere.
func aPlan(rev int) hotty.MotionPlan {
	row := func(id string, y float64) hotty.MotionView {
		return hotty.MotionView{ID: id, R: &hotty.Rect{X: 200, Y: y, W: 50, H: 20}, Hit: &hotty.MotionHit{Reorder: id}}
	}
	return hotty.MotionPlan{
		Rev: rev, Reveal: "forest",
		Views: []hotty.MotionView{
			{ID: "pane", Src: "ink", Cells: "grid", Hit: &hotty.MotionHit{Left: "enter", Right: "gone"}},
			{ID: "rail", Src: "rail", R: &hotty.Rect{W: 36, H: 72}, Hit: &hotty.MotionHit{Tap: "open"}},
			{ID: "divider", R: &hotty.Rect{X: 180, W: 4, H: 72}, Hit: &hotty.MotionHit{Resize: "split"}},
			{ID: "label", R: &hotty.Rect{X: 190, W: 4, H: 72}},
			row("a", 0), row("b", 20),
		},
		Routes: map[string]hotty.MotionRoute{
			"enter":  {Views: []hotty.MotionView{{ID: "pane", Src: "ink", R: &hotty.Rect{W: 180, H: 72}}}, Shift: hotty.Vec2{X: -180}, Threshold: num(70)},
			"gone":   {},
			"forest": {},
		},
	}
}

// A stage composes its sources and the live cells, whose rectangle is their
// placement's, and a gesture past its threshold is an action the program
// answers with the next plan.
func TestStage(t *testing.T) {
	h := aStage(t)
	send(h, hotty.Motion("scene", 80, 24, aPlan(1)))
	s := h.Surface("scene")
	if got := h.Composed("scene"); got != "pane: [grid]\nrail: Rail\n" {
		t.Errorf("composed %q", got)
	}
	if r := s.Plan().Views[0].R; r == nil || *r != (hotty.Rect{X: 36, Y: 18, W: 90, H: 72}) {
		t.Errorf("the cells are at %+v", r)
	}
	if ink := h.Surface("ink"); ink.Stage() != "scene" || ink.Placed() || ink.Placement().Cols != 10 || ink.Cells() || !h.Surface("grid").Cells() {
		t.Error("a source is not one")
	}

	if a, err := h.StageDrag("scene", "pane", hotty.Vec2{X: -69, Y: 5}, ""); a != "" || err != nil {
		t.Errorf("a drag short of the threshold takes %q (%v)", a, err)
	}
	expect(t, sent(h))
	if a, err := h.StageDrag("scene", "pane", hotty.Vec2{X: -70}, ""); a != "enter" || err != nil {
		t.Errorf("a drag takes %q (%v)", a, err)
	}
	expect(t, sent(h), `ev motion t=enter {"camera":[0,0,1],"rev":1,"travel":[-70,0]}`)
	// The stage waits for the program, and takes nothing meanwhile.
	if err := h.StageTap("scene", "rail"); !errors.Is(err, ErrTaking) {
		t.Errorf("a tap while it waits: %v", err)
	}
	if err := h.StageReveal("scene"); !errors.Is(err, ErrTaking) {
		t.Errorf("a pinch while it waits: %v", err)
	}
	next := aPlan(2)
	next.Ack = "enter"
	send(h, hotty.Delta("ink", []hotty.Op{hotty.OpMorph("", "<p>Ink two</p>")}), hotty.Motion("scene", 80, 24, next))

	// An action with no route is reported, and moves nothing.
	// The stage waits for its answer too.
	rev := 2
	answer := func() { rev++; send(h, hotty.Motion("scene", 80, 24, aPlan(rev))) }
	if err := h.StageTap("scene", "rail"); err != nil {
		t.Error(err)
	}
	if err := h.StageTap("scene", "rail"); !errors.Is(err, ErrTaking) {
		t.Errorf("a tap while it waits: %v", err)
	}
	expect(t, sent(h), `ev motion t=open {"camera":[0,0,1],"rev":2,"travel":[0,0]}`)
	answer()
	if a, _ := h.StageDrag("scene", "divider", hotty.Vec2{X: 9}, ""); a != "split" {
		t.Errorf("a divider takes %q", a)
	}
	answer()
	if a, _ := h.StageDrag("scene", "a", hotty.Vec2{Y: 20}, "b"); a != "a" {
		t.Errorf("a row takes %q", a)
	}
	answer()
	if a, err := h.StageDrag("scene", "a", hotty.Vec2{Y: 20}, "label"); a != "" || err != nil {
		t.Errorf("a row let go on nothing takes %q (%v)", a, err)
	}
	if err := h.StageReveal("scene"); err != nil {
		t.Error(err)
	}
	expect(t, sent(h), `ev motion t=split {"camera":[0,0,1],"rev":3,"travel":[9,0]}`,
		`ev motion t=a {"camera":[0,0,1],"drop":"b","rev":4,"travel":[0,20]}`,
		`ev motion t=forest {"camera":[0,0,1],"rev":5,"travel":[0,0]}`)
	answer()
	for view, want := range map[string]error{"label": ErrNoAction, "none": ErrNoView, "a": ErrNoAction} {
		if err := h.StageTap("scene", view); !errors.Is(err, want) {
			t.Errorf("a tap on %s: %v", view, err)
		}
	}
	if _, err := h.StageDrag("scene", "rail", hotty.Vec2{X: 99}, ""); !errors.Is(err, ErrNoAction) {
		t.Errorf("a drag of what only taps: %v", err)
	}
	if err := h.StageCamera("scene", hotty.Camera{K: 1}); !errors.Is(err, ErrNoAction) {
		t.Errorf("a camera on a plan with none: %v", err)
	}
	expect(t, sent(h))

	// Hidden, it is no stage, and its revisions start anew.
	send(h, hotty.Hide("scene"))
	if s.Plan() != nil || h.Composed("scene") != "" {
		t.Error("a hidden stage has a plan")
	}
	send(h, hotty.Motion("scene", 80, 24, aPlan(1)), hotty.Place("scene", hotty.Placement{Cols: 80, Rows: 24, KeepCursor: true}))
	if err := h.StageTap("scene", "rail"); !errors.Is(err, ErrNotStage) {
		t.Errorf("a tap on an ordinary placement: %v", err)
	}
}

// A camera pans and zooms by itself, within its bounds, and tells the
// program where it is.
func TestStageCamera(t *testing.T) {
	h := aStage(t)
	p := hotty.MotionPlan{Rev: 1, Camera: &hotty.Camera{X: 5, K: 1}, Views: []hotty.MotionView{
		{ID: "card", Src: "ink", World: true, R: &hotty.Rect{W: 90, H: 72}, Hit: &hotty.MotionHit{Tap: "open"}}}}
	send(h, hotty.Motion("scene", 80, 24, p))
	if a, err := h.StageDrag("scene", "card", hotty.Vec2{X: -10, Y: 4}, ""); a != "" || err != nil {
		t.Errorf("a pan takes %q (%v)", a, err)
	}
	if err := h.StageCamera("scene", hotty.Camera{X: 1, Y: 2, K: 9}); err != nil {
		t.Error(err)
	}
	if err := h.StageReveal("scene"); !errors.Is(err, ErrNoAction) {
		t.Errorf("a pinch that reveals a camera's stage: %v", err)
	}
	if err := h.StageTap("scene", "card"); err != nil {
		t.Error(err)
	}
	expect(t, sent(h), `ev camera t= {"camera":[-5,4,1],"phase":"rest","rev":1}`, `ev camera t= {"camera":[1,2,1.5],"phase":"rest","rev":1}`,
		`ev motion t=open {"camera":[1,2,1.5],"rev":1,"travel":[0,0]}`)
}

// What a host refuses leaves the stage as it was.
func TestStageRefuses(t *testing.T) {
	h := aStage(t, Lenient())
	send(h, hotty.Motion("scene", 80, 24, aPlan(5)), hotty.Doc("other", "x"), hotty.Doc("gone", "x", hotty.Detached()))
	sent(h)
	was := h.Surface("scene").Plan()
	plan := func(f func(*hotty.MotionPlan)) string {
		p := aPlan(6)
		f(&p)
		return hotty.Motion("scene", 80, 24, p)
	}
	for name, cmd := range map[string]string{
		"a stale rev":                hotty.Motion("scene", 80, 24, aPlan(5)),
		"a second stage":             hotty.Motion("other", 80, 24, hotty.MotionPlan{Rev: 1}),
		"away from home":             "\x1b[2;2H" + plan(func(*hotty.MotionPlan) {}) + "\x1b[H",
		"a source of no one":         plan(func(p *hotty.MotionPlan) { p.Views[1].Src = "none" }),
		"a document as a source":     plan(func(p *hotty.MotionPlan) { p.Views[1].Src = "other" }),
		"no source in a route":       plan(func(p *hotty.MotionPlan) { p.Routes["enter"].Views[0].Src = "grid" }),
		"no cells":                   plan(func(p *hotty.MotionPlan) { p.Views[0].Cells = "ink" }),
		"r off its cells":            plan(func(p *hotty.MotionPlan) { p.Views[0].R = &hotty.Rect{X: 36, Y: 17, W: 90, H: 72} }),
		"cells out of the stage":     hotty.Motion("scene", 13, 24, aPlan(6)),
		"a source of no stage":       hotty.Source("x", "none", 1, 1, ""),
		"a source of a source":       hotty.Source("x", "ink", 1, 1, ""),
		"a source of cells":          hotty.Source("x", "grid", 1, 1, ""),
		"a source of a detached one": hotty.Source("x", "gone", 1, 1, ""),
		"a source placed":            hotty.Place("ink", hotty.Placement{Cols: 1, Rows: 1}),
		"a source focused":           hotty.Focus("ink", "", hotty.Q(hotty.ReplyOnError)),
		"cells with auto rows":       hotty.Place("grid", hotty.Placement{Cols: 1, KeepCursor: true}),
		"cells in front":             hotty.Place("grid", hotty.Placement{Cols: 1, Rows: 1, Z: 1}),
		"cells changed":              hotty.SetText("grid", "a", "b", hotty.Q(hotty.ReplyOnError)),
		"cells detached":             hotty.Detach("grid", hotty.Q(hotty.ReplyOnError)),
	} {
		send(h, cmd)
		if r := h.sentR(); len(r) != 1 || r[0].Code != hotty.EINVAL || r[0].Detail == "" {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if h.Surface("scene").Plan() != was {
		t.Error("a plan the host refused took effect")
	}
	// Within half a pixel, r agrees with the cells.
	send(h, plan(func(p *hotty.MotionPlan) { p.Views[0].R = &hotty.Rect{X: 36.4, Y: 18, W: 90, H: 72} }))
	if r := h.sentR(); len(r) != 0 {
		t.Errorf("r near its cells: %+v", r)
	}
	// A new stage document has no sources until the program sends them.
	send(h, hotty.Doc("scene", "new"), hotty.Motion("scene", 80, 24, aPlan(1)))
	if r := h.sentR(); len(r) != 1 || r[0].Code != hotty.EINVAL {
		t.Errorf("a plan on a new document: %+v", r)
	}
	send(h, hotty.Detach("scene"), hotty.Motion("scene", 80, 24, hotty.MotionPlan{Rev: 1}))
	if r := h.sentR(); len(r) != 1 || r[0].Code != hotty.EDETACHED {
		t.Errorf("a plan on a detached stage: %+v", r)
	}
}

// Another kind of surface of a name takes the place of the one before, and
// its placement goes; cells declared again stay where they are.
func TestStageKinds(t *testing.T) {
	h := aStage(t)
	send(h, hotty.Cells("grid"))
	if g := h.Surface("grid"); !g.Placed() || !g.Cells() {
		t.Error("cells declared again are not placed")
	}
	send(h, hotty.Doc("grid", "<p>doc</p>"))
	if g := h.Surface("grid"); g.Placed() || g.Cells() || g.Text() != "doc" {
		t.Error("a document in the place of cells is placed, or still cells")
	}
	send(h, hotty.Place("grid", hotty.Placement{Cols: 2, Rows: 1, KeepCursor: true}), hotty.Source("grid", "scene", 2, 1, "s"))
	if g := h.Surface("grid"); g.Placed() || g.Stage() != "scene" {
		t.Error("a source in the place of a document is placed")
	}
	send(h, hotty.Doc("ink", "<p>doc</p>"))
	if h.Surface("ink").Stage() != "" {
		t.Error("a document in the place of a source is one")
	}
}

// A session before 0.13, and one that never asked, has no stages: their
// keys mean nothing, and a host that goes back to one stops them.
func TestStagesNeed013(t *testing.T) {
	for _, v := range []string{"", "0.11,0.12"} {
		h := New(t, Lenient())
		if v != "" {
			query(h, v)
		}
		send(h, altHome, hotty.Doc("scene", "x"), hotty.Source("ink", "scene", 3, 1, "<p>hi</p>"))
		if s := h.Surface("ink"); s.Stage() != "" {
			t.Errorf("v=%q: a source", v)
		}
		send(h, hotty.Motion("scene", 8, 2, hotty.MotionPlan{Rev: 1}))
		if s := h.Surface("scene"); !s.Placed() || s.Plan() != nil {
			t.Errorf("v=%q: a stage", v)
		}
		sent(h)
		send(h, hotty.Cells("grid"))
		if r := h.sentR(); len(r) != 1 || r[0].Code != hotty.EINVAL || !strings.Contains(r[0].Detail, "unknown action") {
			t.Errorf("v=%q: cells answered %+v", v, r)
		}
	}
	h := aStage(t)
	send(h, hotty.Motion("scene", 80, 24, aPlan(1)))
	query(h, "0.12")
	if h.Surface("scene").Plan() != nil {
		t.Error("a 0.12 session has a stage")
	}
}

// A stage in a work area shows parts of the cells and of a surface under it,
// and the program moves its routes and hears that a move has landed.
func TestStageParts(t *testing.T) {
	h := New(t, Lenient())
	h.Change(func(c *hotty.Caps) { c.Features = append(slices.Clone(c.Features), hotty.FeatureParts) })
	query(h, "0.11,0.12,0.13")
	send(h, "\x1b[?1049h", hotty.Doc("scene", ""), hotty.Doc("head", "<p>head</p>"), hotty.Cells("grid"),
		hotty.PlaceAt("grid", 10, 1, hotty.Placement{Cols: 40, Rows: 10}),
		hotty.PlaceAt("head", 10, 1, hotty.Placement{Cols: 40, Rows: 2, Z: 1}))
	sent(h)
	plan := func(rev int) hotty.MotionPlan {
		return hotty.MotionPlan{Rev: rev, Views: []hotty.MotionView{
			{ID: "left", Cells: "grid", Part: &hotty.Part{Row: 2, Cols: 20, Rows: 8}},
			{ID: "right", Cells: "grid", Part: &hotty.Part{Col: 20, Row: 2, Cols: 20, Rows: 8}},
			{ID: "head", Held: "head"},
		}, Routes: map[string]hotty.MotionRoute{"go": {}}}
	}
	ok := func(what string) {
		t.Helper()
		if out := strings.Join(sent(h), "\n"); strings.Contains(out, "err ") {
			t.Fatalf("%s: %q", what, out)
		}
	}
	send(h, hotty.MotionAt("scene", 10, 1, 40, 10, 5, plan(1)))
	ok("the plan")
	if got := h.Composed("scene"); got != "left: [grid 0,2 20x8]\nright: [grid 20,2 20x8]\nhead: [head]\n" {
		t.Errorf("composed %q", got)
	}
	css := h.caps.CellCSS
	if r := h.Surface("scene").Plan().Views[1].R; *r != (hotty.Rect{X: 20 * css.W, Y: 2 * css.H, W: 20 * css.W, H: 8 * css.H}) {
		t.Errorf("a part is at %+v", r)
	}
	send(h, hotty.Scrub("scene", "go", hotty.ScrubTo{At: 0.4}))
	ok("the scrub")
	if route, to := h.Surface("scene").Scrubbed(); route != "go" || to.At != 0.4 {
		t.Errorf("scrubbed %q %+v", route, to)
	}
	if err := h.StageLanded("scene"); !errors.Is(err, ErrNoAction) {
		t.Errorf("a step of a hand landed: %v", err)
	}
	for _, m := range [][2]string{
		{"home", hotty.Scrub("scene", "go", hotty.ScrubTo{MS: 100})},
		{"the plan", hotty.MotionAt("scene", 10, 1, 40, 10, 5, plan(2))},
	} {
		what := m[0]
		send(h, m[1])
		ok(what)
		if err := h.StageLanded("scene"); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		if out := strings.Join(sent(h), "\n"); !strings.HasPrefix(out, "ev landed") {
			t.Errorf("%s landed: %q", what, out)
		}
		if err := h.StageLanded("scene"); !errors.Is(err, ErrNoAction) {
			t.Errorf("%s landed twice: %v", what, err)
		}
	}
	for name, bad := range map[string]string{
		"under its surface": hotty.MotionAt("scene", 10, 1, 40, 10, 1, plan(3)),
		"off the cells":     hotty.MotionAt("scene", 11, 1, 40, 10, 5, plan(3)),
		"off the screen":    hotty.MotionAt("scene", 60, 1, 40, 10, 5, hotty.MotionPlan{Rev: 3}),
		"no route":          hotty.Scrub("scene", "gone", hotty.ScrubTo{}),
	} {
		send(h, bad)
		if out := strings.Join(sent(h), "\n"); !strings.HasPrefix(out, "err ") {
			t.Errorf("%s: %q", name, out)
		}
	}
}
