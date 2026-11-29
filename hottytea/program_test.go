package hottytea_test

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"neuroplast.io/hotty-go"
	"neuroplast.io/hotty-go/hottytea"
	"neuroplast.io/hotty-go/hottytest"
)

// cardApp is a small full-screen program: a header in cells, and a card
// with a button below it, as a surface on a host and as cells elsewhere.
type cardApp struct {
	s      *hottytea.Session
	y      int // the card's row
	status string
	clears int            // times the screen was cleared, shown in the header
	seen   chan<- tea.Msg // what the Session told it, for the test
	frame  string
}

const cardName = "app-card"

// clearedMsg follows a clear of the screen, once Bubble Tea has taken it.
type clearedMsg struct{}

// cardStyle is the card's stylesheet, a resource sent once (SPEC §7.1).
var cardStyle = hotty.Res("app-css", "text/css", []byte("p { color: teal }"))

func (m *cardApp) Init() tea.Cmd { return m.s.Detect() }

func (m *cardApp) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	msg, cmd := m.s.Update(msg)
	switch msg := msg.(type) {
	case hottytea.ReadyMsg:
		m.tell(msg)
		m.s.Send(cardStyle) // nothing unless the terminal is a host
	case hottytea.RelayoutMsg:
		m.tell(msg)
		if msg.Lost {
			m.s.Send(cardStyle) // ahead of the card, which goes with the frame
		}
	case hottytea.ErrorMsg:
		m.tell(msg)
	case clearedMsg:
		m.clears++
	case hottytea.EventMsg:
		m.tell(msg)
		if msg.Kind == hotty.EventClick && msg.Target == "go" {
			m.status = "clicked"
			m.s.Send(hotty.SetText(cardName, "status", m.status))
		}
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q":
			return m, tea.Sequence(m.s.Close(), tea.Quit)
		case "c":
			// Bubble Tea redraws a cleared screen with the next frame
			// that differs: the frame changes once the clear is taken,
			// or one drawn before it leaves the clear waiting.
			return m, tea.Batch(cmd, tea.Sequence(tea.ClearScreen, func() tea.Msg { return clearedMsg{} }))
		case "d":
			// Behind the Session's back, the surface goes; then it moves,
			// and its placement finds it gone.
			m.s.Send(hotty.Del(cardName))
			m.y++
		}
	}
	return m, tea.Batch(cmd, m.draw())
}

func (m *cardApp) tell(msg tea.Msg) {
	select {
	case m.seen <- msg:
	default:
	}
}

// draw lays the frame out: the cells for View, and the surfaces in them.
func (m *cardApp) draw() tea.Cmd {
	lines := []string{"cards" + strings.Repeat("*", m.clears)}
	if m.s.Mode == hottytea.Native {
		m.s.Layout([]hottytea.Surface{{Name: cardName, Rect: hottytea.Rect{X: 2, Y: m.y, W: 20, H: 3}, Press: true,
			Doc: func() string {
				return `<link rel="stylesheet" href="cid:app-css"><p id="status">` + m.status + `</p><button id="go">Go</button><p id="ctx" data-on="contextmenu">menu</p>`
			}}})
	} else {
		lines = append(lines, "  ["+m.status+"] (g)o")
	}
	m.frame = strings.Join(lines, "\n")
	return m.s.Flush()
}

func (m *cardApp) View() tea.View {
	v := tea.NewView(m.frame)
	v.AltScreen = true
	return v
}

// run starts the app on a terminal, and returns what its Session told it
// and a function that waits for it to end. setup, if any, sets the
// Session up before it runs.
func run(t *testing.T, h *hottytest.Host, setup ...func(*hottytea.Session)) (seen <-chan tea.Msg, wait func()) {
	t.Helper()
	ch := make(chan tea.Msg, 64)
	app := &cardApp{s: hottytea.New(), y: 1, status: "ready", seen: ch}
	for _, f := range setup {
		f(app.s)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	p := tea.NewProgram(app, tea.WithContext(ctx), tea.WithInput(h), tea.WithOutput(app.s.Watch(h)),
		tea.WithoutSignalHandler(), tea.WithWindowSize(40, 10), tea.WithEnvironment([]string{"TERM=xterm-256color"}))
	app.s.Attach(p.Send)
	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
	return ch, func() {
		defer cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("the program: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the program did not end")
		}
	}
}

// next waits for the Session's next message of type M.
func next[M tea.Msg](t *testing.T, seen <-chan tea.Msg) M {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-seen:
			if m, ok := msg.(M); ok {
				return m
			}
		case <-deadline:
			var zero M
			t.Fatalf("no %T", zero)
			return zero
		}
	}
}

// eventually polls cond until it holds, or fails.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// command is the last hotty command the program sent with these keys.
// The test reads the host's copies of the commands while the program runs:
// a surface's own state is the host's to change then.
func command(h *hottytest.Host, keys ...string) (hotty.Message, bool) {
	cmds := h.Commands()
	for i := len(cmds) - 1; i >= 0; i-- {
		m := cmds[i]
		match := true
		for j := 0; j+1 < len(keys); j += 2 {
			if hotty.Get(m.Control, keys[j]) != keys[j+1] {
				match = false
				break
			}
		}
		if match {
			return m, true
		}
	}
	return hotty.Message{}, false
}

// first is the first command with the keys.
func first(h *hottytest.Host, keys ...string) hotty.Message {
	for _, m := range h.Commands() {
		match := true
		for j := 0; j+1 < len(keys); j += 2 {
			if hotty.Get(m.Control, keys[j]) != keys[j+1] {
				match = false
				break
			}
		}
		if match {
			return m
		}
	}
	return hotty.Message{}
}

func count(h *hottytest.Host, keys ...string) int {
	n := 0
	for _, m := range h.Commands() {
		match := true
		for j := 0; j+1 < len(keys); j += 2 {
			match = match && hotty.Get(m.Control, keys[j]) == keys[j+1]
		}
		if match {
			n++
		}
	}
	return n
}

func drain(seen <-chan tea.Msg) {
	for {
		select {
		case <-seen:
		default:
			return
		}
	}
}

func TestAProgramOnAHost(t *testing.T) {
	h := hottytest.New(t)
	seen, wait := run(t, h)
	if r := next[hottytea.ReadyMsg](t, seen); r.Mode != hottytea.Native || r.Caps.Host != "hottytest" {
		t.Fatalf("ready: %+v", r)
	}
	eventually(t, "the card is placed", func() bool { _, ok := command(h, "a", "place", "s", cardName); return ok })

	doc, _ := command(h, "a", "doc", "s", cardName)
	if !strings.Contains(string(doc.Payload), `<p id="status">ready</p>`) {
		t.Errorf("document: %s", doc.Payload)
	}
	// At column 2, row 1, keeping the cursor, asking for presses.
	place := first(h, "a", "place", "s", cardName)
	if m := place; hotty.Get(m.Control, "c") != "20" || hotty.Get(m.Control, "r") != "3" || hotty.Get(m.Control, "p") != "1" || hotty.Get(m.Control, "C") != "1" {
		t.Errorf("placement: %v", m.Control)
	}
	if !strings.Contains(h.Output(), "\x1b7\x1b[2;3H\x1b]7279;a=place:s="+cardName) {
		t.Errorf("not placed at 2,1")
	}

	if err := h.Click(cardName, "go"); err != nil {
		t.Fatal(err)
	}
	// The user clicks Go: a press first (the card asked for them), the
	// keyboard (a button takes focus), then the click; the app changes its
	// status with a delta.
	// The app asked, so it hears the kind of pointer first (SPEC §9).
	if ev := next[hottytea.EventMsg](t, seen); ev.Kind != hotty.EventPointer || ev.Pointer != hotty.PointerMouse {
		t.Errorf("the kind first: %+v", ev.Event)
	}
	var kinds []string
	for _, want := range []string{hotty.EventPress, hotty.EventFocus, hotty.EventClick} {
		ev := next[hottytea.EventMsg](t, seen)
		kinds = append(kinds, ev.Kind)
		if ev.Kind != want || ev.Surface != cardName || want != hotty.EventFocus && ev.Target != "go" {
			t.Errorf("events %v, want press, focus, click on #go: %+v", kinds, ev.Event)
		}
	}
	eventually(t, "the status is changed by a delta", func() bool {
		for _, m := range h.Commands() {
			ops, _ := hotty.DeltaOf(m)
			for _, op := range ops {
				if hotty.Get(m.Control, "s") == cardName && op.Op == "text" && op.Target == "status" && op.Value != nil && *op.Value == "clicked" {
					return true
				}
			}
		}
		return false
	})

	// The renderer erases the screen: the writer places the card again
	// itself, in the write that erased, with no relayout to ask for; its
	// document is not sent again.
	drain(seen)
	before := count(h, "a", "place", "s", cardName)
	h.Type("c")
	eventually(t, "the card is placed again", func() bool { return count(h, "a", "place", "s", cardName) > before })
	select {
	case msg := <-seen:
		if _, ok := msg.(hottytea.RelayoutMsg); ok {
			t.Error("an erase repaired in the write asked for a relayout")
		}
	case <-time.After(100 * time.Millisecond):
	}

	// The host loses the document: the placement says so, and the
	// document goes again.
	drain(seen)
	h.Type("d")
	next[hottytea.RelayoutMsg](t, seen)
	eventually(t, "the document again", func() bool { return count(h, "a", "doc", "s", cardName) == 2 })
	eventually(t, "the card is back", func() bool { return strings.Contains(h.Output(), "\x1b7\x1b[3;3H\x1b]7279;a=place:s="+cardName) })

	h.Type("q")
	wait()
	if h.Surface(cardName) != nil {
		t.Error("the card outlived the program")
	}
	if n := count(h, "a", "doc"); n != 2 {
		t.Errorf("%d documents sent, want 2 (the first, and after it was lost)", n)
	}
}

// The host loses every document and resource behind the program's back, as
// one that restarts behind a relay does. The renderer erases the screen, and
// the writer places the card again in the same write; that placement finds
// the card gone, and the program hears of the loss once, sends its
// stylesheet again, and the card follows it.
func TestAProgramOnAHostThatLostItsDocuments(t *testing.T) {
	h := hottytest.New(t)
	seen, wait := run(t, h)
	next[hottytea.ReadyMsg](t, seen)
	eventually(t, "the card is placed", func() bool {
		s := h.Surface(cardName)
		return s != nil && s.Placed()
	})
	if _, _, ok := h.Resource("app-css"); !ok {
		t.Fatal("no stylesheet")
	}
	drain(seen)
	h.Forget()
	before := len(h.Commands())
	h.Type("c")
	// The erase is repaired in the write: the placement that does it finds
	// the card gone, and the loss is the first relayout asked for.
	if r := next[hottytea.RelayoutMsg](t, seen); !r.Lost {
		t.Error("the loss was not reported")
	}
	eventually(t, "the card is back", func() bool {
		s := h.Surface(cardName)
		return s != nil && s.Placed()
	})
	if _, _, ok := h.Resource("app-css"); !ok {
		t.Error("the stylesheet was not sent again")
	}
	var sent []string
	for _, m := range h.Commands()[before:] {
		sent = append(sent, hotty.Get(m.Control, "a"))
	}
	if strings.Join(sent, " ") != "place res doc place" {
		t.Errorf("after the loss the program sent %v, want the placement that found it, the stylesheet, the card", sent)
	}
	h.Type("q")
	wait()
	for {
		select {
		case msg := <-seen:
			if r, ok := msg.(hottytea.RelayoutMsg); ok && r.Lost {
				t.Error("the loss was reported again")
			}
			continue
		default:
		}
		break
	}
}

// The same loss behind a multiplexer with no terminal attached: the
// documents go again, the mark among them is kept unchecked, and its
// ENOTERM is the Session's, not the program's.
func TestAProgramThatLostItsDocumentsWithNoTerminal(t *testing.T) {
	h := hottytest.New(t)
	seen, wait := run(t, h)
	next[hottytea.ReadyMsg](t, seen)
	eventually(t, "the card is placed", func() bool {
		s := h.Surface(cardName)
		return s != nil && s.Placed()
	})
	drain(seen)
	h.DetachTerminal()
	h.Forget()
	h.Type("c")
	// The erase is repaired in the write: the placement that does it finds
	// the card gone, and the loss is the first relayout asked for.
	if r := next[hottytea.RelayoutMsg](t, seen); !r.Lost {
		t.Error("the loss was not reported")
	}
	eventually(t, "the card again, marked", func() bool {
		m, ok := command(h, "a", "doc", "s", cardName)
		return ok && hotty.Get(m.Control, "n") != ""
	})
	h.Type("q")
	wait()
	for {
		select {
		case msg := <-seen:
			if e, ok := msg.(hottytea.ErrorMsg); ok {
				t.Errorf("the program heard %+v", e.Reply)
			}
			continue
		default:
		}
		break
	}
}

// A program that knows the terminal is a host (Known) asks it nothing, and
// its surfaces go out as on a host it found.
func TestAProgramOnAKnownHost(t *testing.T) {
	h := hottytest.New(t)
	seen, wait := run(t, h, func(s *hottytea.Session) {
		s.Known = &hottytea.Known{Native: true, Caps: hotty.Caps{V: hotty.Version, Host: "known"}}
	})
	if r := next[hottytea.ReadyMsg](t, seen); r.Mode != hottytea.Native || r.Caps.Host != "known" {
		t.Fatalf("ready: %+v", r)
	}
	eventually(t, "the card on a surface", func() bool {
		s := h.Surface(cardName)
		return s != nil && s.Placed()
	})
	h.Type("q")
	wait()
	if n := count(h, "a", "q"); n != 0 {
		t.Errorf("%d queries, want none", n)
	}
}

// In a terminal that is not a host, the program draws in cells and sends
// nothing but the query: the host fails the test if it does.
func TestAProgramInText(t *testing.T) {
	h := hottytest.New(t, hottytest.Text())
	seen, wait := run(t, h)
	if r := next[hottytea.ReadyMsg](t, seen); r.Mode != hottytea.Text {
		t.Fatalf("ready: %+v", r)
	}
	eventually(t, "the card in cells", func() bool { return strings.Contains(h.Screen(), "[ready] (g)o") })
	h.Type("q")
	wait()
	if n := len(h.Commands()); n != 1 {
		t.Errorf("%d hotty commands, want the query alone", n)
	}
}

// With Late, a program that started on a terminal that was not a host yet
// (a multiplexer's pane with no terminal attached) moves to surfaces when
// it becomes one: ReadyMsg again, then RelayoutMsg, and its card goes out
// (SPEC §4).
func TestAProgramWithALateHost(t *testing.T) {
	h := hottytest.New(t, hottytest.Text())
	seen, wait := run(t, h, func(s *hottytea.Session) { s.Late = true })
	if r := next[hottytea.ReadyMsg](t, seen); r.Mode != hottytea.Text {
		t.Fatalf("ready: %+v", r)
	}
	eventually(t, "the card in cells", func() bool { return strings.Contains(h.Screen(), "[ready] (g)o") })
	h.BecomeHost()
	if r := next[hottytea.ReadyMsg](t, seen); r.Mode != hottytea.Native || r.Caps.Host != "hottytest" {
		t.Fatalf("ready again: %+v", r)
	}
	next[hottytea.RelayoutMsg](t, seen)
	eventually(t, "the card on a surface", func() bool {
		s := h.Surface(cardName)
		return s != nil && s.Placed()
	})
	h.Type("q")
	wait()
	if h.Surface(cardName) != nil {
		t.Error("the card outlived the program")
	}
	if n := count(h, "a", "q"); n != 1 {
		t.Errorf("%d queries, want the first alone: answered, it is not withdrawn", n)
	}
}

// With Late, a program that quits before a late answer came withdraws its
// query, so that a terminal that becomes a host later answers nothing.
func TestAProgramWithdrawsItsLateQuery(t *testing.T) {
	h := hottytest.New(t, hottytest.Text())
	seen, wait := run(t, h, func(s *hottytea.Session) { s.Late = true })
	if r := next[hottytea.ReadyMsg](t, seen); r.Mode != hottytea.Text {
		t.Fatalf("ready: %+v", r)
	}
	h.Type("q")
	wait()
	cmds := h.Commands()
	if len(cmds) != 2 || hotty.Get(cmds[0].Control, "late") != "1" || hotty.Get(cmds[1].Control, "a") != "q" || hotty.Get(cmds[1].Control, "q") != "2" {
		t.Errorf("commands %v, want the query and its withdrawal", cmds)
	}
	h.BecomeHost()
	if len(h.Replies()) != 0 {
		t.Errorf("answered after the program: %v", h.Replies())
	}
}

// A context menu from the host is an EventMsg with the pointer cell
// (SPEC §9, SDK.md §4.7).
func TestAContextMenuReachesUpdate(t *testing.T) {
	h := hottytest.New(t)
	seen, wait := run(t, h)
	next[hottytea.ReadyMsg](t, seen)
	eventually(t, "the card is placed", func() bool { _, ok := command(h, "a", "place", "s", cardName); return ok })
	drain(seen)
	if err := h.ContextMenu(cardName, "ctx", 7, 2, "ctrl"); err != nil {
		t.Fatal(err)
	}
	if ev := next[hottytea.EventMsg](t, seen); ev.Kind != hotty.EventPointer {
		t.Errorf("the kind first: %+v", ev.Event)
	}
	ev := next[hottytea.EventMsg](t, seen)
	if ev.Kind != hotty.EventContextMenu || ev.Target != "ctx" || ev.At == nil || *ev.At != (hotty.Cell{Col: 7, Row: 2}) || ev.Mods != hotty.ModCtrl {
		t.Errorf("event: %+v", ev.Event)
	}
	if err := h.Click(cardName, "go"); err != nil {
		t.Fatal(err)
	}
	if ev := next[hottytea.EventMsg](t, seen); ev.Kind != hotty.EventPress || ev.Button != 0 || ev.At != nil {
		t.Errorf("a primary press: %+v", ev.Event)
	}
	h.Type("q")
	wait()
}
