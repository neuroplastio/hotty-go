// Package hottytea is hotty for a full-screen Bubble Tea program: it finds
// out whether the terminal is a hotty host, keeps the program's surfaces
// on screen as its frame changes, and turns what the host sends into
// messages.
//
// A Session is the program's side. Its life in a program:
//
//   - Before the program runs, its output goes through the Session (Watch,
//     or WatchFile for a terminal), and Attach gives it the program.
//   - Init returns s.Detect().
//   - Update hands every message to s.Update first. What is hotty's comes
//     back as ReadyMsg once the Session knows the terminal (Mode Native or
//     Text), EventMsg for what the user did in a surface, ErrorMsg for a
//     command the host refused, AckMsg for the ok of a command the program
//     numbered, and RelayoutMsg when the surfaces must be placed again
//     (with Lost when the host lost documents, so that the program sends
//     their resources again).
//     Anything else comes back as it was, and nil when it was the
//     Session's alone.
//   - When the program draws its frame (in Update, since View cannot
//     return commands), it says which surfaces it wants where (Layout),
//     and returns Flush with its commands. The Session sends only what
//     changed: a document once, a placement when a surface moves, a hide
//     or a delete when it goes. View then returns the cells, with room
//     left where the surfaces go.
//   - Deltas go out with Send, and leave with the next Flush, as one
//     tea.Raw, so that hotty commands stay in order with Bubble Tea's
//     frames.
//
// Bubble Tea's renderer erases the screen and scrolls regions on its own,
// and a host may drop or move placements with them. The Session reads the
// output on its way out and places its surfaces again itself, in the same
// frame, before the frame's end, so that a host which draws a frame whole
// never shows them moved. Only when it cannot (RelayoutMsg) does it ask for
// a new layout. It sends a document again when a placement reports it
// gone, and keeps the number of surfaces within the host's limit. So a
// program never returns an empty View under its surfaces (Layout).
//
// In a terminal that is not a host, Mode is Text and the Session sends
// nothing: the program draws everything in cells. A Session with Late
// asks for a late answer, and moves to Native if one comes. A Session with
// Known does not ask: the program knows what the terminal is.
package hottytea

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"neuroplast.io/hotty-go"
)

// Counts are what Layout has sent so far: documents, placements, hides and
// deletes, the relayouts after the renderer erased or scrolled the screen
// under surfaces the Session could not place again by itself, and the
// repairs: frames the Session placed the surfaces again in, inside the
// frame (Relayouts does not count those). A program that measures its own
// hotty traffic reads them; Repairs is as of the last Update or Layout.
type Counts struct{ Docs, Places, Hides, Deletes, Relayouts, Repairs int }

// Mode is what the terminal turned out to be.
type Mode int

// The modes.
const (
	Detecting Mode = iota // not known yet: Layout and Send do nothing
	Native                // a hotty host: surfaces
	Text                  // not a host: everything is drawn in cells
)

// String is the mode's name: "detecting", "native" or "text".
func (m Mode) String() string {
	switch m {
	case Detecting:
		return "detecting"
	case Native:
		return "native"
	case Text:
		return "text"
	}
	return "Mode(" + strconv.Itoa(int(m)) + ")"
}

// ReadyMsg reports the outcome of detection, once; with Late, a second
// time if a late answer moves the Session from Text to Native.
type ReadyMsg struct {
	Mode Mode
	// Caps is what the host said about itself, when Mode is Native.
	Caps hotty.Caps
}

// EventMsg is something the user did in a surface (SPEC §9).
type EventMsg struct{ hotty.Event }

// ErrorMsg is an error the host replied to a command that the Session did
// not handle itself (it handles EQUOTA and ENOENT for its own documents
// and placements).
type ErrorMsg struct{ hotty.Reply }

// AckMsg is the host's ok for a command the program numbered (hotty.N):
// the host has carried it out. Its error comes as ErrorMsg, with the same
// N. A reply reaches the program the way the user's keys do, in order
// (SPEC §3.6), so every key typed before the host carried the command out
// has reached the program before its AckMsg: after a numbered hotty.Focus,
// the keys before the AckMsg were typed while the program had the
// keyboard, and the ones after it go to the surface.
type AckMsg struct{ hotty.Reply }

// RelayoutMsg asks the program to lay its surfaces out again: the screen
// was erased or scrolled under them and the Session could not place them
// again in the frame itself (the writer does, when it can, and no message
// comes), or a document went missing. Draw a frame; its Layout puts the
// surfaces back.
type RelayoutMsg struct {
	// Lost: the host lost a document, which Layout sends again, and it may
	// have lost the resources (hotty.Res) the document refers to as well,
	// since a full reset ends the session that stored them (SPEC §2,
	// §7.1). Send them again before Layout, so that they reach the host
	// ahead of the document; sending one again replaces it. A host loses
	// its documents together (a full reset, a restart behind a relay), so
	// Layout sends every one again, and one loss is reported once however
	// many it took: an ENOENT for a placement sent before the documents
	// went again is the same loss's, and gives nothing.
	Lost bool
}

// PongMsg answers a Ping: the terminal has taken everything written before
// it. Took runs from writing the ping to the answer.
type PongMsg struct{ Took time.Duration }

// Known is what a terminal is known to be without asking it (Session's
// Known), such as a terminal emulated in a page that always has the hotty
// addon.
type Known struct {
	Native bool
	// Caps is what the host would have said about itself, when Native.
	Caps hotty.Caps
}

type (
	detectTickMsg struct{ at time.Time }
	knownDueMsg   struct{}
	erasedMsg     struct{}
	pingDueMsg    struct{ seq int }
)

// Rect is a rectangle of cells, from the screen's top-left corner (0, 0).
type Rect struct{ X, Y, W, H int }

// Intersect is the part of r inside o; W or H is 0 or less if none is.
func (r Rect) Intersect(o Rect) Rect {
	x0, y0 := max(r.X, o.X), max(r.Y, o.Y)
	x1, y1 := min(r.X+r.W, o.X+o.W), min(r.Y+r.H, o.Y+o.H)
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// Surface is one surface the program wants on screen.
type Surface struct {
	// Name is the surface's name: unique, and valid (hotty.ValidName).
	Name string
	// Rect is the whole surface, in screen cells. With Clip it may reach
	// past the screen's edges.
	Rect Rect
	// Clip, if set, is the part of the screen the surface shows in, such as
	// a scrolling region: the Session places the window of it that is
	// inside (SPEC §5.2). A surface with nothing inside is as good as not
	// wanted.
	Clip *Rect
	// Keep: when the program stops wanting the surface, hide it instead of
	// deleting it, so it shows again without its document being sent
	// (SPEC §5.4). For surfaces that come back and are worth their memory.
	Keep bool
	// Z puts the surface above (greater) or below the surfaces it overlaps
	// (SPEC §5.2). Surfaces at the same Z stack in the order they were
	// first sent, the later above.
	Z int
	// Press, Fit and Hover are what the program wants of the surface now;
	// they belong to the surface on the host (SPEC §5.2), so the Session
	// sends each only when it differs from what the surface last had: on
	// when it turns on, off when it turns off, nothing when it is as it
	// was. A surface the host lost, or the Session deleted, starts again
	// from none.
	//
	// Press asks for an EventMsg of kind press wherever the user presses
	// in the surface, on text and empty space too: for a program that moves
	// its selection to the card pressed.
	Press bool
	// Fit asks for an EventMsg of kind fit whenever the rows the document
	// needs at Rect's width change: for a program that sizes the surface
	// by its content, and lays out again when a late image makes it
	// taller (SPEC §5.2).
	Fit bool
	// Hover asks for an EventMsg of kind hover each time the element with
	// an id under the pointer changes, and when the pointer leaves the
	// surface: for a hint of the program's own, or to clear what it lit
	// outside the surface (SPEC §9.4).
	Hover bool
	// Pace asks the host to pace the surface's frequent events by the
	// program's answers (SPEC §9.10): while the program has not read the
	// last of them, the host holds the next drags, moves, wheels, gestures
	// and hovers, and merges them, so the program never reads a backlog.
	// The Session answers for the program: each command it writes carries
	// what the program has read, and after a read that sent the surface
	// nothing it sends hotty.Ready. A drag merged this way says where the
	// pointer is now; one of an element with path in its data-on keeps
	// every point in Drag.Points (SPEC §9.1).
	Pace bool
	// Scroll asks the host to scroll the document itself along these axes
	// (hotty.ScrollVertical, hotty.ScrollHorizontal; SPEC §5.3): the
	// wheel, a touchpad, touch and the scrolling keys move it, and the
	// program hears nothing of it. Rect is the box it scrolls in. It goes
	// out with the document, so a change sends the document again, which
	// starts at the top.
	Scroll hotty.Axes
	// Doc returns the document, and must not be nil. It is called only
	// when the document must be sent: the first time, and again after the
	// surface was deleted or the host lost it.
	Doc func() string
}

// placement is what the Session last sent for a surface on screen.
type placement struct {
	at         Rect // the window's cells
	cols, rows int  // the whole surface
	win        hotty.Window
	z          int
	press, fit bool
	hover      bool
	pace       bool
}

// flags are a surface's p, f, v and pace as the host has them (SPEC §5.2).
type flags struct{ press, fit, hover, pace bool }

// changed is the Flag that takes a surface's p, f or v from was to now:
// absent when it is as it was.
func changed(was, now bool) hotty.Flag {
	switch {
	case was == now:
		return 0
	case now:
		return hotty.On
	}
	return hotty.Off
}

// DefaultLimit is how many surfaces a Session keeps at most, shown and
// hidden, unless its Limit or the terminal says fewer: a hidden surface
// keeps its memory in the terminal (a document, and pixels in a terminal
// that draws them itself).
const DefaultLimit = 48

const (
	// markBase numbers a loss's marks (Session.marking) above any number a
	// program picks for its own commands. It fits a 32-bit int, as TinyGo's
	// wasm has.
	markBase = 1 << 30
	// markTimeout is how long a mark's answer may take: past it, the
	// answer is taken as lost with the host that would have sent it, and
	// an ENOENT is a loss again.
	markTimeout = 3 * time.Second
)

// Session is a Bubble Tea program's side of hotty (SPEC §2: a program's
// connection to a host). Its methods are for the program's Update, which
// Bubble Tea runs on one goroutine; the output it watches, and the
// commands Flush returns, run on others.
type Session struct {
	// Mode is what detection found.
	Mode Mode
	// Caps is what the host said about itself, when Mode is Native, kept
	// current by the caps events it has sent since (hotty.Merge); the events
	// still come back as EventMsg.
	Caps hotty.Caps
	// Pointer is the kind of pointer the user last pointed with, from the
	// pointer events (SPEC §9; SDK.md §4.8): hotty.PointerMouse until the
	// first, and for a kind this package does not know. A program in the
	// cells draws its hints by it. The events still come back as EventMsg.
	Pointer string
	// Late makes Detect ask for a late answer (hotty.Late, SPEC §4), for a
	// program that draws either rendition whenever Mode says: one that may
	// run in a multiplexer's pane before a terminal is attached to it. If
	// the answer comes while Mode is Text, Mode becomes Native, Update
	// answers ReadyMsg again, then RelayoutMsg. Until it comes, Close
	// withdraws the query (hotty.WithdrawLate), so that no answer reaches
	// whatever reads the terminal after the program.
	Late bool
	// Known, if set, is what the terminal is known to be: Detect does not
	// ask whether it is a host. It asks only for the terminal's DA1 answer,
	// and answers ReadyMsg with Known when it comes, so that Bubble Tea has
	// the answers to what it asked at start before the program's first
	// frame (whether the terminal holds a frame until it is whole, mode
	// 2026): that frame comes whole, surfaces and cells together. A
	// terminal that does not answer within 1.5 s is taken as Known all the
	// same. Late does nothing with Known.
	Known *Known
	// Limit is the most surfaces to keep, shown and hidden; 0 is
	// DefaultLimit. To stay within it, Layout deletes the hidden surfaces
	// seen longest ago. The terminal's own limit (Caps.Limits["surfaces"],
	// SPEC §13), and one an EQUOTA taught, lower it further, and those
	// are hard: a surface beyond them is not sent until there is room.
	Limit int

	// Sent counts the bytes of hotty commands Flush has written.
	Sent int
	// Count counts what Layout has sent.
	Count Counts

	dec     hotty.Decoder
	placed  map[string]placement  // on screen
	flags   map[string]flags      // the host's p, f and v for each surface sent
	hasDoc  map[string]bool       // sent: on screen or hidden
	scroll  map[string]hotty.Axes // the axes each document went out with
	keep    map[string]bool
	seen    map[string]int  // the last layout that wanted a surface
	refused map[string]bool // documents refused with EQUOTA, whose placement will fail too
	// marking is a loss reported (RelayoutMsg's Lost) whose late answers
	// may still come. The first document Layout sends again after it is
	// numbered, markN (0 until it goes), on markDoc at markAt: the host
	// answers in order, so an ENOENT read before that document's answer
	// is for a placement sent before it (SDK.md §4.3).
	marking bool
	markN   int
	markDoc string
	markAt  time.Time
	marks   int
	// det decides what the terminal is, from Detect on; da1 counts the
	// DA1 answers the Session's pings are owed.
	det       hotty.Detector
	detecting bool
	fencing   bool // Known: waiting for the DA1 that answers it
	da1       int
	layouts   int // Layout calls
	learned   int // a limit an EQUOTA taught
	closed    bool
	watch     watcher
	pinging   bool
	pingSeq   int

	// The commands Send queued, which Flush's command takes when it runs,
	// on a goroutine of Bubble Tea's; queued counts the bytes since the
	// last Flush.
	// acks counts the events Update hands the program, and stamps what
	// take writes (SDK.md §4.9).
	acks hotty.Acks

	outMu  sync.Mutex
	out    []string
	queued int
	unsent map[string]bool // documents queued, not yet taken by a Flush
}

// New returns a Session that has not detected the terminal yet.
func New() *Session {
	return &Session{Pointer: hotty.PointerMouse, placed: map[string]placement{}, flags: map[string]flags{}, hasDoc: map[string]bool{}, keep: map[string]bool{},
		seen: map[string]int{}, refused: map[string]bool{}, scroll: map[string]hotty.Axes{}, unsent: map[string]bool{}}
}

// Detect asks the terminal whether it is a host (SPEC §4): return it from
// Init. Update answers ReadyMsg once it knows: when the host replies, when
// the terminal answers the fence without a reply, or after 1.5 s of
// silence. With Known, it asks nothing but the fence (DA1), and answers
// Known when the fence is answered.
func (h *Session) Detect() tea.Cmd {
	if h.Known != nil {
		h.fencing = true
		return tea.Batch(tea.Raw("\x1b[c"), tea.Tick(hotty.DetectTimeout, func(time.Time) tea.Msg { return knownDueMsg{} }))
	}
	h.detecting = true
	h.det.Late = h.Late
	return tea.Batch(tea.Raw(h.det.Start(time.Now())), h.detectTick())
}

// detectTick calls the Detector's Tick at its deadline.
func (h *Session) detectTick() tea.Cmd {
	if h.det.Done {
		return nil
	}
	return tea.Tick(time.Until(h.det.Deadline), func(t time.Time) tea.Msg { return detectTickMsg{t} })
}

// detected reports what the Detector decided, once, as ReadyMsg, and keeps
// its Tick on time when its deadline moved from was. A late answer (Late)
// is a second ReadyMsg, and a RelayoutMsg after it.
func (h *Session) detected(was time.Time) (tea.Msg, tea.Cmd) {
	var msg tea.Msg
	if h.det.Decided && h.Mode == Detecting {
		h.Mode = Text
		if h.det.State == hotty.Native {
			h.Mode, h.Caps = Native, h.det.Caps
			h.answered()
		}
		msg = ReadyMsg{Mode: h.Mode, Caps: h.Caps}
	} else if h.Mode == Text && h.det.State == hotty.Native && !h.closed {
		h.Mode, h.Caps = Native, h.det.Caps
		h.answered()
		return ReadyMsg{Mode: h.Mode, Caps: h.Caps}, func() tea.Msg { return RelayoutMsg{} }
	}
	var cmd tea.Cmd
	if !h.det.Deadline.Equal(was) {
		cmd = h.detectTick()
	}
	return msg, cmd
}

// answered starts the terminal stream's count at a reply to the query
// (SPEC §9.10), in the session's version.
func (h *Session) answered() {
	h.acks.SetVersion(h.Caps.V)
	h.acks.ResetStream()
}

// known answers Known as detection would have answered, once: the fence's
// DA1 has come, or its time is up and the DA1 that comes later is the
// Session's.
func (h *Session) known(answered bool) tea.Msg {
	if !h.fencing {
		return nil
	}
	h.fencing = false
	if !answered {
		h.da1++
	}
	h.Mode = Text
	if h.Known.Native {
		h.Mode, h.Caps = Native, h.Known.Caps
		h.answered()
	}
	return ReadyMsg{Mode: h.Mode, Caps: h.Caps}
}

// Update takes the program's messages first. What is hotty's comes back as
// ReadyMsg, EventMsg, ErrorMsg, AckMsg, RelayoutMsg or PongMsg; other
// messages come back as they are. A nil message was the Session's alone.
func (h *Session) Update(msg tea.Msg) (tea.Msg, tea.Cmd) {
	h.Count.Repairs = h.watch.repaired()
	switch m := msg.(type) {
	case uv.UnknownOscEvent:
		hm, res := h.dec.Feed(string(m))
		switch res {
		case hotty.NotHotty:
			return msg, nil
		case hotty.Partial, hotty.Invalid:
			return nil, nil
		}
		if r, ok := hotty.ReplyOf(hm); ok {
			return h.reply(r)
		}
		if ev, ok := hotty.EventOf(hm); ok {
			h.acks.Read(ev) // read once handed to the program
			if ev.Kind == hotty.EventCaps && ev.Changed != nil && h.Mode == Native {
				h.Caps = hotty.Merge(h.Caps, *ev.Changed) // kept current (SPEC §4)
			}
			if ev.Kind == hotty.EventPointer {
				h.Pointer = hotty.PointerKind(ev.Pointer)
			}
			return EventMsg{ev}, nil
		}
		return nil, nil

	case uv.PrimaryDeviceAttributesEvent:
		// Until detection is done, every DA1 is its own: the query's fence,
		// or an earlier question's (SDK.md §3.8).
		if h.fencing {
			return h.known(true), nil
		}
		if was := h.det.Deadline; h.detecting && h.det.DA1(time.Now()) {
			return h.detected(was)
		}
		if h.da1 == 0 {
			return msg, nil // the program's own request
		}
		h.da1--
		if h.pinging {
			h.pinging = false
			h.watch.mu.Lock()
			took := time.Since(h.watch.pingAt)
			h.watch.mu.Unlock()
			return PongMsg{Took: took}, nil
		}
		return nil, nil

	case pingDueMsg:
		// No frame came to carry the ping (the screen did not change):
		// write it on its own. A timer for an earlier ping does nothing.
		h.watch.mu.Lock()
		defer h.watch.mu.Unlock()
		if m.seq != h.pingSeq || h.watch.ping == nil {
			return nil, nil
		}
		if !h.watch.sendPing() {
			// Nothing has been written yet to write it with.
			ping := string(h.watch.ping)
			h.watch.ping = nil
			h.watch.pingAt = time.Now()
			return nil, tea.Raw(ping)
		}
		return nil, nil

	case knownDueMsg:
		return h.known(false), nil

	case detectTickMsg:
		was := h.det.Deadline
		h.det.Tick(m.at)
		return h.detected(was)

	case tea.WindowSizeMsg:
		h.watch.resized(m.Height)
		return msg, nil

	case erasedMsg:
		h.watch.handled()
		if h.Mode != Native || len(h.placed) == 0 {
			return nil, nil
		}
		h.placed = map[string]placement{}
		h.snapshot()
		h.Count.Relayouts++
		return RelayoutMsg{}, nil
	}
	return msg, nil
}

func (h *Session) reply(r hotty.Reply) (tea.Msg, tea.Cmd) {
	if was := h.det.Deadline; h.detecting && h.det.Reply(r, time.Now()) {
		return h.detected(was) // nothing for a late answer, unless Late
	}
	if r.N >= markBase && r.Re == "doc" {
		if h.marking && r.N == h.markN && r.Surface == h.markDoc {
			h.marking = false // the loss's late answers have all come
		}
		if r.OK || r.Code == hotty.ENOTERM {
			// A mark is the Session's, even one answered late, or kept
			// unchecked for a terminal not yet attached (SPEC §3.6).
			return nil, nil
		}
	}
	switch {
	case r.OK && r.N != 0 && r.Re != "q":
		return AckMsg{r}, nil // a command the program numbered; queries are the Session's
	case r.OK:
		return nil, nil
	case r.Re == "doc" && r.Code == hotty.EQUOTA && h.hasDoc[r.Surface]:
		// Over the terminal's limit: it holds fewer surfaces than the
		// Session has sent. Keep below that from now on, and lay out
		// again. The placement sent with the document fails too.
		if n := max(1, len(h.hasDoc)-1); h.learned == 0 || n < h.learned {
			h.learned = n
		}
		delete(h.hasDoc, r.Surface)
		delete(h.placed, r.Surface)
		delete(h.flags, r.Surface)
		h.snapshot()
		h.refused[r.Surface] = true
		return RelayoutMsg{}, nil
	case r.Re == "place" && r.Code == hotty.ENOENT && h.refused[r.Surface]:
		delete(h.refused, r.Surface)
		return nil, nil
	case r.Re == "place" && r.Code == hotty.ENOENT && h.marking && (h.markN == 0 || time.Since(h.markAt) < markTimeout):
		// For a placement sent before the documents went again: this
		// loss's, and its document goes with the rest.
		return nil, nil
	case r.Re == "place" && r.Code == hotty.ENOENT && h.hasDoc[r.Surface]:
		// The host dropped the document with its placement, and with it the
		// others: send them all again, and have the program send the
		// resources again.
		h.marking, h.markN = true, 0
		clear(h.hasDoc)
		clear(h.placed)
		clear(h.flags)
		h.snapshot()
		return RelayoutMsg{Lost: true}, nil
	}
	return ErrorMsg{r}, nil
}

// Ping asks the terminal to answer (DA1) right after the next frame: its
// answer, a PongMsg, says it has taken that frame and everything before
// it, so a program can measure what a frame costs the terminal. One at a
// time. Without a frame within 100 ms the ping goes on its own.
func (h *Session) Ping() tea.Cmd {
	h.watch.mu.Lock()
	h.watch.ping = []byte("\x1b[c")
	h.watch.mu.Unlock()
	if !h.pinging {
		h.da1++
	}
	h.pinging = true
	h.pingSeq++
	seq := h.pingSeq
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return pingDueMsg{seq} })
}

// Layout makes the surfaces on screen match want: a new surface gets its
// document and a placement, a moved or scrolled one is placed again (only
// the window inside its Clip), and one no longer wanted is hidden if it is
// kept, or else deleted. What it sends leaves with the next Flush. It does
// nothing until Mode is Native, and after Close.
//
// The View under the surfaces must not be empty, even where they cover the
// whole screen: a single space will do. Bubble Tea erases the screen for
// an empty view on every render, a host drops the placements an erase
// covers, and putting them back renders again, so the surfaces
// never stay up.
func (h *Session) Layout(want []Surface) {
	if h.Mode != Native || h.closed {
		return
	}
	h.Count.Repairs = h.watch.repaired()
	h.layouts++
	type shown struct {
		s  Surface
		at Rect
	}
	var on []shown
	wanted := make(map[string]bool, len(want))
	for _, s := range want {
		at := s.Rect
		if s.Clip != nil {
			at = at.Intersect(*s.Clip)
		}
		if at.W <= 0 || at.H <= 0 {
			continue // nothing in view
		}
		wanted[s.Name] = true
		h.keep[s.Name] = s.Keep
		h.seen[s.Name] = h.layouts
		on = append(on, shown{s, at})
	}
	for _, o := range on {
		s, at := o.s, o.at
		if fresh := !h.hasDoc[s.Name]; fresh || h.scroll[s.Name] != s.Scroll {
			if fresh && !h.makeRoom(wanted) {
				continue // the terminal holds no more: not until one goes
			}
			opts := []hotty.DocOption{hotty.Scroll(s.Scroll)}
			if h.marking && h.markN == 0 {
				h.marks++
				h.markN, h.markDoc, h.markAt = markBase+h.marks, s.Name, time.Now()
				opts = append(opts, hotty.N(h.markN))
			}
			if fresh {
				// The host counts a surface it creates from 0 (SPEC §9.10).
				h.acks.Reset(s.Name)
			}
			h.Send(hotty.Doc(s.Name, s.Doc(), opts...))
			h.outMu.Lock()
			h.unsent[s.Name] = true
			h.outMu.Unlock()
			h.Count.Docs++
			h.hasDoc[s.Name] = true
			h.scroll[s.Name] = s.Scroll
			delete(h.refused, s.Name)
			// A replaced document keeps its placement (SPEC §5.1): only a
			// new one is placed again.
			if fresh {
				delete(h.placed, s.Name)
			}
		}
		p := placement{at: at, cols: s.Rect.W, rows: s.Rect.H,
			win: hotty.Window{X: at.X - s.Rect.X, Y: at.Y - s.Rect.Y, W: at.W, H: at.H}, z: s.Z, press: s.Press, fit: s.Fit, hover: s.Hover, pace: s.Pace}
		if old, ok := h.placed[s.Name]; !ok || old != p {
			have, now := h.flags[s.Name], flags{p.press, p.fit, p.hover, p.pace}
			h.Send(hotty.PlaceAt(s.Name, at.X, at.Y, hotty.Placement{Cols: p.cols, Rows: p.rows, Window: p.win, Z: p.z,
				Press: changed(have.press, now.press), Fit: changed(have.fit, now.fit), Hover: changed(have.hover, now.hover),
				Pace: changed(have.pace, now.pace)}))
			h.Count.Places++
			h.placed[s.Name] = p
			h.flags[s.Name] = now
		}
	}
	for _, name := range h.names() {
		switch {
		case wanted[name]:
		case h.keep[name]:
			if _, on := h.placed[name]; on {
				h.Send(hotty.Hide(name))
				h.Count.Hides++
				delete(h.placed, name)
			}
		default:
			h.Delete(name)
		}
	}
	h.snapshot()
}

// snapshot gives the watcher what it needs to place the surfaces on screen
// again inside a frame that scrolled them: for each, the command that
// places it as it is (the p, f and v flags absent, since they belong to the
// surface on the host and have not changed) and the rows it covers, in
// names order. Call it wherever placed changes.
func (h *Session) snapshot() {
	h.outMu.Lock()
	unsent := maps.Clone(h.unsent)
	h.outMu.Unlock()
	var snap []snapEntry
	for _, name := range h.names() {
		p, ok := h.placed[name]
		if !ok {
			continue
		}
		snap = append(snap, snapEntry{
			cmd:  hotty.PlaceAt(name, p.at.X, p.at.Y, hotty.Placement{Cols: p.cols, Rows: p.rows, Window: p.win, Z: p.z}),
			y0:   p.at.Y,
			y1:   p.at.Y + p.at.H - 1,
			skip: unsent[name],
		})
	}
	h.watch.setSnap(snap)
}

// names are the surfaces sent, shown or hidden, in order, so that what
// Layout sends is the same every run.
func (h *Session) names() []string {
	out := make([]string, 0, len(h.hasDoc))
	for name := range h.hasDoc {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// limit is the most surfaces to have at once, and whether it is the
// terminal's: Limit or DefaultLimit, lowered by the terminal's limit
// (SPEC §13) and one learned from an EQUOTA.
func (h *Session) limit() (n int, hard bool) {
	n = DefaultLimit
	if h.Limit > 0 {
		n = h.Limit
	}
	if l := h.Caps.Limits["surfaces"]; l > 0 && l <= n {
		n, hard = l, true
	}
	if h.learned > 0 && h.learned <= n {
		n, hard = h.learned, true
	}
	return n, hard
}

// makeRoom deletes surfaces the program no longer wants, the ones seen
// longest ago first, until one more fits the limit: hidden ones, and ones
// leaving the screen in this layout. Hidden surfaces count toward a
// terminal's limits; a surface wanted now is never taken. It reports
// whether one more may be sent: only the terminal's own limit refuses one.
func (h *Session) makeRoom(wanted map[string]bool) bool {
	n, hard := h.limit()
	for len(h.hasDoc) >= n {
		oldest, at := "", h.layouts+1
		for _, name := range h.names() {
			if wanted[name] {
				continue
			}
			if s := h.seen[name]; s < at {
				oldest, at = name, s
			}
		}
		if oldest == "" {
			return !hard // everything is on screen
		}
		h.Delete(oldest)
	}
	return true
}

// Delete deletes a surface, kept or not: one that will not come back. It
// leaves with the next Flush.
func (h *Session) Delete(name string) {
	if h.hasDoc[name] {
		h.Send(hotty.Del(name))
		h.Count.Deletes++
	}
	delete(h.hasDoc, name)
	delete(h.placed, name)
	delete(h.flags, name)
	delete(h.keep, name)
	delete(h.seen, name)
	delete(h.scroll, name)
	h.outMu.Lock()
	delete(h.unsent, name)
	h.outMu.Unlock()
	h.snapshot()
}

// Close ends the Session, on the program's way out: it deletes every
// surface the Session sent, and none of anyone else's, and returns the
// command that writes the deletes. Return it with tea.Quit:
//
//	return m, tea.Sequence(m.s.Close(), tea.Quit)
//
// After it, Layout and Send do nothing, so that a frame drawn before the
// program quits does not send a document again. A host deletes the
// surfaces placed on the alternate screen when the program leaves it, but
// it may not (SPEC §5.4 says SHOULD). With Late, a query whose late answer
// has not come is withdrawn (hotty.WithdrawLate), whatever the Mode.
func (h *Session) Close() tea.Cmd {
	for _, name := range h.names() {
		h.Delete(name)
	}
	if h.Late && h.detecting && h.Mode != Native && !h.closed {
		w := hotty.WithdrawLate()
		h.outMu.Lock()
		h.out = append(h.out, w)
		h.queued += len(w)
		h.outMu.Unlock()
	}
	h.closed = true
	return h.Flush()
}

// DetachAll detaches every surface the Session has sent (SPEC §5.5): for a
// program that leaves its surfaces on the screen when it quits, rather
// than Close. They stay as they are, and stop reporting to whatever reads
// the terminal after the program, a shell for instance. It leaves with the
// next Flush:
//
//	m.s.DetachAll()
//	return m, tea.Sequence(m.s.Flush(), tea.Quit)
func (h *Session) DetachAll() {
	h.watch.setSnap(nil) // detached, they are not the Session's to place
	for _, name := range h.names() {
		h.Send(hotty.Detach(name))
	}
}

// Has reports whether the host has a surface's document, on screen or
// hidden, so that deltas to it make sense: a hidden surface takes them,
// and shows them when it is placed again.
func (h *Session) Has(name string) bool { return h.hasDoc[name] }

// Placed reports whether a surface is on screen: placed by the last
// Layout, and not hidden since.
func (h *Session) Placed(name string) bool {
	_, ok := h.placed[name]
	return ok
}

// Send queues commands (deltas, focus) for the next Flush. It does
// nothing when the terminal is not a host, or after Close.
func (h *Session) Send(cmds ...string) {
	if h.Mode != Native || h.closed {
		return
	}
	h.outMu.Lock()
	defer h.outMu.Unlock()
	for _, c := range cmds {
		h.out = append(h.out, c)
		h.queued += len(c)
	}
}

// Flush returns the command that writes what is queued, as one tea.Raw, or
// nil when nothing was queued since the last Flush and no paced surface
// is owed an answer: return it from Update. What it writes answers what
// the program has read (SPEC §9.10): each command carries the count, and
// a paced surface, or the terminal's stream paced by an Edit, that is sent
// nothing else gets hotty.Ready.
//
// Bubble Tea runs each command on a goroutine of its own, so two updates'
// commands may run in either order. The command therefore takes the queue
// when it runs, not when it is made: whichever runs first writes
// everything queued so far, in order, and a later one what is left, if
// anything.
func (h *Session) Flush() tea.Cmd {
	h.outMu.Lock()
	defer h.outMu.Unlock()
	if h.queued == 0 {
		if h.Mode != Native || h.closed || !h.acks.Owed() {
			return nil
		}
		return h.take
	}
	h.Sent += h.queued
	h.queued = 0
	return h.take
}

// take is Flush's command.
func (h *Session) take() tea.Msg {
	h.outMu.Lock()
	defer h.outMu.Unlock()
	// What Update has read by the time this runs, a whole read's events
	// handled, is what it answers.
	s := h.acks.Stamp(strings.Join(h.out, "")) + h.acks.Ready()
	if s == "" {
		return nil
	}
	h.out = h.out[:0]
	clear(h.unsent)
	h.watch.sent()
	return tea.RawMsg{Msg: s}
}
