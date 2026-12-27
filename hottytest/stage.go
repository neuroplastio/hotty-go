package hottytest

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"neuroplast.io/hotty-go"
)

// Errors of the user's actions on a stage.
var (
	ErrNotStage = errors.New("hottytest: the surface is not a stage")
	ErrNoView   = errors.New("hottytest: the plan has no such view")
	ErrTaking   = errors.New("hottytest: the stage waits for the program's plan")
	ErrNoAction = errors.New("hottytest: the plan has no action for this")
)

// stages reports whether the session has the stages of SPEC §5.6, with
// the feature given: the program asked, and the host answered in 0.13.
func (h *Host) stages(feature string) bool {
	return h.queried && h.version == hotty.Version && h.hears(hotty.FeatureMotion) && h.hears(feature)
}

// sourceStage is the stage a doc command makes a source of, nil for an
// ordinary document, or what is wrong with it.
func (h *Host) sourceStage(m hotty.Message) (stage *Surface, detail string) {
	name, _, _, ok, err := hotty.SourceOf(m)
	if e := (*hotty.Error)(nil); errors.As(err, &e) {
		return nil, e.Detail
	}
	if !ok {
		return nil, ""
	}
	stage = h.surfaces[name]
	if stage == nil || stage.cells || stage.stage != "" || stage.detached {
		return nil, name + " is no stage for a source"
	}
	return stage, ""
}

// still ends a stage's motion: it is an ordinary surface until its next
// plan, whose rev then starts anew.
func (s *Surface) still() { s.plan, s.taking = nil, "" }

// refuses says why a source or a cells surface does not take a command, ""
// for one it takes.
func (s *Surface) refuses(a string, m hotty.Message) string {
	switch {
	case s.cells && slices.Contains([]string{"delta", "field", "focus", "detach", "hit"}, a):
		return a + " on a cells surface"
	case s.stage != "" && slices.Contains([]string{"place", "field", "focus", "detach", "hit"}, a):
		return a + " on a source"
	case s.cells && a == "place":
		for _, kv := range m.Control {
			if !slices.Contains([]string{"a", "s", "c", "r", "C", "n", "q", "ack"}, kv.K) {
				return "a cells placement takes no " + kv.K
			}
		}
		if r := hotty.Get(m.Control, "r"); r == "" || r == "auto" {
			return "a cells placement has no auto rows"
		}
	}
	return ""
}

// placeStage places a stage with its plan, or gives it the next. A plan it
// refuses leaves the stage as it was.
func (h *Host) placeStage(s *Surface, m hotty.Message) (code, detail string, extra hotty.Control) {
	p, err := hotty.MotionOf(m)
	if e := (*hotty.Error)(nil); errors.As(err, &e) {
		return e.Code, e.Detail, nil
	}
	size, err := hotty.PlacementOf(m)
	if e := (*hotty.Error)(nil); errors.As(err, &e) {
		return e.Code, e.Detail, nil
	}
	parts := h.stages(hotty.FeatureParts) && h.hears(hotty.FeatureCells)
	if !parts {
		withoutParts(&p)
	}
	switch {
	case s.detached:
		return hotty.EDETACHED, s.name, nil
	case !h.alt || !parts && (h.scr.col != 0 || h.scr.row != h.scr.top):
		return hotty.EINVAL, "a stage is at the top left of the alternate screen", nil
	case parts && (h.scr.col+size.Cols > h.scr.cols || h.scr.row-h.scr.top+size.Rows > h.scr.rows):
		return hotty.EINVAL, "a stage is on the screen", nil
	case s.plan != nil && p.Rev <= s.plan.Rev:
		return hotty.EINVAL, "stale rev", nil
	}
	for _, o := range h.surfaces {
		if o != s && o.plan != nil {
			return hotty.EINVAL, o.name + " is the stage", nil
		}
	}
	poses := [][]hotty.MotionView{p.Views}
	for _, r := range p.Routes {
		poses = append(poses, r.Views)
	}
	if p.Via != nil {
		poses = append(poses, p.Via.Views)
	}
	for _, v := range slices.Concat(poses...) {
		if src := h.surfaces[v.Src]; v.Src != "" && (src == nil || src.stage != s.name || src.stageGen != s.gen) {
			return hotty.EINVAL, "view " + v.ID + ": " + v.Src + " is no source of " + s.name, nil
		}
	}
	live := func(v hotty.MotionView) (at hotty.Rect, detail string) {
		c := h.surfaces[v.Cells+v.Held]
		if v.Held != "" && (c == nil || c.cells || c.stage != "" || !c.placed || !c.alt || c.plan != nil || c.place.Z >= size.Z) {
			return at, "view " + v.ID + ": " + v.Held + " is not placed under the stage"
		}
		if v.Cells != "" && (!h.hears(hotty.FeatureCells) || c == nil || !c.cells || !c.placed || !c.alt) {
			return at, "view " + v.ID + ": no cells " + v.Cells
		}
		part := hotty.Part{Cols: c.place.Cols, Rows: c.place.Rows}
		if v.Part != nil {
			if v.Part.Col+v.Part.Cols > part.Cols || v.Part.Row+v.Part.Rows > part.Rows {
				return at, "view " + v.ID + ": its part is out of its surface"
			}
			part = *v.Part
		}
		col, row := c.col-h.scr.col+part.Col, c.row-h.scr.row+part.Row
		if col < 0 || col+part.Cols > size.Cols || row < 0 || row+part.Rows > size.Rows {
			return at, "view " + v.ID + ": its cells are out of the stage"
		}
		css := h.caps.CellCSS
		return hotty.Rect{X: float64(col) * css.W, Y: float64(row) * css.H, W: float64(part.Cols) * css.W, H: float64(part.Rows) * css.H}, ""
	}
	if p.Via != nil {
		for i, v := range p.Via.Views {
			if v.Cells+v.Held == "" {
				continue
			}
			at, detail := live(v)
			if detail != "" {
				return hotty.EINVAL, "via: " + detail, nil
			}
			if v.R == nil {
				p.Via.Views[i].R = &at
			}
		}
	}
	for i, v := range p.Views {
		if v.Cells+v.Held == "" {
			continue
		}
		at, detail := live(v)
		if detail != "" {
			return hotty.EINVAL, detail, nil
		}
		if r := v.R; r != nil && max(math.Abs(r.X-at.X), math.Abs(r.Y-at.Y), math.Abs(r.W-at.W), math.Abs(r.H-at.H)) > 0.5 {
			return hotty.EINVAL, "view " + v.ID + ": r is not where its cells are", nil
		}
		p.Views[i].R = &at
	}
	if code, detail, extra = h.place(s, m); code != "" {
		return code, detail, extra
	}
	s.moves = (p.MS == nil || *p.MS > 0) && h.stages(hotty.FeatureParts) && (s.route != "" || usesParts(&p))
	s.plan, s.taking, s.camera = &p, "", hotty.Camera{K: 1}
	s.route, s.scrubbed = "", hotty.ScrubTo{}
	if p.Camera != nil {
		s.camera = *p.Camera
	}
	return "", "", extra
}

// withoutParts drops what a host that lacks FeatureParts does not know.
func withoutParts(p *hotty.MotionPlan) {
	p.Ease, p.Via = nil, nil
	for i := range p.Views {
		v := &p.Views[i]
		*v = hotty.MotionView{ID: v.ID, Src: v.Src, Cells: v.Cells, R: v.R, Clip: v.Clip, Alpha: v.Alpha, World: v.World, Scroll: v.Scroll, Hit: v.Hit}
	}
}

// usesParts is whether a plan has what FeatureParts adds to one.
func usesParts(p *hotty.MotionPlan) bool {
	return p.Ease != nil || p.Via != nil || slices.ContainsFunc(p.Views, func(v hotty.MotionView) bool {
		return v.Part != nil || v.Held != "" || v.Pin != "" || v.When != nil || v.From != nil
	})
}

// scrubStage moves a route of a stage as the program says.
func (h *Host) scrubStage(s *Surface, m hotty.Message) (code, detail string) {
	route, to, err := hotty.ScrubOf(m)
	if e := (*hotty.Error)(nil); errors.As(err, &e) {
		return e.Code, e.Detail
	}
	if s.plan == nil || !h.stages(hotty.FeatureParts) {
		return hotty.EINVAL, s.name + " is no stage to scrub"
	}
	if _, ok := s.plan.Routes[route]; !ok {
		return hotty.EINVAL, "no route " + route
	}
	if s.taking != "" {
		return "", "" // the user has it
	}
	s.moves = to.MS > 0
	if s.route, s.scrubbed = route, to; to.At == 0 {
		s.route = ""
	}
	return "", ""
}

// Scrubbed is the route that the program has moved the stage along since its
// last plan (hotty.Scrub), and where to: "" for none, or one back at 0.
func (s *Surface) Scrubbed() (route string, to hotty.ScrubTo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.route, s.scrubbed
}

// StageLanded has a stage's move land (SPEC §9.14): the program hears
// EventLanded, once for a plan that uses FeatureParts or comes after a
// scrub, or for a scrub with MS. ErrNoAction, and no event, where the last of
// them moved nothing, or it has heard it.
func (h *Host) StageLanded(stage string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, err := h.stageNow(stage)
	if err != nil {
		return err
	}
	if !s.moves {
		return ErrNoAction
	}
	s.moves = false
	h.send(hotty.EncodeEvent(hotty.Event{Surface: s.name, Kind: hotty.EventLanded, Rev: s.plan.Rev}))
	return nil
}

// Plan is the stage's plan, as the program last sent it with each view's
// cells given their rectangle: nil for a surface that is no stage, or is
// hidden. It is the host's own, to read and not to change.
func (s *Surface) Plan() *hotty.MotionPlan {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.plan
}

// Stage is the surface a source was made for (hotty.Source), "" for any
// other. Its Placement then has the source's size.
func (s *Surface) Stage() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stage
}

// Cells reports whether the surface is a cells surface (hotty.Cells).
func (s *Surface) Cells() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cells
}

// stageView is a placed stage that takes a gesture now, and the view of its
// plan with an id.
func (h *Host) stageView(stage, view string) (*Surface, hotty.MotionHit, error) {
	s, err := h.target(stage)
	if err != nil {
		return nil, hotty.MotionHit{}, err
	}
	switch {
	case s.plan == nil:
		return nil, hotty.MotionHit{}, fmt.Errorf("%w: %s", ErrNotStage, stage)
	case s.taking != "":
		return nil, hotty.MotionHit{}, fmt.Errorf("%w: it took %s", ErrTaking, s.taking)
	}
	i := slices.IndexFunc(s.plan.Views, func(v hotty.MotionView) bool { return v.ID == view })
	if i < 0 {
		return nil, hotty.MotionHit{}, fmt.Errorf("%w: %s in %s", ErrNoView, view, stage)
	}
	if hit := s.plan.Views[i].Hit; hit != nil {
		return s, *hit, nil
	}
	return nil, hotty.MotionHit{}, fmt.Errorf("%w: %s takes no pointer", ErrNoAction, view)
}

// act reports an action taken, and has the stage wait for the plan that
// answers it (SPEC §9.12).
func (h *Host) act(s *Surface, action string, travel hotty.Vec2, drop string) error {
	if action == "" {
		return ErrNoAction
	}
	s.taking = action
	h.send(hotty.EncodeEvent(hotty.Event{Surface: s.name, Kind: hotty.EventMotion, Target: action,
		Rev: s.plan.Rev, Travel: &travel, Drop: drop, Camera: &s.camera}))
	return nil
}

// StageTap clicks a view of a stage's plan (SPEC §5.6): the program hears
// EventMotion with the view's Tap. ErrNoAction, and no event, where it has
// none, and ErrTaking while the stage waits for the plan that answers the
// action before.
func (h *Host) StageTap(stage, view string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, hit, err := h.stageView(stage, view)
	if err != nil {
		return err
	}
	return h.act(s, hit.Tap, hotty.Vec2{}, "")
}

// StageDrag drags a view of a stage's plan by travel, in CSS pixels, with
// the mouse, and lets it go over the view onto ("" for none), and reports
// the action taken (SPEC §5.6): the program hears EventMotion with it. It
// is "", with no event, for a drag let go short of its route's Threshold,
// which the host takes back by itself. The way the drag goes is that of the
// longer of travel's two. A stage whose plan has a Camera pans instead, and
// the program hears EventCamera.
func (h *Host) StageDrag(stage, view string, travel hotty.Vec2, onto string) (action string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, hit, err := h.stageView(stage, view)
	if err != nil {
		return "", err
	}
	if s.plan.Camera != nil {
		h.moveCamera(s, hotty.Camera{X: s.camera.X + travel.X, Y: s.camera.Y + travel.Y, K: s.camera.K})
		return "", nil
	}
	along, way := travel.X, [2]string{hit.Left, hit.Right}
	vertical := math.Abs(travel.Y) > math.Abs(travel.X)
	if vertical {
		along, way = travel.Y, [2]string{hit.Up, hit.Down}
	}
	if vertical && hit.Reorder != "" {
		_, over, err := h.stageView(stage, onto)
		if err != nil || over.Reorder == "" {
			return "", nil // let go on nothing that takes it
		}
		return hit.Reorder, h.act(s, hit.Reorder, travel, over.Reorder)
	}
	i := 0
	if along > 0 {
		i = 1
	}
	action = way[i]
	if r := s.viewRect(view); hit.Resize != "" && r != nil && vertical == (r.W > r.H) {
		// A divider takes any travel: its routes are how it looks on the way.
		return hit.Resize, h.act(s, hit.Resize, travel, "")
	}
	if action == "" {
		return "", ErrNoAction
	}
	route, ok := s.plan.Routes[action]
	threshold := float64(hotty.MotionThreshold)
	if route.Threshold != nil {
		threshold = *route.Threshold
	}
	if !ok || math.Abs(along) < threshold {
		return "", nil
	}
	return action, h.act(s, action, travel, "")
}

// viewRect is where a view of the plan is.
func (s *Surface) viewRect(view string) *hotty.Rect {
	for _, v := range s.plan.Views {
		if v.ID == view {
			return v.R
		}
	}
	return nil
}

// StageReveal pinches a stage out, far enough to take its plan's Reveal
// (SPEC §5.6): the program hears EventMotion with it.
func (h *Host) StageReveal(stage string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, err := h.stageNow(stage)
	if err != nil {
		return err
	}
	if s.plan.Camera != nil {
		return ErrNoAction
	}
	return h.act(s, s.plan.Reveal, hotty.Vec2{}, "")
}

// StageCamera pans and zooms a stage whose plan has a Camera to c, kept
// within hotty.CameraMin and CameraMax (SPEC §5.6): the program hears
// one EventCamera, its last, with the camera let go and at rest.
func (h *Host) StageCamera(stage string, c hotty.Camera) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, err := h.stageNow(stage)
	if err != nil {
		return err
	}
	if s.plan.Camera == nil {
		return ErrNoAction
	}
	h.moveCamera(s, c)
	return nil
}

// stageNow is a placed stage that takes a gesture now.
func (h *Host) stageNow(stage string) (*Surface, error) {
	s, err := h.target(stage)
	switch {
	case err != nil:
		return nil, err
	case s.plan == nil:
		return nil, fmt.Errorf("%w: %s", ErrNotStage, stage)
	case s.taking != "":
		return nil, fmt.Errorf("%w: it took %s", ErrTaking, s.taking)
	}
	return s, nil
}

func (h *Host) moveCamera(s *Surface, c hotty.Camera) {
	c.K = min(max(c.K, hotty.CameraMin), hotty.CameraMax)
	s.camera = c
	h.send(hotty.EncodeEvent(hotty.Event{Surface: s.name, Kind: hotty.EventCamera, Rev: s.plan.Rev, Camera: &c, Phase: hotty.PhaseRest}))
}

// Composed is the text a stage shows at rest, for a test: its plan's views
// from back to front, a line for each that shows something, its id, then
// what its source says or the name of its cells.
func (h *Host) Composed(stage string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.surfaces[stage]
	if s == nil || s.plan == nil {
		return ""
	}
	var b strings.Builder
	for _, v := range s.plan.Views {
		switch {
		case v.Cells+v.Held != "":
			part := ""
			if p := v.Part; p != nil {
				part = fmt.Sprintf(" %d,%d %dx%d", p.Col, p.Row, p.Cols, p.Rows)
			}
			fmt.Fprintf(&b, "%s: [%s%s]\n", v.ID, v.Cells+v.Held, part)
		case v.Src != "" && h.surfaces[v.Src] != nil:
			fmt.Fprintf(&b, "%s: %s\n", v.ID, strings.Join(strings.Fields(textOf(h.surfaces[v.Src].doc)), " "))
		}
	}
	return b.String()
}
