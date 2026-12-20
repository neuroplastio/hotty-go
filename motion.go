package hotty

import (
	"maps"
	"math"
	"slices"
	"strconv"

	"github.com/tinylib/msgp/msgp"
)

// Surface motion (SPEC §5.6, §9.12), a 0.13 host's optional features
// FeatureMotion and FeatureCells: the program sends a stage a plan, and the
// host moves its views itself, under the user's hand and to its own clock.

//go:generate msgp -file motion.go -o motion_gen.go -marshal=false -tests=false -unexported
//msgp:newtime
//msgp:limit arrays:512 maps:128
//msgp:tuple rectNum cameraNum pairNum
//msgp:ignore MotionPlan MotionRoute MotionView MotionHit Rect Camera

// The limits of a plan (MotionOf). One past any of them is EINVAL.
const (
	MotionPlanMax   = 1 << 20   // the bytes of a plan's body
	MotionRoutesMax = 128       // a plan's routes
	MotionViewsMax  = 512       // the views of a plan, and of each route
	MotionMSMax     = 2000      // the longest an animation lasts, in milliseconds
	MotionCoordMax  = 1_000_000 // how far from 0 a coordinate, a size, a shift, a distance or a threshold is
	CameraMin       = 0.035     // the least a camera scales by
	CameraMax       = 1.5       // the most
)

// The defaults of a plan and its routes, for a field left nil.
const (
	MotionMS        = 300 // MotionPlan.MS
	MotionDistance  = 140 // MotionRoute.Distance
	MotionThreshold = 42  // MotionRoute.Threshold
)

// Rect is a rectangle in CSS pixels: its left and top, then its width and
// height.
type Rect struct{ X, Y, W, H float64 }

// Camera is how a world is seen: a point p of it is at X + p.X*K, Y + p.Y*K
// on the stage, in CSS pixels. K is from CameraMin to CameraMax. A program
// with no camera has {0, 0, 1}.
type Camera struct{ X, Y, K float64 }

// MotionPlan is what a stage shows at rest, and where its gestures can take
// it (Motion). Nothing in it asks the program for a frame: the host moves
// from one pose to another by itself, and reports an action taken as
// EventMotion and a camera moved as EventCamera.
type MotionPlan struct {
	// Rev is the plan's revision, from 1: each plan of a stage has a
	// greater one than the plan before. Events carry the Rev of the plan
	// they were made on.
	Rev int
	// Views are the stage at rest, drawn back to front.
	Views []MotionView
	// Routes are the poses the stage's actions lead to, by the action's
	// name in a MotionHit or Reveal. An action with no route is reported
	// and moves nothing. The stage takes no other action until the program
	// answers one with its next plan, one that changes nothing included.
	Routes map[string]MotionRoute
	// MS is how long the host takes to animate to this plan and to a
	// route's pose, in milliseconds, from 0 to MotionMSMax; nil is MotionMS.
	MS *int
	// Camera is how the views with World are seen, and makes the stage one
	// the user pans and zooms; nil for none.
	Camera *Camera
	// Reveal names the action a pinch out takes; empty for none.
	Reveal string
	// Ack names the action this plan answers: the host, which took the
	// stage there already, keeps the pose rather than animating to it.
	Ack string
	// Shift is how far the views that only one of the two poses has travel
	// as the host animates to this plan.
	Shift Vec2
}

// MotionRoute is the pose an action leads to. Views with the same ID in
// both poses move from one to the other, and the rest travel by Shift.
type MotionRoute struct {
	// Views are the pose, drawn back to front. None has Cells: a prepared
	// view shows its Src.
	Views []MotionView
	// Camera is how the pose's World views are seen; nil for none.
	Camera *Camera
	// Shift is how far the views the other pose lacks travel; {0, 0}
	// fades them.
	Shift Vec2
	// Distance is the travel, in CSS pixels, that takes a drag or a scroll
	// all the way to the pose; nil is MotionDistance.
	Distance *float64
	// Threshold is the travel past which letting go takes the action and
	// short of which the stage goes back; nil is MotionThreshold.
	Threshold *float64
}

// MotionView is a rectangle of a stage, and what it shows.
type MotionView struct {
	// ID names the view, once in a pose. Views of one ID in two poses are
	// one view, moving.
	ID string
	// Src is the source it shows (Source), stretched over R; empty for a
	// view that shows none, such as a region that is only hit.
	Src string
	// Cells is the cells surface it shows live (Cells), at most one in a
	// plan and none in a route; empty for none. It takes its rectangle from
	// the surface's placement, and neither World, Scroll, Clip nor an Alpha
	// but 1. Src beside it is what a prepared pose, which shows no cells,
	// has in its place.
	Cells string
	// R is where the view is, in CSS pixels from the stage's top left, or
	// in the world's with World. Nil only with Cells.
	R *Rect
	// Clip cuts the view to a rectangle of the stage, which no camera
	// moves; nil for none.
	Clip *Rect
	// Alpha is how opaque the view is, from 0 to 1; nil is 1.
	Alpha *float64
	// World has the plan's Camera place the view.
	World bool
	// Scroll names the group of views a wheel or a drag over it scrolls
	// within their Clip; empty for none.
	Scroll string
	// Hit is what the user can do on the view; nil for a view the pointer
	// goes through, to the one below.
	Hit *MotionHit
}

// MotionHit names the action each gesture on a view takes; empty for one
// that takes none.
type MotionHit struct {
	// Tap is a click's or a tap's.
	Tap string
	// Left, Right, Up and Down are a drag's or a scroll's that way.
	Left, Right, Up, Down string
	// Reorder is a drag's that picks the view up, after a hold with a
	// finger or a pen. Event.Drop is the Reorder of the view it was let go
	// on.
	Reorder string
	// Resize is a drag's across a divider. Its routes are named Resize and
	// "L" for a drag to the left or up, and "R" for one to the right or
	// down.
	Resize string
	// Tip names the route whose views show over the stage while the pointer
	// is on the view. It is never reported.
	Tip string
}

// The plan on the wire. A number is an int where it is whole and a float
// otherwise, and a host takes either. Every map's keys are written in
// their order, so that a plan is always the same bytes.

type planBody struct {
	Ack    string     `msg:"ack,omitempty"`
	Camera *cameraNum `msg:"camera,omitempty"`
	MS     *int       `msg:"ms,omitempty"`
	Rev    int        `msg:"rev"`
	Reveal string     `msg:"reveal,omitempty"`
	Routes *msgp.Raw  `msg:"routes,omitempty"`
	Shift  *pairNum   `msg:"shift,omitempty"`
	Views  []viewBody `msg:"views"`
}

type routeBody struct {
	Camera    *cameraNum   `msg:"camera,omitempty"`
	Distance  *msgp.Number `msg:"distance,omitempty"`
	Shift     *pairNum     `msg:"shift,omitempty"`
	Threshold *msgp.Number `msg:"threshold,omitempty"`
	Views     []viewBody   `msg:"views"`
}

type viewBody struct {
	Alpha  *msgp.Number `msg:"alpha,omitempty"`
	Cells  string       `msg:"cells,omitempty"`
	Clip   *rectNum     `msg:"clip,omitempty"`
	Hit    *hitBody     `msg:"hit,omitempty"`
	ID     string       `msg:"id"`
	R      *rectNum     `msg:"r,omitempty"`
	Scroll string       `msg:"scroll,omitempty"`
	Src    string       `msg:"src,omitempty"`
	World  bool         `msg:"world,omitempty"`
}

type hitBody struct {
	Down    string `msg:"down,omitempty"`
	Left    string `msg:"left,omitempty"`
	Reorder string `msg:"reorder,omitempty"`
	Resize  string `msg:"resize,omitempty"`
	Right   string `msg:"right,omitempty"`
	Tap     string `msg:"tap,omitempty"`
	Tip     string `msg:"tip,omitempty"`
	Up      string `msg:"up,omitempty"`
}

// A rectangle, a camera and a shift are arrays of their numbers.

type rectNum struct{ X, Y, W, H msgp.Number }

type cameraNum struct{ X, Y, K msgp.Number }

type pairNum struct{ X, Y msgp.Number }

// Source creates a source or replaces its document (SPEC §5.6): a document
// of a fixed size, in cells, that is never placed, and that the plans of
// the surface stage show in their views (MotionView.Src). Deltas change it
// as they do any document. It is inert: nothing in it takes the pointer or
// the keyboard, and it reports nothing. The stage's document comes first,
// and one sent again leaves its sources without a stage, so the program
// sends them again too. Delete a source with Del once no view shows it. A
// program sends it only where the host's features have FeatureMotion. It is
// answered on error, as Doc is.
func Source(surface, stage string, cols, rows int, html string, opts ...DocOption) string {
	return doc(Control{{"a", "doc"}, {"s", surface}, {"c", strconv.Itoa(cols)}, {"r", strconv.Itoa(rows)}, {"source", stage}}, html, opts)
}

// Cells declares a cells surface (a=cells, SPEC §5.6): one that has no
// document, and whose placement names the terminal's own cells under it.
// The program places it at the cursor as any surface, with a size and no
// more (Place, or PlaceAt), and shows it in a view of a stage's plan
// (MotionView.Cells). The terminal goes on drawing in the cells as before:
// at rest the view shows them live, and in motion as they were when it
// began. A program sends it only where the host's features have
// FeatureCells. It is answered on error.
func Cells(surface string, opts ...ReplyOption) string {
	return command(Control{{"a", "cells"}, {"s", surface}}, nil, ReplyOnError, opts)
}

// Motion places a stage at the cursor with a plan, or gives a placed one
// its next (motion=1, SPEC §5.6): a surface of a fixed size whose sources
// the host composites, moves and hits by itself, as the plan says. It
// leaves the cursor where it was. The stage is a document the program sent
// (Doc), and its sources (Source) and cells surface (Cells) are there
// before the plan that names them. A program sends it only where the host's
// features have FeatureMotion. It is answered on error: EINVAL for a plan
// the host does not take, which leaves the one before it in place.
func Motion(surface string, cols, rows int, plan MotionPlan, opts ...ReplyOption) string {
	return MotionBody(surface, cols, rows, encodePlan(plan), opts...)
}

// MotionBody is Motion with the plan's body as it goes out, one msgpack
// map: a plan another program made, or one with fields MotionPlan lacks.
func MotionBody(surface string, cols, rows int, body []byte, opts ...ReplyOption) string {
	return command(Control{{"a", "place"}, {"s", surface}, {"c", strconv.Itoa(cols)}, {"r", strconv.Itoa(rows)}, {"C", "1"}, {"motion", "1"}}, body, ReplyOnError, opts)
}

// MotionHome is Motion for a program whose cursor is elsewhere: it saves the
// cursor (DECSC), moves it to the screen's top left, where a stage is,
// places the stage, and restores it (DECRC), as PlaceAt does.
func MotionHome(surface string, cols, rows int, plan MotionPlan, opts ...ReplyOption) string {
	return "\x1b7\x1b[H" + Motion(surface, cols, rows, plan, opts...) + "\x1b8"
}

// SourceOf reads the stage and the size of a doc command that makes a
// source (SPEC §5.6), as a host or a relay does; ok is false, with no
// error, for a doc that is an ordinary document. A stage that is no surface
// name, or the source itself, or a size that is not whole and from 1 to
// MaxSize, is an *Error with Code EINVAL. In a session before 0.13 the keys
// mean nothing, and the command is an ordinary doc.
func SourceOf(m Message) (stage string, cols, rows int, ok bool, err error) {
	fail := func(detail string) (string, int, int, bool, error) {
		return "", 0, 0, false, &Error{Code: EINVAL, Detail: detail, Re: Get(m.Control, "a"), Surface: Get(m.Control, "s")}
	}
	stage, ok = Lookup(m.Control, "source")
	if Get(m.Control, "a") != "doc" || !ok {
		return "", 0, 0, false, nil
	}
	if !ValidName(stage) || stage == Get(m.Control, "s") {
		return fail("bad source")
	}
	if cols, ok = sizeOf(m.Control, "c"); !ok {
		return fail("c out of range")
	}
	if rows, ok = sizeOf(m.Control, "r"); !ok {
		return fail("r out of range")
	}
	return stage, cols, rows, true, nil
}

// sizeOf reads a size the command must give.
func sizeOf(c Control, k string) (int, bool) {
	n, err := strconv.Atoi(Get(c, k))
	return n, err == nil && n >= 1 && n <= MaxSize
}

// MotionOf reads the plan of a place command with motion=1 (SPEC §5.6), as
// a host or a relay does, checking what it can without the surfaces it
// names: it is an *Error with Code EINVAL when the size is not fixed, C is
// not 1, the body does not decode or is past one of the limits above, a
// number is out of range, or a view breaks the rules of MotionView. The
// host checks the rest: that Rev is past the last plan's, and that each Src
// is a source of the stage and Cells a placed cells surface. Numbers are
// read whether they came as ints or floats, and a field left out is nil or
// zero, as in a MotionPlan a program writes.
func MotionOf(m Message) (MotionPlan, error) {
	fail := func(detail string) (MotionPlan, error) {
		return MotionPlan{}, &Error{Code: EINVAL, Detail: detail, Re: Get(m.Control, "a"), Surface: Get(m.Control, "s")}
	}
	if Get(m.Control, "a") != "place" || Get(m.Control, "motion") != "1" {
		return fail("not a motion placement")
	}
	if _, ok := sizeOf(m.Control, "c"); !ok {
		return fail("c out of range")
	}
	if _, ok := sizeOf(m.Control, "r"); !ok {
		return fail("r out of range")
	}
	if Get(m.Control, "C") != "1" {
		return fail("a stage leaves the cursor: C=1")
	}
	if len(m.Payload) > MotionPlanMax {
		return fail("plan over 1 MiB")
	}
	var b planBody
	if !decodeBody(m.Payload, &b) {
		return fail("plan does not decode")
	}
	p := MotionPlan{Rev: b.Rev, Views: viewsOf(b.Views), MS: b.MS, Camera: cameraOf(b.Camera), Reveal: b.Reveal, Ack: b.Ack, Shift: shiftOf(b.Shift)}
	if b.Routes != nil {
		if msgp.NextType(*b.Routes) != msgp.MapType {
			return fail("routes is not a map")
		}
		fields := rawFields(*b.Routes)
		if len(fields) > MotionRoutesMax {
			return fail("more than 128 routes")
		}
		p.Routes = make(map[string]MotionRoute, len(fields))
		for _, f := range fields {
			var r routeBody
			if !decodeBody(f.value, &r) {
				return fail("route " + f.key + " does not decode")
			}
			p.Routes[f.key] = MotionRoute{Views: viewsOf(r.Views), Camera: cameraOf(r.Camera), Shift: shiftOf(r.Shift), Distance: floatOf(r.Distance), Threshold: floatOf(r.Threshold)}
		}
	}
	if detail := planFault(p); detail != "" {
		return fail(detail)
	}
	return p, nil
}

// planFault says what a host refuses in a plan, "" for nothing.
func planFault(p MotionPlan) string {
	switch {
	case p.Rev < 1:
		return "rev under 1"
	case p.MS != nil && (*p.MS < 0 || *p.MS > MotionMSMax):
		return "ms out of range"
	case !motionName(p.Reveal), !motionName(p.Ack):
		return "bad action name"
	}
	if d := poseFault(p.Views, p.Camera, p.Shift, true); d != "" {
		return d
	}
	for _, name := range slices.Sorted(maps.Keys(p.Routes)) {
		r := p.Routes[name]
		if name == "" || !motionName(name) {
			return "bad route name"
		}
		for _, n := range []*float64{r.Distance, r.Threshold} {
			if n != nil && !(*n >= 0 && *n <= MotionCoordMax) {
				return "route " + name + ": distance or threshold out of range"
			}
		}
		if d := poseFault(r.Views, r.Camera, r.Shift, false); d != "" {
			return "route " + name + ": " + d
		}
	}
	return ""
}

// poseFault says what a host refuses in a pose's views; live is whether it
// is the plan's own, which may show cells.
func poseFault(views []MotionView, c *Camera, shift Vec2, live bool) string {
	switch {
	case len(views) > MotionViewsMax:
		return "more than 512 views"
	case !bounded(shift.X, shift.Y):
		return "shift out of range"
	case c != nil && !(bounded(c.X, c.Y) && c.K >= CameraMin && c.K <= CameraMax):
		return "camera out of range"
	}
	ids, cells := make(map[string]bool, len(views)), 0
	for _, v := range views {
		if v.ID == "" || !motionName(v.ID) {
			return "bad view id"
		}
		if ids[v.ID] {
			return "view " + v.ID + " given twice"
		}
		ids[v.ID] = true
		fault := ""
		switch {
		case !motionName(v.Src) || !motionName(v.Scroll) || v.Cells != "" && !ValidName(v.Cells):
			fault = "bad name"
		case v.R == nil && v.Cells == "":
			fault = "no r"
		case v.R != nil && !validRect(*v.R), v.Clip != nil && !validRect(*v.Clip):
			fault = "rectangle out of range"
		case v.Alpha != nil && !(*v.Alpha >= 0 && *v.Alpha <= 1):
			fault = "alpha out of range"
		case v.World && c == nil:
			fault = "world with no camera"
		case v.Cells != "" && !live:
			fault = "cells in a route"
		case v.Cells != "" && (v.World || v.Scroll != "" || v.Clip != nil || v.Alpha != nil && *v.Alpha != 1):
			fault = "cells with world, scroll, clip or alpha"
		}
		if h := v.Hit; h != nil {
			for _, a := range []string{h.Tap, h.Left, h.Right, h.Up, h.Down, h.Reorder, h.Resize, h.Tip} {
				if !motionName(a) {
					fault = "bad action name"
				}
			}
		}
		if v.Cells != "" {
			if cells++; cells > 1 {
				fault = "a second view with cells"
			}
		}
		if fault != "" {
			return "view " + v.ID + ": " + fault
		}
	}
	return ""
}

// motionName reports whether s may name something in a plan, or be the
// empty name: at most 64 of A–Z, a–z, 0–9, '_', '-' and '.'.
func motionName(s string) bool {
	if len(s) > MaxName {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !nameByte(s[i]) && s[i] != '.' {
			return false
		}
	}
	return true
}

// bounded reports whether each number is within MotionCoordMax of 0, as a
// NaN is not.
func bounded(ns ...float64) bool {
	for _, n := range ns {
		if !(math.Abs(n) <= MotionCoordMax) {
			return false
		}
	}
	return true
}

func validRect(r Rect) bool { return bounded(r.X, r.Y, r.W, r.H) && r.W > 0 && r.H > 0 }

// encodePlan is a plan's body.
func encodePlan(p MotionPlan) []byte {
	b := planBody{Rev: p.Rev, MS: p.MS, Views: viewBodies(p.Views), Camera: cameraBody(p.Camera), Reveal: p.Reveal, Ack: p.Ack, Shift: shiftBody(p.Shift)}
	if len(p.Routes) > 0 {
		raw := msgp.Raw(msgp.AppendMapHeader(nil, uint32(len(p.Routes))))
		for _, name := range slices.Sorted(maps.Keys(p.Routes)) {
			r := p.Routes[name]
			raw = msgp.AppendString(raw, name)
			raw = append(raw, encodeBody(&routeBody{Views: viewBodies(r.Views), Camera: cameraBody(r.Camera), Shift: shiftBody(r.Shift),
				Distance: numberOf(r.Distance), Threshold: numberOf(r.Threshold)})...)
		}
		b.Routes = &raw
	}
	return encodeBody(&b)
}

func viewBodies(views []MotionView) []viewBody {
	out := make([]viewBody, len(views))
	for i, v := range views {
		out[i] = viewBody{ID: v.ID, Src: v.Src, Cells: v.Cells, R: rectBody(v.R), Clip: rectBody(v.Clip), Alpha: numberOf(v.Alpha), World: v.World, Scroll: v.Scroll, Hit: hitBodyOf(v.Hit)}
	}
	return out
}

func viewsOf(views []viewBody) []MotionView {
	out := make([]MotionView, len(views))
	for i, v := range views {
		out[i] = MotionView{ID: v.ID, Src: v.Src, Cells: v.Cells, R: rectOf(v.R), Clip: rectOf(v.Clip), Alpha: floatOf(v.Alpha), World: v.World, Scroll: v.Scroll, Hit: hitOf(v.Hit)}
	}
	return out
}

func hitBodyOf(h *MotionHit) *hitBody {
	if h == nil {
		return nil
	}
	return &hitBody{Tap: h.Tap, Left: h.Left, Right: h.Right, Up: h.Up, Down: h.Down, Reorder: h.Reorder, Resize: h.Resize, Tip: h.Tip}
}

func hitOf(h *hitBody) *MotionHit {
	if h == nil {
		return nil
	}
	return &MotionHit{Tap: h.Tap, Left: h.Left, Right: h.Right, Up: h.Up, Down: h.Down, Reorder: h.Reorder, Resize: h.Resize, Tip: h.Tip}
}

// number is f for a body: an int where it is whole, and a float otherwise.
func number(f float64) (n msgp.Number) {
	if f == math.Trunc(f) && math.Abs(f) <= maxInt {
		n.AsInt(int64(f))
	} else {
		n.AsFloat64(f)
	}
	return n
}

// float is a body's number, whichever type it came as.
func float(n msgp.Number) float64 {
	if f, ok := n.Float(); ok {
		return f
	}
	if u, ok := n.Uint(); ok {
		return float64(u)
	}
	i, _ := n.Int()
	return float64(i)
}

func numberOf(f *float64) *msgp.Number {
	if f == nil {
		return nil
	}
	n := number(*f)
	return &n
}

func floatOf(n *msgp.Number) *float64 {
	if n == nil {
		return nil
	}
	f := float(*n)
	return &f
}

func rectBody(r *Rect) *rectNum {
	if r == nil {
		return nil
	}
	return &rectNum{number(r.X), number(r.Y), number(r.W), number(r.H)}
}

func rectOf(n *rectNum) *Rect {
	if n == nil {
		return nil
	}
	return &Rect{X: float(n.X), Y: float(n.Y), W: float(n.W), H: float(n.H)}
}

func cameraBody(c *Camera) *cameraNum {
	if c == nil {
		return nil
	}
	return &cameraNum{number(c.X), number(c.Y), number(c.K)}
}

func cameraOf(n *cameraNum) *Camera {
	if n == nil {
		return nil
	}
	return &Camera{X: float(n.X), Y: float(n.Y), K: float(n.K)}
}

func shiftBody(v Vec2) *pairNum {
	if v == (Vec2{}) {
		return nil
	}
	return &pairNum{number(v.X), number(v.Y)}
}

func shiftOf(n *pairNum) Vec2 {
	if n == nil {
		return Vec2{}
	}
	return Vec2{X: float(n.X), Y: float(n.Y)}
}
