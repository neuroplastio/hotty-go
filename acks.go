package hotty

import (
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Acks keeps, for a program, how many events of each surface it has read,
// and how many of the terminal's stream, the events with no surface, so
// that every command it sends answers a paced one (SPEC §9.10, SDK.md
// §4.9). The SDK layer's components count each event as they hand it to
// the program (Read) and stamp what they send (Stamp); a program never
// counts. Its zero value is ready to use, in a 0.11 session; it is safe for
// a reader and a writer at once.
type Acks struct {
	mu       sync.Mutex
	surfaces map[string]*ackCount
	// gone are the surfaces a Del forgot: their events still in flight are
	// not counted, and the next Doc starts them from 0.
	gone   map[string]bool
	stream ackCount
	old    bool
}

type ackCount struct {
	read, sent int
	paced      bool
}

// SetVersion says which version the session speaks (SPEC §4): before 0.11
// nothing is paced, so Stamp stamps nothing and Ready sends nothing. ""
// is this package's Version.
func (a *Acks) SetVersion(v string) {
	a.mu.Lock()
	a.old = v != "" && versionBefore(v, "0.11")
	a.mu.Unlock()
}

// versionBefore reports whether version v comes before w, each major.minor
// compared as numbers: 0.9 is before 0.10.
func versionBefore(v, w string) bool {
	vm, vn := versionParts(v)
	wm, wn := versionParts(w)
	return vm < wm || vm == wm && vn < wn
}

func versionParts(v string) (major, minor int) {
	a, b, _ := strings.Cut(v, ".")
	major, _ = strconv.Atoi(a)
	minor, _ = strconv.Atoi(b)
	return major, minor
}

// Read counts e as read: under its surface, or the stream's with none. It
// is called as the event is handed to the program, before any handler
// runs, so an event the program drops is read too. An event of a surface
// a Del forgot is not counted.
func (a *Acks) Read(e Event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e.Surface == "" {
		a.stream.read++
		return
	}
	if a.gone[e.Surface] {
		return
	}
	a.count(e.Surface).read++
}

func (a *Acks) count(surface string) *ackCount {
	c := a.surfaces[surface]
	if c == nil {
		if a.surfaces == nil {
			a.surfaces = map[string]*ackCount{}
		}
		c = &ackCount{}
		a.surfaces[surface] = c
	}
	return c
}

// Reset starts surface's count again, for a document sent again after the
// host lost it (SDK.md §4.3): the host takes it as new, and counts from 0.
func (a *Acks) Reset(surface string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.gone, surface)
	c := a.count(surface)
	c.read, c.sent = 0, 0
}

// ResetStream starts the stream's count again, at a new answer to the
// query: a late answer, or a terminal that attaches.
func (a *Acks) ResetStream() {
	a.mu.Lock()
	a.stream.read, a.stream.sent = 0, 0
	a.mu.Unlock()
}

// Stamp is cmds with ack on each command, in its control, on a chunked
// command's first chunk, after every other key and before o and m: a
// command that names a surface gets that surface's count, one with none,
// but the query, the stream's. An ack already there stays. On the way it
// notes what the commands do to the counts: a Del, a DelAll and a full
// reset (RIS) forget surfaces, which their next Doc starts from 0; a
// placement's pace and an Edit's say what is paced. Bytes that are not
// hotty commands pass as they are.
func (a *Acks) Stamp(cmds string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if strings.Contains(cmds, ris) {
		a.forget("", false)
	}
	if a.old || !strings.Contains(cmds, prefix) {
		return cmds
	}
	var b strings.Builder
	b.Grow(len(cmds) + 16)
	rest := cmds
	for {
		i := strings.Index(rest, prefix)
		if i < 0 {
			b.WriteString(rest)
			return b.String()
		}
		i += len(prefix)
		b.WriteString(rest[:i])
		rest = rest[i:]
		end := controlEnd(rest)
		ctl := rest[:end]
		add := a.note(ctl)
		if add == "" {
			b.WriteString(ctl)
		} else {
			// Before o and m, which encode writes last.
			at := len(ctl)
			for _, k := range [...]string{":o=", ":m="} {
				if i := strings.Index(ctl, k); i >= 0 && i < at {
					at = i
				}
			}
			b.WriteString(ctl[:at])
			if at > 0 {
				b.WriteByte(':')
			}
			b.WriteString(add)
			b.WriteString(ctl[at:])
		}
		rest = rest[end:]
	}
}

// ris is a full reset (RIS), which drops every surface (SPEC §5.4).
const ris = "\x1bc"

// controlEnd is where the control at the start of s ends: at the payload's
// ';', or the sequence's end.
func controlEnd(s string) int {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ';', '\a', '\x1b':
			return i
		}
	}
	return len(s)
}

// note notes what the command with control ctl does to the counts, and
// returns the ack to add to it, "" for none.
func (a *Acks) note(ctl string) string {
	var act, surface, pace, ack string
	var hasS, hasID, hasPace, hasAck bool
	for kv := range strings.SplitSeq(ctl, ":") {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "a":
			act = v
		case "s":
			surface, hasS = v, true
		case "pace":
			pace, hasPace = v, true
		case "ack":
			ack, hasAck = v, true
		case "id":
			hasID = true
		}
	}
	if act == "" || act == "q" {
		return "" // a chunk after the first, or the query
	}
	c := &a.stream
	if hasS {
		if act == "doc" && a.gone[surface] {
			delete(a.gone, surface)
			delete(a.surfaces, surface)
		}
		c = a.count(surface)
	}
	switch {
	case act == "place" && hasPace:
		c.paced = pace == "1"
	case act == "edit" && !hasS:
		c.paced = hasPace && pace == "1"
	}
	out := ""
	if hasAck {
		if n, err := strconv.Atoi(ack); err == nil {
			c.sent = max(c.sent, n)
		}
	} else {
		out = "ack=" + strconv.Itoa(c.read)
		c.sent = c.read
	}
	if act == "del" && (hasS || !hasID) {
		// A Del of a resource (id, no s) forgets no surface.
		a.forget(surface, hasS)
	}
	return out
}

// forget drops a deleted surface's count, or every surface's for a Del with
// none.
func (a *Acks) forget(surface string, one bool) {
	if a.gone == nil {
		a.gone = map[string]bool{}
	}
	if one {
		delete(a.surfaces, surface)
		a.gone[surface] = true
		return
	}
	for s := range a.surfaces {
		a.gone[s] = true
	}
	clear(a.surfaces)
}

// Owed reports whether Ready would send anything.
func (a *Acks) Owed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.old {
		return false
	}
	for _, c := range a.surfaces {
		if c.paced && c.read > c.sent {
			return true
		}
	}
	return a.stream.paced && a.stream.read > a.stream.sent
}

// Ready is a Ready, stamped, for each paced surface whose count rose since
// the last ack that went to it, and for the stream where it is paced and
// its count rose: what a program that sends nothing after what it read
// sends. It is "" when none needs one, and in a session before 0.11.
func (a *Acks) Ready() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.old {
		return ""
	}
	var names []string
	for s, c := range a.surfaces {
		if c.paced && c.read > c.sent {
			names = append(names, s)
		}
	}
	slices.Sort(names)
	var b strings.Builder
	for _, s := range names {
		c := a.surfaces[s]
		b.WriteString(Ready(s, Ack(c.read)))
		c.sent = c.read
	}
	if c := &a.stream; c.paced && c.read > c.sent {
		b.WriteString(Ready("", Ack(c.read)))
		c.sent = c.read
	}
	return b.String()
}

// AckOf is the ack a command carries (SPEC §9.10), and whether it has a
// valid one: a whole number from 0 to 2^53 − 1.
func AckOf(m Message) (int, bool) {
	v, ok := Lookup(m.Control, "ack")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 || n > 1<<53-1 || strconv.FormatInt(n, 10) != v {
		return 0, false
	}
	return int(n), true
}

// WithAck is ctl with its ack set to n, as a relay sets it for each hop
// (SPEC §15): an ack already there takes n in its place.
func WithAck(ctl Control, n int) Control {
	return With(ctl, "ack", strconv.Itoa(n))
}
