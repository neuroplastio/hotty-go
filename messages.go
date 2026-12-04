package hotty

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/tinylib/msgp/msgp"
)

// Event kinds (SPEC §9). A program ignores kinds it does not know: later
// versions add some.
const (
	EventContextMenu = "contextmenu" // a gesture on an element with data-on~=contextmenu
	EventAuxClick    = "auxclick"    // another button released where it was pressed
	EventClick       = "click"       // a button, link, summary or data-on~=click element was activated
	EventChange      = "change"      // a control's value was committed, or a box toggled
	EventInput       = "input"       // an edit of a control with data-on~=input
	EventCaret       = "caret"       // the user moved a text field's selection, and no input says so, with data-on~=caret
	EventSubmit      = "submit"      // a form was submitted; the detail is its fields
	EventPress       = "press"       // a press anywhere in a placement made with Press
	EventFocus       = "focus"       // the user focused an element; Target names it (SPEC §10.1)
	EventBlur        = "blur"        // the surface gave the keyboard back
	EventFit         = "fit"         // the rows the document needs changed, on a placement made with Fit
	EventHover       = "hover"       // the element under the pointer changed, or the pointer left, on a placement made with Hover
	EventMove        = "move"        // the pointer moved over an element with data-on~=move, or left it (SPEC §9.4)
	EventView        = "view"        // which elements with data-on~=view are in view, or where, changed (SPEC §9.5)

	// The terminal's events, which belong to no surface: Surface and
	// Target are empty.
	EventCommand = "command" // an edit command the program takes, by its key or a menu, or a pick from its own menu (SPEC §10.6, §10.7)
	EventCaps    = "caps"    // a capability changed (SPEC §4)
	EventPointer = "pointer" // the user pressed, touched or scrolled with another kind of pointer than the program last heard of, or for the first time (SPEC §9)

	// A drag (SPEC §9.1), on an element with data-on~=drag. In the host's
	// events (Drags), EventDrag stands for all three.
	EventDragStart = "dragstart" // a drag began on the element
	EventDrag      = "drag"      // the element under the pointer changed
	EventDragEnd   = "dragend"   // the button released, or the drag cut short

	// A gesture (SPEC §9.8), on an element with data-on~=gesture: two
	// fingers or more, or a touchpad's pinch.
	EventGestureStart = "gesturestart" // a second finger touched and one passed the slop, or a touchpad's pinch began
	EventGesture      = "gesture"      // the transform changed, at most once a frame
	EventGestureEnd   = "gestureend"   // fewer than two fingers are left, the pinch ended, or the gesture was cut short

	// EventWheel is a wheel or a touchpad's scroll over an element with
	// data-on~=wheel, in CSS pixels, at most once a frame (SPEC §9.9).
	EventWheel = "wheel"

	// EventWheelEnd is the wheels stopping on an element with
	// data-wheel="move" (SPEC §9.9): Event.Drag.Translation is the sum the
	// host showed, counted as a dragend's is, and Drag.To where its
	// data-release settled.
	EventWheelEnd = "wheelend"

	// EventCoastEnd is a coast cut short (SPEC §9.11), on an element with
	// drag in its data-on and data-coast: Event.Drag.Translation is where
	// it stopped, counted as a dragend's is. A coast that rests sends none.
	EventCoastEnd = "coastend"

	// EventHeading is where a release would settle changing while an
	// element with data-release is dragged (SPEC §9.11): Event.Heading.To
	// is the to a release would give.
	EventHeading = "heading"
)

// The kinds of pointer, as Pointer Events name them (SPEC §9), in
// Event.Pointer. A touchpad is PointerMouse. A program takes a kind it does
// not know, a later version's, as PointerMouse: PointerKind.
const (
	PointerMouse = "mouse"
	PointerPen   = "pen"
	PointerTouch = "touch"
)

// PointerKind is the kind of pointer a program takes pointer as (SPEC §9):
// PointerPen or PointerTouch as they are, and PointerMouse for every other,
// none and a kind this package does not know included.
func PointerKind(pointer string) string {
	if pointer == PointerPen || pointer == PointerTouch {
		return pointer
	}
	return PointerMouse
}

// Pointer buttons in DOM numbering (SPEC §9).
const (
	ButtonPrimary = iota
	ButtonMiddle
	ButtonSecondary
	ButtonBack
	ButtonForward
)

// Event is what the user did in a surface (SPEC §9).
type Event struct {
	Surface string
	// Kind is one of the Event kinds, or one this package does not know.
	Kind string
	// Target is the id of the element that reported; empty where the host
	// sends no t (SPEC §9): for blur, fit and view, for a link without an
	// id (its href is in the detail), and for a press on nothing with an
	// id.
	Target string

	// What the detail carries, read by the event's kind (SDK.md §3.9):
	// each is zero, or nil, when the event does not carry it, or its
	// detail does not decode.

	// Value is a control's value (change, input), or the value attribute
	// of what was clicked (click, auxclick).
	Value string
	// HasValue distinguishes an empty auxclick value attribute from an absent one.
	HasValue bool
	// Checked is a checkbox's or a radio button's state, in a change.
	Checked *bool
	// Rev is the control's revision (SPEC §6.4), in a change, an input and
	// a caret: how many changes the user has made to it. SetField sends it
	// back, so that the host changes nothing the user changed since.
	Rev int
	// Sel is a text field's selection, its anchor then its caret, in bytes
	// of the value's UTF-8 (SPEC §6.4): in a caret, and in an input from a
	// field with data-on~=caret.
	Sel *[2]int
	// Fields are a submitted form's fields in tree order, each its name
	// and its value: two fields of one name are two pairs.
	Fields []FormField
	// Mods are the modifier keys held (ModShift, …), as bits: in a click,
	// a press, a contextmenu, an auxclick, a drag's events, a gesturestart,
	// a wheel and a move.
	Mods int
	// Pointer is the kind of pointer that made the event (SPEC §9), as it
	// came, a later kind included (PointerKind says how to take it): in a click, a
	// press, a contextmenu, a dragstart, a gesturestart, a wheel, a move
	// and a pointer. Empty from the keyboard, on a drag's drag and dragend and a
	// gesture's gesture and gestureend, which belong to their start, and in
	// a 0.9 session.
	Pointer string
	// Finger is a touch's drag's finger, in its dragstart, drag and
	// dragend: the lowest number no finger down held when it touched, so 0
	// for the first (SPEC §9.1). HasFinger says whether the detail has
	// one: false for a mouse's or a pen's drag, for every other event, and
	// in a 0.9 session. A program pairs a drag's events by Surface and
	// Finger.
	Finger    int
	HasFinger bool
	// Cut is true on a dragend that something other than the release or
	// the lift ended: a gesture, a hide, a new document, a lost pointer
	// (SPEC §9.1). A whiteboard drops the stroke such a drag drew.
	Cut bool
	// Link is a link's in a click or auxclick.
	Link *Link
	// FitRows is the rows a fit says the document needs now.
	FitRows int
	// Drag is a dragstart's, a drag's or a dragend's; a coastend's has
	// only Translation, and a wheelend's only Translation and To.
	Drag *Drag
	// Step is where in t the pointer was, for a t with data-steps (SPEC
	// §9, Steps): in a click, a press, an auxclick and a contextmenu from
	// a pointer; nil otherwise.
	Step *Step
	// Move is a move's (SPEC §9.4); its modifier keys are Mods, its kind
	// of pointer Pointer.
	Move *Move
	// Gesture is a gesturestart's, a gesture's or a gestureend's (SPEC
	// §9.8); nil when the detail has no c or r.
	Gesture *Gesture
	// Wheel is a wheel's (SPEC §9.9); nil when the detail has no c or r.
	Wheel *Wheel
	// Hover is a hover's (SPEC §9.4).
	Hover *Hover
	// View is a view's (SPEC §9.5).
	View *View
	// Heading is a heading's (SPEC §9.11).
	Heading *Heading
	// Area is the element's cells for click, press, contextmenu and auxclick.
	Area *Area
	// Button is the DOM button number on auxclick, dragstart, or a press
	// where present, as an 0.8 host sent it for its secondary press. Zero is
	// the primary button or an absent button.
	Button int
	// C and R are the pointer's column and row on contextmenu, auxclick, or
	// a press where present, as Button is. Each is nil when absent.
	C, R *int
	// At is the pointer's cell when both C and R are present.
	At *Cell
	// Count is a click's place in its run of clicks on its element, as
	// the user's platform counts them (SPEC §9): 2 for the second click of
	// a double click, 1 for a single click or the keyboard's. It is 0 for
	// any other kind.
	Count int
	// Command is a command's (SPEC §10.6).
	Command *Command
	// Changed is a caps's: the capabilities that changed, with only the
	// fields the detail has (its Raw), for Merge. A field that became
	// absent is in it empty.
	Changed *Caps

	// Detail is the detail as it came, msgpack: nil when the event has
	// none. It is what a relay passes on (EncodeEvent).
	Detail []byte
}

// Command is an edit command (SPEC §10.6): the program decides what it
// means, and with nothing to do takes it as its Key, as a text field does.
type Command struct {
	// Name is the command: "copy", "cut", "paste", "undo", "redo",
	// "select-all".
	Name string
	// Key is the key that sent it, named as SPEC §10.4 names it; empty for
	// a command from the terminal's menu or a pick from the program's.
	Key string
	// Text is a paste's text, and HasText whether there is one: a paste
	// with nothing on the clipboard, or from a host that cannot read it,
	// has none.
	Text    string
	HasText bool
	// Times is how many key presses the command stands for: a held key's
	// repeats merged while the terminal's stream was paced (SPEC §10.6),
	// 1 otherwise. A program does the command Times times, or what that
	// many would do.
	Times int
}

// Cell is a cell of a surface, from 0 at its top left, as Drag.Col and
// Drag.Row are.
type Cell struct{ Col, Row int }

// Link is a clicked link: its href, as the document has it, and its URL
// resolved against the document's base (SPEC §7.3), "" when the href
// resolves to nothing outside the document.
type Link struct{ Href, URL string }

// Hover is where a hover event says the pointer is (SPEC §9.4); the
// element is the event's Target, empty over nothing with an id and when
// Out.
type Hover struct {
	// Out is true when the pointer left the window: onto the cells or
	// another surface, through a part that lets it through, out of the
	// terminal, or pressed with Alt. Col and Row are then 0.
	Out bool
	// Col and Row are the surface's cell under the pointer when the
	// element changed, from 0 at its top left (not its window's).
	Col, Row int
}

// Step is where in an element the pointer was, for an element with
// data-steps (SPEC §9, Steps): a step from 0 to its count, along its width
// and down its height, measured as a drag's are. HasX and HasY say whether
// the detail has them.
type Step struct {
	X, Y       int
	HasX, HasY bool
}

// Move is where a move says the pointer is over an element with move in
// its data-on (SPEC §9.4); the element is the event's Target.
type Move struct {
	// Out is true when the pointer left the element, or a button was
	// pressed. Col, Row, X and Y are then 0.
	Out bool
	// Col and Row are the surface's cell under the pointer, counted as a
	// drag's are.
	Col, Row int
	// X and Y are the pointer's step in the element, for an element with
	// data-steps, as a drag's are. HasX and HasY say whether the detail
	// has them.
	X, Y       int
	HasX, HasY bool
}

// View is what a view event reports (SPEC §9.5): every element with
// data-on~=view and an id that is in view, not only what changed.
type View struct {
	// Areas are the elements in view by id, each with its whole area,
	// however little of it is shown. One whose area lacks a field is left
	// out.
	Areas map[string]Area
	// AtEnd is true when the document's root is scrolled as far down as it
	// goes, as a root that does not scroll down always is.
	AtEnd bool
}

// Heading is where a dragged element with data-release is heading (SPEC
// §9.11).
type Heading struct {
	// To is where a release would settle, as a dragend's Drag.To says it.
	To string
}

// Drag is where a drag's pointer is (SPEC §9.1); the modifier keys held
// are the event's Mods.
type Drag struct {
	// Col and Row are the surface's cell under the pointer, from 0 at its
	// top left (not its window's). They go on past its edges: negative
	// above it and to its left, its size or more below and to its right.
	Col, Row int
	// X and Y are where in the dragged element the pointer is, for an
	// element with data-steps (SPEC §9.1): a step from 0 to its count,
	// along its width and down its height, measured against the element
	// the drag started on wherever the pointer is. HasX and HasY say
	// whether the detail has them: an element with no steps along an axis
	// has none, and 0 is a step like any other.
	X, Y       int
	HasX, HasY bool
	// TX and TY are where in t the pointer is, for a t with drop in its
	// data-on and data-steps (SPEC §9.1), in drag and dragend: measured as X and Y are, against
	// t's box. HasTX and HasTY say whether the detail has them.
	TX, TY       int
	HasTX, HasTY bool
	// Points are every move a precise drag made since the event before
	// it, oldest first, the last at X and Y: in a drag or a dragend of an
	// element with path in its data-on (SPEC §9.1). A drag elsewhere has
	// none.
	Points []Point
	// Pressure is a pen's pressure at each of Points, from 0 to 1: nil for
	// a mouse, a touch, and a host that can't read it.
	Pressure []float64
	// Translation is how far the pointer moved from where the drag began
	// to the release, across and down, in the surface's CSS pixels; and
	// Velocity how fast it moved as it was let go, in CSS pixels per
	// millisecond, [0, 0] for a pointer held still: in a dragend, as they
	// were at a cut (SPEC §9.1). In a coastend, Translation is where the
	// coast stopped, counted the same way (SPEC §9.11); in a wheelend, the
	// wheels' sum the host showed (SPEC §9.9). HasTranslation and
	// HasVelocity say whether the detail has them, each a pair of floats.
	Translation, Velocity       [2]float64
	HasTranslation, HasVelocity bool
	// To is where the release settled, in a dragend or a wheelend of an
	// element with data-release's dismiss or notches: "left", "right", "up", "down" or
	// "start" for dismiss, the notch as written for notches (SPEC §9.11).
	To string
}

// Gesture is where a gesture's centre is and its transform since the
// start (SPEC §9.8). Each gesture carries the whole transform, never a
// step: a program applies Scale about the centre where the gesture began,
// Rotation, and the centre's move, to the view it had at the start.
type Gesture struct {
	// Col and Row are the surface's cell under the fingers' centre,
	// counted as a drag's are, on past its edges: in a gesturestart where
	// the fingers were when the second touched, after it where the centre
	// is now.
	Col, Row int
	// X and Y are the centre's step in the element, for an element with
	// data-steps, as a drag's are. HasX and HasY say whether the detail
	// has them.
	X, Y       int
	HasX, HasY bool
	// Scale is the fingers' spread over their spread at the start, and
	// Rotation how far they have turned since, in degrees, clockwise,
	// counted on past a whole turn: 1 and 0 in a gesturestart. A host
	// before 0.12 names the rotation angle (EncodeEventFor).
	Scale, Rotation float64
	// Fingers is how many fingers are down; a gestureend counts the one
	// that lifted. A touchpad's pinch has 2.
	Fingers int
	// Translation is how far the fingers' centre moved since the
	// gesturestart, across and down, in the surface's CSS pixels; and
	// Origin where the centre was at the gesturestart, in CSS pixels from
	// the element's border box's top left as the document lays it out,
	// before any transform: in a gestureend, as a dragend's
	// Drag.Translation (SPEC §9.11). HasTranslation and HasOrigin say
	// whether the detail has them, each a pair of floats.
	Translation, Origin       [2]float64
	HasTranslation, HasOrigin bool
	// To is the notch a release settled on, in a gestureend of an element
	// with data-release's notches(scale …), as written (SPEC §9.11).
	To string
}

// Wheel is a wheel over an element that takes it (SPEC §9.9): the modifier
// keys held are the event's Mods, the kind its Pointer.
type Wheel struct {
	// DX and DY are the CSS pixels the wheel would have scrolled, positive
	// to the right and down, summed over a frame.
	DX, DY float64
	// Col and Row are the surface's cell under the pointer, counted as a
	// drag's are.
	Col, Row int
	// X and Y are the pointer's step in the element, for an element with
	// data-steps, as a drag's are. HasX and HasY say whether the detail
	// has them.
	X, Y       int
	HasX, HasY bool
	// Precise is true where the device scrolls by pixels, a touchpad or a
	// free-spinning wheel, and false for a wheel's notches: a canvas zooms
	// on notches, and on ModCtrl, and pans on pixels.
	Precise bool
	// Offset is the pointer in the element, as a WheelEvent's offsetX and
	// offsetY: in CSS pixels from its border box's top left as the
	// document lays it out, before any transform, for an element with
	// data-wheel="move" (SPEC §9.9). HasOffset says whether the detail has
	// it, a pair of floats.
	Offset    [2]float64
	HasOffset bool
}

// EventOf returns the message as an event, if it is one, its detail read
// by its kind.
func EventOf(m Message) (Event, bool) {
	if Get(m.Control, "a") != "ev" {
		return Event{}, false
	}
	e := Event{Surface: Get(m.Control, "s"), Kind: Get(m.Control, "e"), Target: Get(m.Control, "t")}
	if len(m.Payload) > 0 {
		e.Detail = m.Payload
		readDetail(&e)
	}
	if e.Kind == EventClick && e.Count < 1 {
		e.Count = 1
	}
	return e, true
}

// readDetail fills in what e's detail carries for its kind.
func readDetail(e *Event) {
	b := e.Detail
	switch e.Kind {
	case EventClick:
		var d clickDetail
		if decodeBody(b, &d) {
			e.Value, e.Area, e.Mods, e.Count, e.Pointer = d.Value, d.Area, d.Mods, d.Count, d.Pointer
			e.Step = stepAt(d.X, d.Y)
			if d.Href != nil {
				e.Link = &Link{Href: *d.Href, URL: d.URL}
			}
		}
	case EventPress:
		var d pressDetail
		if decodeBody(b, &d) {
			e.Area, e.Mods, e.Button, e.Pointer = d.Area, d.Mods, d.Button, d.Pointer
			readPointerCell(e, d.C, d.R)
			e.Step = stepAt(d.X, d.Y)
		}
	case EventContextMenu:
		var d contextMenuDetail
		if decodeBody(b, &d) {
			e.Area, e.Mods, e.Pointer = d.Area, d.Mods, d.Pointer
			readPointerCell(e, d.C, d.R)
			e.Step = stepAt(d.X, d.Y)
		}
	case EventAuxClick:
		var d auxClickDetail
		if decodeBody(b, &d) {
			e.Area, e.Mods, e.Button = d.Area, d.Mods, d.Button
			if d.Value != nil {
				e.Value, e.HasValue = *d.Value, true
			}
			readPointerCell(e, d.C, d.R)
			e.Step = stepAt(d.X, d.Y)
			if d.Href != nil {
				e.Link = &Link{Href: *d.Href, URL: d.URL}
			}
		}
	case EventChange:
		var d changeDetail
		if decodeBody(b, &d) {
			e.Value, e.Checked, e.Rev = d.Value, d.Checked, d.Rev
		}
	case EventInput:
		var d inputDetail
		if decodeBody(b, &d) && (d.Sel == nil || len(d.Sel) == 2) {
			e.Value, e.Rev, e.Sel = d.Value, d.Rev, pair(d.Sel)
		}
	case EventCaret:
		var d caretDetail
		if decodeBody(b, &d) && len(d.Sel) == 2 {
			e.Sel, e.Rev = pair(d.Sel), d.Rev
		}
	case EventSubmit:
		var d submitDetail
		if decodeBody(b, &d) {
			e.Fields = d.Fields
		}
	case EventFit:
		var d fitDetail
		if decodeBody(b, &d) {
			e.FitRows = d.R
		}
	case EventDragStart:
		var d dragStartDetail
		if decodeBody(b, &d) {
			e.Button, e.Pointer = d.Button, d.Pointer
			readDrag(e, dragDetail{C: d.C, R: d.R, Mods: d.Mods, X: d.X, Y: d.Y, TX: d.TX, TY: d.TY, Finger: d.Finger})
		}
	case EventDrag:
		var d dragDetail
		if decodeBody(b, &d) {
			readDrag(e, d)
			e.Drag.Points, e.Drag.Pressure = d.Pts, d.Pr
		}
	case EventDragEnd:
		var d dragEndDetail
		if decodeBody(b, &d) {
			e.Cut = d.Cut
			readDrag(e, dragDetail{C: d.C, R: d.R, Mods: d.Mods, X: d.X, Y: d.Y, TX: d.TX, TY: d.TY, Finger: d.Finger})
			e.Drag.Points, e.Drag.Pressure, e.Drag.To = d.Pts, d.Pr, d.To
			if len(d.Tr) == 2 {
				e.Drag.Translation, e.Drag.HasTranslation = [2]float64(d.Tr), true
			}
			if len(d.V) == 2 {
				e.Drag.Velocity, e.Drag.HasVelocity = [2]float64(d.V), true
			}
		}
	case EventGestureStart:
		var d gestureStartDetail
		if decodeBody(b, &d) {
			e.Mods, e.Pointer = d.Mods, d.Pointer
			if d.C != nil && d.R != nil {
				e.Gesture = &Gesture{Col: *d.C, Row: *d.R, Scale: 1, Fingers: d.Fingers}
				e.Gesture.X, e.Gesture.Y, e.Gesture.HasX, e.Gesture.HasY = stepsOf(d.X, d.Y)
			}
		}
	case EventGesture, EventGestureEnd:
		var d gestureDetail
		if decodeBody(b, &d) && d.C != nil && d.R != nil {
			e.Gesture = &Gesture{Col: *d.C, Row: *d.R, Scale: 1, Fingers: d.Fingers}
			e.Gesture.X, e.Gesture.Y, e.Gesture.HasX, e.Gesture.HasY = stepsOf(d.X, d.Y)
			if d.Scale != nil {
				e.Gesture.Scale = *d.Scale
			}
			if r := cmp.Or(d.Rotation, d.Angle); r != nil {
				e.Gesture.Rotation = *r
			}
			if len(d.Tr) == 2 {
				e.Gesture.Translation, e.Gesture.HasTranslation = [2]float64(d.Tr), true
			}
			e.Gesture.To = d.To
			if len(d.Origin) == 2 {
				e.Gesture.Origin, e.Gesture.HasOrigin = [2]float64(d.Origin), true
			}
		}
	case EventWheel:
		var d wheelDetail
		if decodeBody(b, &d) {
			e.Mods, e.Pointer = d.Mods, d.Pointer
			if d.C != nil && d.R != nil {
				e.Wheel = &Wheel{DX: d.DX, DY: d.DY, Col: *d.C, Row: *d.R, Precise: d.Precise}
				e.Wheel.X, e.Wheel.Y, e.Wheel.HasX, e.Wheel.HasY = stepsOf(d.X, d.Y)
				if len(d.Off) == 2 {
					e.Wheel.Offset, e.Wheel.HasOffset = [2]float64(d.Off), true
				}
			}
		}
	case EventCoastEnd:
		var d coastDetail
		if decodeBody(b, &d) {
			e.Drag = &Drag{}
			if len(d.Tr) == 2 {
				e.Drag.Translation, e.Drag.HasTranslation = [2]float64(d.Tr), true
			}
		}
	case EventWheelEnd:
		var d wheelEndDetail
		if decodeBody(b, &d) {
			e.Drag = &Drag{To: d.To}
			if len(d.Tr) == 2 {
				e.Drag.Translation, e.Drag.HasTranslation = [2]float64(d.Tr), true
			}
		}
	case EventPointer:
		var d pointerDetail
		if decodeBody(b, &d) {
			e.Pointer = d.Pointer
		}
	case EventView:
		var d viewDetail
		if decodeBody(b, &d) {
			e.View = &View{Areas: map[string]Area{}, AtEnd: d.End}
			for id, a := range d.In {
				if a.C != nil && a.R != nil && a.W != nil && a.H != nil {
					e.View.Areas[id] = Area{Col: *a.C, Row: *a.R, W: *a.W, H: *a.H}
				}
			}
		}
	case EventHeading:
		var d headingDetail
		if decodeBody(b, &d) {
			e.Heading = &Heading{To: d.To}
		}
	case EventCommand:
		var d commandDetail
		if decodeBody(b, &d) && d.Name != "" {
			e.Command = &Command{Name: d.Name, Key: d.Key, Times: max(d.Times, 1)}
			if d.Text != nil {
				e.Command.Text, e.Command.HasText = *d.Text, true
			}
		}
	case EventCaps:
		if c, ok := CapsOf(b); ok {
			e.Changed = &c
		}
	case EventHover:
		var d hoverDetail
		switch {
		case !decodeBody(b, &d):
		case d.Out:
			e.Hover = &Hover{Out: true}
		case d.C != nil && d.R != nil:
			e.Hover = &Hover{Col: *d.C, Row: *d.R}
		}
	case EventMove:
		var d moveDetail
		switch {
		case !decodeBody(b, &d):
		case d.Out:
			e.Move = &Move{Out: true}
		case d.C != nil && d.R != nil:
			e.Move, e.Mods, e.Pointer = &Move{Col: *d.C, Row: *d.R}, d.Mods, d.Pointer
			e.Move.X, e.Move.Y, e.Move.HasX, e.Move.HasY = stepsOf(d.X, d.Y)
		}
	}
}

// stepAt is a detail's x and y as a Step; nil when it has neither.
func stepAt(x, y *int) *Step {
	if x == nil && y == nil {
		return nil
	}
	var st Step
	st.X, st.Y, st.HasX, st.HasY = stepsOf(x, y)
	return &st
}

func readPointerCell(e *Event, c, r *int) {
	e.C, e.R = c, r
	if c != nil && r != nil {
		e.At = &Cell{Col: *c, Row: *r}
	}
}

// stepsOf is a detail's x and y as steps, each with whether it came.
func stepsOf(x, y *int) (sx, sy int, hasX, hasY bool) {
	if x != nil {
		sx, hasX = *x, true
	}
	if y != nil {
		sy, hasY = *y, true
	}
	return sx, sy, hasX, hasY
}

// stepOf is a step for a detail: nil when it has none.
// stepXY is st's x and y for a detail, each nil where st has none.
func stepXY(st *Step) (x, y *int) {
	if st == nil {
		return nil, nil
	}
	return stepOf(st.X, st.HasX), stepOf(st.Y, st.HasY)
}

func stepOf(v int, has bool) *int {
	if !has {
		return nil
	}
	return &v
}

func readDrag(e *Event, d dragDetail) {
	e.Drag, e.Mods = &Drag{Col: d.C, Row: d.R}, d.Mods
	if d.Finger != nil {
		e.Finger, e.HasFinger = *d.Finger, true
	}
	if d.X != nil {
		e.Drag.X, e.Drag.HasX = *d.X, true
	}
	if d.Y != nil {
		e.Drag.Y, e.Drag.HasY = *d.Y, true
	}
	if d.TX != nil {
		e.Drag.TX, e.Drag.HasTX = *d.TX, true
	}
	if d.TY != nil {
		e.Drag.TY, e.Drag.HasTY = *d.TY, true
	}
}

// EncodeEvent is the event as a host sends it (SPEC §9): what a relay
// writes to a program, the surface named as the program knows it, or a
// host's own. The detail is e.Detail when it has one, as it came, and
// otherwise what e carries for its kind, each field as its type. Never
// compressed (SPEC §3.3).
func EncodeEvent(e Event) string { return EncodeEventFor(e, "") }

// EncodeEventFor is EncodeEvent in a session of the given version (SPEC
// §4), "" for Version: what e carries goes by that version's names, a
// gesture's Rotation as angle before 0.12. A Detail goes as it came.
func EncodeEventFor(e Event, version string) string {
	body := e.Detail
	if body == nil {
		body = detailOf(e, version)
	}
	if e.Kind == EventCommand || e.Kind == EventCaps || e.Kind == EventPointer {
		return EncodePlain(Control{{"a", "ev"}, {"e", e.Kind}}, body)
	}
	ctl := Control{{"a", "ev"}, {"s", e.Surface}, {"e", e.Kind}}
	if e.Target != "" {
		ctl = append(ctl, KV{"t", e.Target})
	}
	return EncodePlain(ctl, body)
}

// detailOf is the detail of what e carries for its kind, in a session of
// the version; nil for none.
func detailOf(e Event, version string) []byte {
	var d msgp.Encodable
	switch e.Kind {
	case EventClick:
		c := clickDetail{Area: e.Area, Mods: e.Mods, Pointer: e.Pointer, Value: e.Value}
		c.X, c.Y = stepXY(e.Step)
		if e.Count > 1 {
			c.Count = e.Count
		}
		if e.Link != nil {
			c.Href, c.URL = &e.Link.Href, e.Link.URL
		}
		if c == (clickDetail{}) {
			return nil
		}
		d = &c
	case EventPress, EventContextMenu, EventAuxClick:
		c, r := e.C, e.R
		if e.At != nil {
			c, r = &e.At.Col, &e.At.Row
		}
		switch e.Kind {
		case EventPress:
			p := pressDetail{Area: e.Area, Mods: e.Mods, Pointer: e.Pointer, Button: e.Button, C: c, R: r}
			p.X, p.Y = stepXY(e.Step)
			if p == (pressDetail{}) {
				return nil
			}
			d = &p
		case EventContextMenu:
			m := contextMenuDetail{Area: e.Area, Mods: e.Mods, Pointer: e.Pointer, C: c, R: r}
			m.X, m.Y = stepXY(e.Step)
			if m == (contextMenuDetail{}) {
				return nil
			}
			d = &m
		case EventAuxClick:
			a := auxClickDetail{Area: e.Area, Mods: e.Mods, Button: e.Button, C: c, R: r}
			a.X, a.Y = stepXY(e.Step)
			if e.HasValue || e.Value != "" {
				a.Value = &e.Value
			}
			if e.Link != nil {
				a.Href, a.URL = &e.Link.Href, e.Link.URL
			}
			if a == (auxClickDetail{}) {
				return nil
			}
			d = &a
		}
	case EventChange:
		d = &changeDetail{Checked: e.Checked, Value: e.Value, Rev: e.Rev}
	case EventInput:
		in := inputDetail{Value: e.Value, Rev: e.Rev}
		if e.Sel != nil {
			in.Sel = e.Sel[:]
		}
		d = &in
	case EventCaret:
		c := caretDetail{Rev: e.Rev}
		if e.Sel != nil {
			c.Sel = e.Sel[:]
		}
		d = &c
	case EventSubmit:
		// A submit always has its fields, none included (SPEC §9).
		d = &submitDetail{Fields: e.Fields}
	case EventFit:
		d = &fitDetail{R: e.FitRows}
	case EventDragStart, EventDrag, EventDragEnd:
		if e.Drag == nil {
			return nil
		}
		g := e.Drag
		dd := dragDetail{C: g.Col, R: g.Row, Mods: e.Mods, Finger: stepOf(e.Finger, e.HasFinger)}
		if g.HasX {
			dd.X = &g.X
		}
		if g.HasY {
			dd.Y = &g.Y
		}
		if g.HasTX {
			dd.TX = &g.TX
		}
		if g.HasTY {
			dd.TY = &g.TY
		}
		switch e.Kind {
		case EventDragStart:
			d = &dragStartDetail{C: dd.C, R: dd.R, Mods: dd.Mods, Pointer: e.Pointer, X: dd.X, Y: dd.Y, TX: dd.TX, TY: dd.TY, Finger: dd.Finger, Button: e.Button}
		case EventDragEnd:
			de := dragEndDetail{C: dd.C, R: dd.R, Mods: dd.Mods, X: dd.X, Y: dd.Y, TX: dd.TX, TY: dd.TY, Finger: dd.Finger, Cut: e.Cut, Pts: g.Points, Pr: g.Pressure, To: g.To}
			if g.HasTranslation {
				de.Tr = g.Translation[:]
			}
			if g.HasVelocity {
				de.V = g.Velocity[:]
			}
			d = &de
		default:
			dd.Pts, dd.Pr = g.Points, g.Pressure
			d = &dd
		}
	case EventGestureStart, EventGesture, EventGestureEnd:
		g := e.Gesture
		if g == nil {
			return nil
		}
		if e.Kind == EventGestureStart {
			d = &gestureStartDetail{C: &g.Col, R: &g.Row, X: stepOf(g.X, g.HasX), Y: stepOf(g.Y, g.HasY), Fingers: g.Fingers, Mods: e.Mods, Pointer: e.Pointer}
		} else {
			gd := gestureDetail{Scale: &g.Scale, Rotation: &g.Rotation, C: &g.Col, R: &g.Row, X: stepOf(g.X, g.HasX), Y: stepOf(g.Y, g.HasY), Fingers: g.Fingers}
			if version != "" && versionBefore(version, "0.12") {
				gd.Rotation, gd.Angle = nil, &g.Rotation
			}
			if g.HasTranslation {
				gd.Tr = g.Translation[:]
			}
			gd.To = g.To
			if g.HasOrigin {
				gd.Origin = g.Origin[:]
			}
			d = &gd
		}
	case EventWheel:
		w := e.Wheel
		if w == nil {
			return nil
		}
		wd := wheelDetail{DX: w.DX, DY: w.DY, C: &w.Col, R: &w.Row, X: stepOf(w.X, w.HasX), Y: stepOf(w.Y, w.HasY), Mods: e.Mods, Pointer: e.Pointer, Precise: w.Precise}
		if w.HasOffset {
			wd.Off = w.Offset[:]
		}
		d = &wd
	case EventCoastEnd:
		if e.Drag == nil {
			return nil
		}
		var cd coastDetail
		if e.Drag.HasTranslation {
			cd.Tr = e.Drag.Translation[:]
		}
		d = &cd
	case EventWheelEnd:
		if e.Drag == nil {
			return nil
		}
		wd := wheelEndDetail{To: e.Drag.To}
		if e.Drag.HasTranslation {
			wd.Tr = e.Drag.Translation[:]
		}
		d = &wd
	case EventPointer:
		if e.Pointer == "" {
			return nil
		}
		d = &pointerDetail{Pointer: e.Pointer}
	case EventHover:
		switch h := e.Hover; {
		case h == nil:
			return nil
		case h.Out:
			d = &hoverDetail{Out: true}
		default:
			d = &hoverDetail{C: &h.Col, R: &h.Row}
		}
	case EventMove:
		switch m := e.Move; {
		case m == nil:
			return nil
		case m.Out:
			d = &moveDetail{Out: true}
		default:
			d = &moveDetail{C: &m.Col, R: &m.Row, Mods: e.Mods, Pointer: e.Pointer, X: stepOf(m.X, m.HasX), Y: stepOf(m.Y, m.HasY)}
		}
	case EventView:
		if e.View == nil {
			return nil
		}
		in := make(map[string]viewArea, len(e.View.Areas))
		for id, a := range e.View.Areas {
			in[id] = viewArea{C: &a.Col, R: &a.Row, W: &a.W, H: &a.H}
		}
		d = &viewDetail{In: in, End: e.View.AtEnd}
	case EventHeading:
		if e.Heading == nil {
			return nil
		}
		d = &headingDetail{To: e.Heading.To}
	case EventCommand:
		if e.Command == nil {
			return nil
		}
		c := commandDetail{Name: e.Command.Name, Key: e.Command.Key}
		if e.Command.Times > 1 {
			c.Times = e.Command.Times
		}
		if e.Command.HasText {
			c.Text = &e.Command.Text
		}
		d = &c
	case EventCaps:
		if e.Changed == nil {
			return nil
		}
		return e.Changed.Raw
	default:
		return nil
	}
	return encodeBody(d)
}

// Error codes, in a reply's Code (SPEC §3.6).
const (
	EINVAL    = "EINVAL"    // an unknown action or op, a bad name, a missing key, a value out of range
	ENOENT    = "ENOENT"    // no surface of that name
	ENOTARGET = "ENOTARGET" // no element with that id; the detail is the id, or ids comma-separated
	EDETACHED = "EDETACHED" // the surface is detached (SPEC §5.5)
	EQUOTA    = "EQUOTA"    // over one of the host's limits (SPEC §13)
	EBUDGET   = "EBUDGET"   // the host gave up on work over its time budget
	ENOTERM   = "ENOTERM"   // no terminal attached to check the command or lay its document out: a multiplexer kept it unchecked (SPEC §3.6, §5.2)
	ESTALE    = "ESTALE"    // an a=field made against another rev than the control's: the user changed it since; the detail is its rev (SPEC §6.4)
	EVERSION  = "EVERSION"  // a query lists no version the host speaks; the detail is those it speaks (SPEC §4)
)

// Reply is the host's answer to a command (SPEC §3.6).
type Reply struct {
	OK bool
	// Re is the action answered: "doc", "place", "q", ….
	Re string
	// N is the request number, if the command had one (option N).
	N int
	// Surface is the surface the command named, if any.
	Surface string
	// Cols and Rows are a placement's size, in a reply to place: with
	// Placement.Rows 0, the rows the host chose.
	Cols, Rows int
	// Op is the index of the op at fault, from 0, in an error answering a
	// delta (the control key i, SPEC §6.1); HasOp says whether the reply
	// has one, since 0 is an index like any other.
	Op    int
	HasOp bool
	// Code and Detail say what went wrong, when not OK: empty when the
	// error's body does not decode.
	Code, Detail string
	// Caps are the capabilities an ok reply to a query carries: nil when
	// it carries none, or they do not decode.
	Caps *Caps
	// Hit is what the cell holds in an ok reply to hit (SPEC §9.7): nil
	// for any other reply, or when the body does not decode.
	Hit *HitCell
	// Message is the reply as it came.
	Message Message
}

// ReplyOf returns the message as a reply, if it is one, its body read.
func ReplyOf(m Message) (Reply, bool) {
	a := Get(m.Control, "a")
	if a != "ok" && a != "err" {
		return Reply{}, false
	}
	n, _ := strconv.Atoi(Get(m.Control, "n"))
	c, _ := strconv.Atoi(Get(m.Control, "c"))
	rows, _ := strconv.Atoi(Get(m.Control, "r"))
	i, hasOp := Lookup(m.Control, "i")
	op, err := strconv.Atoi(i)
	r := Reply{HasOp: hasOp && err == nil && op >= 0, Op: max(op, 0), OK: a == "ok", Re: Get(m.Control, "re"), N: n, Surface: Get(m.Control, "s"), Cols: c, Rows: rows, Message: m}
	switch {
	case !r.OK:
		var e errorBody
		if decodeBody(m.Payload, &e) {
			r.Code, r.Detail = e.Code, e.Detail
		}
	case r.Re == "hit":
		var hit HitCell
		if decodeBody(m.Payload, &hit) {
			r.Hit = &hit
		}
	case r.Re == "q" && len(m.Payload) > 0:
		if caps, ok := CapsOf(m.Payload); ok {
			r.Caps = &caps
		}
	}
	return r, true
}

// CapsOf reads capabilities from the body of a reply to a query (SPEC §4),
// and reports whether it decoded: what a relay that stored or was handed
// them reads them with. Raw is a copy of body.
func CapsOf(body []byte) (Caps, bool) {
	var caps Caps
	if !decodeBody(body, &caps) {
		return Caps{}, false
	}
	caps.Raw = slices.Clone(body)
	return caps, true
}

// Speaks reports whether a query lists a version among Versions, the
// versions the program speaks (v, SPEC §4): whether SharedVersion has one.
// A host that speaks them answers it with its capabilities, and any other
// query with EVERSION: ReplyQuery.
func Speaks(query Control) bool {
	_, ok := SharedVersion(query)
	return ok
}

// SharedVersion is the highest version a query lists (v, SPEC §4) that is
// among Versions, the one a host that speaks them answers in; false when
// the query lists none. A host that speaks 0.11 as well answers v=0.11 in
// 0.11, and v=0.11,0.12 in 0.12.
func SharedVersion(query Control) (string, bool) {
	listed := strings.Split(Get(query, "v"), ",")
	for _, v := range slices.Backward(Versions()) {
		if slices.Contains(listed, v) {
			return v, true
		}
	}
	return "", false
}

// ReplyQuery is a host's answer to a query (SPEC §4), for a host that speaks
// Versions: caps, as ReplyCaps writes them, with V the version SharedVersion
// finds, and an EVERSION error when the query lists none, its detail the
// versions spoken, comma-separated (0.11,0.12). caps.V is replaced, in
// caps.Raw too; the host speaks that version to the program from then on, which a host that
// keeps a session's version learns from SharedVersion.
func ReplyQuery(query Control, caps Caps) string {
	n := Get(query, "n")
	v, ok := SharedVersion(query)
	if !ok {
		return ReplyErr(n, "", "q", EVERSION, strings.Join(Versions(), ","))
	}
	if caps.V != v {
		// Raw, a relay's, names the version of the host behind it: say the
		// one answered, and pass the rest on.
		caps = Merge(caps, Caps{V: v, Raw: encodeBody(&Caps{V: v})})
	}
	return ReplyCaps(n, caps)
}

// ReplyOK is a host's success reply (SPEC §3.6), as a host or a relay
// answering for one writes it to a program: n and surface echo the
// command's, each left out when "", re names the action answered, extra
// keys follow it (a placement's c and r), and body is its msgpack, if any.
// Never compressed (SPEC §3.3).
func ReplyOK(n, surface, re string, extra Control, body []byte) string {
	return EncodePlain(replyControl("ok", n, surface, re, extra), body)
}

// ReplyErr is a host's error reply (SPEC §3.6): the code and detail as its
// body.
func ReplyErr(n, surface, re, code, detail string) string {
	return EncodePlain(replyControl("err", n, surface, re, nil), encodeBody(&errorBody{Code: code, Detail: detail}))
}

// ReplyCaps is a host's answer to a query numbered n (SPEC §4): caps.Raw
// as it is when caps has one, so that a relay passes on the fields it does
// not know, and caps written otherwise.
func ReplyCaps(n string, caps Caps) string {
	body := caps.Raw
	if body == nil {
		body = encodeBody(&caps)
	}
	return ReplyOK(n, "", "q", nil, body)
}

// ReplyDeltaErr is a host's error reply to a delta (SPEC §6.1): as
// ReplyErr, with i, the index of the first op at fault.
func ReplyDeltaErr(n, surface string, op int, code, detail string) string {
	return EncodePlain(replyControl("err", n, surface, "delta", Control{{"i", strconv.Itoa(op)}}), encodeBody(&errorBody{Code: code, Detail: detail}))
}

func replyControl(a, n, surface, re string, extra Control) Control {
	ctl := Control{{"a", a}}
	if n != "" {
		ctl = append(ctl, KV{"n", n})
	}
	if surface != "" {
		ctl = append(ctl, KV{"s", surface})
	}
	ctl = append(ctl, KV{"re", re})
	return append(ctl, extra...)
}

// Err is the reply as an error: nil when OK, else an *Error.
func Err(r Reply) error {
	if r.OK {
		return nil
	}
	return &Error{Code: r.Code, Detail: r.Detail, Re: r.Re, Surface: r.Surface, Op: r.Op, HasOp: r.HasOp}
}

// Error is an error reply (SPEC §3.6).
type Error struct {
	Code    string // EINVAL, ENOENT, …
	Detail  string
	Re      string // the action answered
	Surface string
	// Op is the index of the op at fault, in an error answering a delta,
	// and HasOp whether it names one (Reply.Op).
	Op    int
	HasOp bool
}

// Error says what was refused and why: "hotty: delta card: ENOTARGET (go)".
func (e *Error) Error() string {
	s := "hotty: " + e.Re
	if e.Surface != "" {
		s += " " + e.Surface
	}
	s += ": " + e.Code
	if e.Detail != "" {
		s += " (" + e.Detail + ")"
	}
	return s
}

// HasFeature reports whether the host has an optional feature (SPEC §4):
// FeaturePassthrough, FeatureHover, FeatureCount, FeatureMenu or
// FeatureBackdrop. Everything else a host of its version does, it does.
func HasFeature(c Caps, feature string) bool { return slices.Contains(c.Features, feature) }

// Light reports whether the terminal's colour scheme is light.
func Light(c Caps) bool { return c.Scheme == "light" }

// Merge is c with the fields a caps event changed (Event.Changed) in place
// of its own (SPEC §4): those whose keys changed's Raw has. A field the
// event empties ({}, [] or "") became absent (SPEC §9), and Merge drops
// it. Its Raw is c's with those fields replaced, so a relay announces the
// capabilities as they are now.
func Merge(c, changed Caps) Caps {
	out := c
	for _, e := range rawFields(changed.Raw) {
		switch e.key {
		case "v":
			out.V = changed.V
		case "cellcss":
			out.CellCSS = changed.CellCSS
		case "scale":
			out.Scale = changed.Scale
		case "scheme":
			out.Scheme = changed.Scheme
		case "mod":
			out.Mod = changed.Mod
		case "features":
			out.Features = changed.Features
			if emptied(e) {
				out.Features = nil
			}
		case "limits":
			out.Limits = changed.Limits
			if emptied(e) {
				out.Limits = nil
			}
		case "net":
			out.Net = changed.Net
			if emptied(e) {
				out.Net = nil
			}
		case "edit":
			out.Edit = changed.Edit
			if emptied(e) {
				out.Edit = nil
			}
		case "host":
			out.Host = changed.Host
		case "version":
			out.Version = changed.Version
		}
	}
	raw := c.Raw
	if raw == nil {
		raw = encodeBody(&c)
	}
	fields := rawFields(changed.Raw)
	merged := make([]rawField, 0, len(fields))
	for _, e := range rawFields(raw) {
		if !slices.ContainsFunc(fields, func(f rawField) bool { return f.key == e.key }) {
			merged = append(merged, e)
		}
	}
	for _, f := range fields {
		if !emptied(f) {
			merged = append(merged, f)
		}
	}
	b := msgp.AppendMapHeader(nil, uint32(len(merged)))
	for _, e := range merged {
		b = msgp.AppendString(b, e.key)
		b = append(b, e.value...)
	}
	out.Raw = b
	return out
}

// emptied reports whether a field of a caps event is its type's empty
// value, an empty map, array or string: the field became absent (SPEC §9).
func emptied(f rawField) bool {
	switch msgp.NextType(f.value) {
	case msgp.MapType:
		n, _, err := msgp.ReadMapHeaderBytes(f.value)
		return err == nil && n == 0
	case msgp.ArrayType:
		n, _, err := msgp.ReadArrayHeaderBytes(f.value)
		return err == nil && n == 0
	case msgp.StrType:
		s, _, err := msgp.ReadStringBytes(f.value)
		return err == nil && s == ""
	}
	return false
}

// rawField is one field of a msgpack map: its key, and its value as it
// came.
type rawField struct {
	key   string
	value []byte
}

// rawFields are the fields of a msgpack map, in order; none when b is not
// one.
func rawFields(b []byte) []rawField {
	n, b, err := msgp.ReadMapHeaderBytes(b)
	if err != nil {
		return nil
	}
	out := make([]rawField, 0, n)
	for range n {
		var k string
		if k, b, err = msgp.ReadStringBytes(b); err != nil {
			return nil
		}
		rest, err := msgp.Skip(b)
		if err != nil {
			return nil
		}
		out = append(out, rawField{k, b[:len(b)-len(rest)]})
		b = rest
	}
	return out
}
