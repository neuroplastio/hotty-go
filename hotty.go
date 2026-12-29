// Package hotty speaks hotty, HTML over the TTY
// (https://github.com/neuroplastio/hotty), from a Go program.
//
// A hotty host is a terminal that shows surfaces: small HTML documents
// placed on rectangles of cells. A program sends documents, placements and
// deltas as escape sequences in its ordinary output, and hears replies and
// the user's events on its input.
//
// This package is the wire, and does no I/O:
//
//   - The command functions (Doc, Place, Delta, …) return escape sequences
//     as strings. Write them to the terminal like any other output; in a
//     Bubble Tea program, through tea.Raw, so they stay in order with its
//     frames.
//   - A Decoder turns the OSC sequences the program reads back into
//     Messages: replies (ReplyOf) and events (EventOf), their msgpack
//     bodies read by the types in wire.go.
//
// The packages beside it do the I/O: term for a command that prints and
// exits or asks a question, hottytea for a full-screen Bubble Tea program,
// and hottytest for testing either against a host that runs in the test.
//
// # Replies
//
// Every command asks for the replies that are usually wanted: Doc, Place
// and SetField are answered on error (EQUOTA, ENOENT, ESTALE), everything
// else never. The
// options change that: Q sets the quiet level, and N numbers a command and
// asks for its reply. Replies arrive on the program's input, mixed with
// keys. A program that exits leaves unread replies to whatever reads the
// terminal next, a shell for instance, which reads them as typing.
//
// # Names and ids
//
// A surface name is 1 to 64 of A–Z, a–z, 0–9, '_' and '-' (SurfaceName
// makes one). Other control values, such as element ids, may be any
// printable ASCII but ':', ';' and '='. Encode replaces each character
// outside those with '_', as the specification has hosts do (SPEC §3.2),
// so a value can never end a command early or add a key to it.
package hotty

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	// Number is hotty's OSC number: the ASCII codes of H and O.
	Number = "7279"
	// Chunk is the most payload bytes one OSC carries (SPEC §3.4).
	Chunk = 4096
	// MaxSize is the most columns or rows a surface has (SPEC §5.2).
	MaxSize = 1000
	// MaxName is the longest a surface name is (SPEC §3.5).
	MaxName = 64
	// Version is the protocol version this package speaks first: the newest
	// it speaks, and the one it writes in its capabilities (SPEC §4). It
	// speaks 0.11 and 0.12 as well: Versions.
	Version = "0.13"

	prefix = "\x1b]" + Number + ";"
	st     = "\x1b\\"
	// compressAbove is the longest payload Encode sends uncompressed: one
	// whose base64 fits one sequence (Chunk). Compressing one that short
	// saves bytes but never a sequence, and a zlib writer's fixed cost, some
	// 10 µs a message, is most of what it costs: several times its base64.
	compressAbove = Chunk / 4 * 3
)

// The modifier keys held during a click, a press or a drag, as the bits of
// Event.Mods (SPEC §9).
const (
	ModShift = 1
	ModAlt   = 2
	ModCtrl  = 4
	ModSuper = 8
)

// The optional features a host may have (SPEC §4), as its capabilities
// list them (HasFeature).
const (
	FeaturePassthrough = "passthrough" // the pointer passes through the parts of a surface that take none (SPEC §9.3)
	FeatureHover       = "hover"       // it says where the pointer is, with hover events (SPEC §9.4)
	FeatureCount       = "count"       // it says that a click repeats one before it (SPEC §9)
	FeatureMenu        = "menu"        // it keeps a program's menu, shows its levels and lets the user pick from it (SPEC §10.7)
	FeatureBackdrop    = "backdrop"    // it draws a placement with b=1 under the cells (Placement.Backdrop, SPEC §5.2)
	FeatureFeedback    = "feedback"    // it moves what is dragged, pinched or wheeled itself, as data-release, data-wheel, data-ink, data-zoom and data-view-margin say, and in 0.13 data-pan-gain (SPEC §9.11)
	FeatureMotion      = "motion"      // it moves the views of a stage itself, as a plan says; 0.13 (Motion, SPEC §5.6)
	FeatureParts       = "parts"       // a stage moves parts of the cells and of placed surfaces, anywhere on the screen, with FeatureCells (Part, SPEC §9.14); optional in 0.13
	FeatureCells       = "cells"       // a stage can show the terminal's own cells, with FeatureMotion; 0.13 (Cells, SPEC §5.6)
	FeatureZones       = "zones"       // it takes swipes, gestures and modified wheels in areas of the cells (Zones, SPEC §9.13); optional in 0.13
	FeaturePadSwipe    = "padswipe"    // with FeatureZones, a touchpad's direct scrolling, start to end, swipes too (SPEC §9.13)
	FeatureKeep        = "keep"        // a placement with keep=1 holds the keyboard through a finger's or a pen's press elsewhere, not a mouse's (Placement.KeepKeyboard, SPEC §5.2, §10.1); optional in 0.13
)

// Flag is a surface's p, f or v (SPEC §5.2): absent, On or Off. The zero
// value is absent, which a placement does not send, and which leaves the
// flag as it was.
type Flag int

// The values of a Flag besides the zero one, which is absent.
const (
	On  Flag = 1 // sent as 1: the surface turns the event on
	Off Flag = 2 // sent as 0: the surface turns it off
)

// Quiet says which replies the host sends for a command (SPEC §3.5).
type Quiet int

// The quiet levels.
const (
	ReplyAlways  Quiet = 0 // reply whatever the outcome
	ReplyOnError Quiet = 1 // reply only on error
	NoReply      Quiet = 2 // never reply
)

// KV is one control key and its value.
type KV struct{ K, V string }

// Control is a command's or a message's keys, in the order they are sent.
type Control []KV

// Get returns a control's value for a key, "" when it lacks the key.
func Get(c Control, k string) string {
	v, _ := Lookup(c, k)
	return v
}

// Lookup returns a control's value for a key, and whether it has the key.
func Lookup(c Control, k string) (string, bool) {
	for _, kv := range c {
		if kv.K == k {
			return kv.V, true
		}
	}
	return "", false
}

// Has reports whether a control has a key.
func Has(c Control, k string) bool {
	_, ok := Lookup(c, k)
	return ok
}

// With returns a copy of a control with a key set: in place if the
// control has it, at the end if not (SDK.md §3.2).
func With(c Control, k, v string) Control {
	out := slices.Clone(c)
	set(&out, k, v)
	return out
}

// Without returns a copy of a control without the keys given: what a
// relay forwards with the keys it owns taken off.
func Without(c Control, keys ...string) Control {
	out := make(Control, 0, len(c))
	for _, kv := range c {
		if !slices.Contains(keys, kv.K) {
			out = append(out, kv)
		}
	}
	return out
}

// set changes a key's value, or adds the key.
func set(c *Control, k, v string) {
	for i := range *c {
		if (*c)[i].K == k {
			(*c)[i].V = v
			return
		}
	}
	*c = append(*c, KV{k, v})
}

// ReplyOption sets the reply a command asks for (SPEC §3.5): every command
// takes one, Doc as a DocOption. N and Q make them, in either order.
type ReplyOption struct {
	n, q, ack          int
	setN, setQ, setAck bool
}

// Q sets the command's quiet level. It wins over the level N implies,
// whichever comes first.
func Q(q Quiet) ReplyOption { return ReplyOption{q: int(q), setQ: true} }

// N numbers the command and asks for its reply whatever the outcome
// (ReplyAlways): the reply echoes n, so the program can tell which command
// it answers. A Q given with it asks for less.
func N(n int) ReplyOption { return ReplyOption{n: n, setN: true} }

// Ack answers a paced surface, or the terminal's stream for a command with
// no surface (ack, SPEC §9.10): n is how many of its events the program is
// done with. It goes out last, after n and q. A program seldom gives it:
// Acks keeps the count and stamps it for the program.
func Ack(n int) ReplyOption { return ReplyOption{ack: n, setAck: true} }

// command encodes a command with its default quiet level and the options.
func command(ctl Control, payload []byte, def Quiet, opts []ReplyOption) string {
	return commandOf(ctl, payload, def, opts, true)
}

// commandOf is command, compressing the payload or not (Plain).
func commandOf(ctl Control, payload []byte, def Quiet, opts []ReplyOption, compress bool) string {
	q, n, numbered, given := int(def), 0, false, false
	ack, acked := 0, false
	for _, o := range opts {
		if o.setN {
			n, numbered = o.n, true
		}
		if o.setAck {
			ack, acked = o.ack, true
		}
		if o.setQ {
			q, given = o.q, true
		}
	}
	if numbered && !given {
		q = int(ReplyAlways)
	}
	if numbered {
		set(&ctl, "n", strconv.Itoa(n))
	}
	// q goes out only where the wire does not say it: 0 with n or for a
	// query (q or hit), else 1
	// (SPEC §3.5).
	implied := int(ReplyOnError)
	if numbered || Get(ctl, "a") == "q" || Get(ctl, "a") == "hit" {
		implied = int(ReplyAlways)
	}
	if q != implied {
		set(&ctl, "q", strconv.Itoa(q))
	}
	if acked {
		set(&ctl, "ack", strconv.Itoa(ack))
	}
	return encode(ctl, payload, compress)
}

// Encode returns one command: the control and the payload, compressed when
// it is longer than one sequence holds uncompressed (3072 bytes) and that
// makes it smaller, base64-encoded, and split into chunks of at most
// Chunk bytes (SPEC §3.3, §3.4). Keys are sent as they are; values are
// cleaned (Sanitize). The keys o and m are Encode's to set: a control
// given with them goes out without them.
func Encode(ctl Control, payload []byte) string { return encode(ctl, payload, true) }

// EncodePlain is Encode without compression: what a host, or a relay
// speaking as one, writes to a program, since hosts never compress
// (SPEC §3.3).
func EncodePlain(ctl Control, payload []byte) string { return encode(ctl, payload, false) }

// A zipper compresses one payload at a time, at zlib's fastest level. A
// new zlib writer allocates some 1 MB of state, so encode takes one from
// zippers rather than making one per message. body may be its buffer, so
// encode gives it back only when it returns, after the buffer has gone
// into base64.
//
// The fastest level costs a half to two thirds of the default's time: a
// 236 KB stylesheet takes 1.2 ms rather than 3.0, a 6 KB delta 28 µs
// rather than 44. Over a recorded session of a program's messages it
// sends a fifth more bytes, still under a quarter of what they are
// uncompressed.
type zipper struct {
	buf bytes.Buffer
	w   *zlib.Writer
}

var zippers = sync.Pool{New: func() any {
	z := &zipper{}
	z.w, _ = zlib.NewWriterLevel(&z.buf, zlib.BestSpeed) // errs only for a level out of range
	return z
}}

func encode(ctl Control, payload []byte, compress bool) string {
	body := payload
	var zipped bool
	if compress && len(payload) > compressAbove {
		z := zippers.Get().(*zipper)
		defer zippers.Put(z)
		z.buf.Reset()
		z.w.Reset(&z.buf)
		_, _ = z.w.Write(payload)
		_ = z.w.Close()
		if z.buf.Len() < len(payload) {
			zipped, body = true, z.buf.Bytes()
		}
	}
	b64 := base64.StdEncoding.EncodeToString(body)

	var control strings.Builder
	for _, kv := range ctl {
		if kv.K == "o" || kv.K == "m" {
			continue
		}
		if control.Len() > 0 {
			control.WriteByte(':')
		}
		control.WriteString(kv.K + "=" + Sanitize(kv.V))
	}
	if zipped {
		if control.Len() > 0 {
			control.WriteByte(':')
		}
		control.WriteString("o=z")
	}

	var b strings.Builder
	if len(b64) <= Chunk {
		b.WriteString(prefix)
		b.WriteString(control.String())
		if b64 != "" {
			b.WriteString(";" + b64)
		}
		b.WriteString(st)
		return b.String()
	}
	for i := 0; i < len(b64); i += Chunk {
		end := min(i+Chunk, len(b64))
		if i == 0 {
			b.WriteString(prefix + control.String() + ":m=1;" + b64[i:end] + st)
			continue
		}
		more := "1"
		if end == len(b64) {
			more = "0"
		}
		b.WriteString(prefix + "m=" + more + ";" + b64[i:end] + st)
	}
	return b.String()
}

// valueByte reports whether a control value may hold c: printable ASCII
// but ':', ';' and '=' (SPEC §3.2).
func valueByte(c byte) bool {
	return c >= 0x20 && c <= 0x7e && c != ':' && c != ';' && c != '='
}

// Sanitize makes v a control value (SPEC §3.2): each character a value may
// not hold becomes '_', one for each character, not each byte, and one for
// each byte that is not UTF-8. Above 0x7e is not merely untidy: UTF-8 can
// hold 0x9c, which a terminal that reads C1 controls takes for ST, ending
// the sequence early.
func Sanitize(v string) string {
	clean := true
	for i := 0; i < len(v); i++ {
		if !valueByte(v[i]) {
			clean = false
			break
		}
	}
	if clean {
		return v
	}
	var b strings.Builder
	for _, r := range v {
		if r < 0x80 && valueByte(byte(r)) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// nameByte reports whether a surface name may hold c (SPEC §3.5).
func nameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// ValidName reports whether s is a surface name a host accepts: 1 to 64 of
// A–Z, a–z, 0–9, '_' and '-' (SPEC §3.5).
func ValidName(s string) bool {
	if len(s) == 0 || len(s) > MaxName {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !nameByte(s[i]) {
			return false
		}
	}
	return true
}

// SurfaceName makes s a valid surface name: each character a name may not
// hold becomes '_', and the name is cut to 64 bytes. An empty s is "_".
func SurfaceName(s string) string {
	if ValidName(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if b.Len() == MaxName {
			break
		}
		if r < 0x80 && nameByte(byte(r)) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}

// Versions are the protocol versions this package speaks, oldest first:
// 0.11, 0.12 and 0.13 (SPEC §4, §15). Its query lists them, a Detector takes a host that
// answers in any of them, and ReplyQuery answers a program in the highest one
// the program and this package share. Version is the last: versions compare
// as numbers, so 0.12 is after 0.9.
func Versions() []string { return []string{"0.11", "0.12", Version} }
