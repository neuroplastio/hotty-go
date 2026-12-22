package hottytest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/tinylib/msgp/msgp"
	"neuroplast.io/hotty-go"
	"neuroplast.io/myelin/myelinkey"
)

// drain takes what the host has sent the program, unread.
func (h *Host) drain() string {
	h.in.mu.Lock()
	defer h.in.mu.Unlock()
	s := string(h.in.buf)
	h.in.buf = nil
	return s
}

// sentBoth decodes the replies and the events the host has sent the
// program since the last drain.
func (h *Host) sentBoth() (replies []hotty.Reply, events []hotty.Event) {
	var d hotty.Decoder
	for _, seq := range oscs(h.drain()) {
		if m, r := d.Feed(seq); r == hotty.Complete {
			if rep, ok := hotty.ReplyOf(m); ok {
				replies = append(replies, rep)
			}
			if e, ok := hotty.EventOf(m); ok {
				events = append(events, e)
			}
		}
	}
	return replies, events
}

// oscs cuts a stream into its OSC sequences.
func oscs(stream string) []string {
	var out []string
	for i := 0; i < len(stream); i++ {
		if stream[i] != 0x1b || i+1 >= len(stream) || stream[i+1] != ']' {
			continue
		}
		for j := i + 2; j < len(stream); j++ {
			if stream[j] == 0x07 {
				out = append(out, stream[i:j+1])
				i = j
				break
			}
			if stream[j] == 0x1b && j+1 < len(stream) && stream[j+1] == '\\' {
				out = append(out, stream[i:j+2])
				i = j + 1
				break
			}
		}
	}
	return out
}

type vectorStep struct {
	Send           map[string]string `json:"send"`
	Payload        *string           `json:"payload"`
	Base64         []byte            `json:"payload_b64"` // a payload that is not UTF-8
	Body           json.RawMessage   `json:"body"`
	Reply          json.RawMessage   `json:"reply"`
	Inspect        []string          `json:"inspect"`
	Expect         json.RawMessage   `json:"expect"`
	Pointer        string            `json:"pointer"`
	PointerAt      json.RawMessage   `json:"at"`
	PointerSurface string            `json:"s"`
	Button         int               `json:"button"`
	Count          int               `json:"count"`
	By             []float64         `json:"by"`
	Precise        bool              `json:"precise"`
	Touch          string            `json:"touch"`
	Finger         *int              `json:"finger"`
	Phase          string            `json:"phase"`
	Pinch          string            `json:"pinch"`
	Scale          *float64          `json:"scale"`
	Angle          *float64          `json:"angle"`
	Write          *string           `json:"write"`
	Key            *string           `json:"key"`
	Keys           []string          `json:"keys"`
	Term           *bool             `json:"terminal"`
	Events         []vectorEvent     `json:"events"`
	Menu           string            `json:"menu"`
	Name           string            `json:"name"`
	HasEvs         bool              `json:"-"`
}

type vectorEvent struct {
	E      string          `json:"e"`
	S      string          `json:"s"`
	T      string          `json:"t"`
	Detail json.RawMessage `json:"detail"`
}

// keyName is a key step's key as SPEC §10.4 names it, on a US layout: the
// key value of the DOM, with the modifiers held, as myelin key names write
// them. A character is written small, with shift before a letter or a key
// that is only physical.
func keyName(st vectorStep) string {
	var mods myelinkey.Mods
	for _, m := range st.Keys {
		switch m {
		case "super":
			mods |= myelinkey.Super
		case "ctrl":
			mods |= myelinkey.Ctrl
		case "alt":
			mods |= myelinkey.Alt
		case "shift":
			mods |= myelinkey.Shift
		}
	}
	name := *st.Key
	if name == " " {
		name = "space"
	} else if utf8.RuneCountInString(name) != 1 {
		// A key value ("ArrowLeft") is a physical key's W3C code.
		k, err := myelinkey.Parse(name)
		if err != nil {
			return name
		}
		name = string(k)
	} else if r, _ := utf8.DecodeRuneInString(name); unicode.IsUpper(r) {
		// A capital is typed with Shift, which a character shows.
		name, mods = string(unicode.ToLower(r)), mods|myelinkey.Shift
	}
	// Shift with a character that is no letter is in the character.
	if r, _ := utf8.DecodeRuneInString(name); utf8.RuneCountInString(name) == 1 && !unicode.IsLetter(r) {
		mods &^= myelinkey.Shift
	}
	var b strings.Builder
	for _, m := range []struct {
		bit  myelinkey.Mods
		name string
	}{{myelinkey.Super, "super+"}, {myelinkey.Ctrl, "ctrl+"}, {myelinkey.Alt, "alt+"}, {myelinkey.Shift, "shift+"}} {
		if mods&m.bit != 0 {
			b.WriteString(m.name)
		}
	}
	return b.String() + name
}

// sentEvents decodes the events the host has sent the program since the
// last drain.
func (h *Host) sentEvents() []hotty.Event {
	var d hotty.Decoder
	var out []hotty.Event
	for _, seq := range oscs(h.drain()) {
		if m, r := d.Feed(seq); r == hotty.Complete {
			if e, ok := hotty.EventOf(m); ok {
				out = append(out, e)
			}
		}
	}
	return out
}

// checkKey presses a key step's key, and checks where it went and the
// events it made.
func checkKey(t *testing.T, i int, h *Host, st vectorStep) {
	t.Helper()
	h.drain()
	name := keyName(st)
	used := h.Key(name)
	if st.Term != nil && used == *st.Term {
		t.Errorf("step %d (%s): reached the program %v, want %v", i, name, !used, *st.Term)
	}
	if st.HasEvs {
		_, got := h.sentBoth()
		checkEvents(t, fmt.Sprintf("step %d (%s)", i, name), got, st.Events)
	}
}

// checkEvents compares the events the host sent with a step's: kind,
// surface, target (absent: none) and detail, each value of its type
// (conformance/README.md, Numbers).
func checkEvents(t *testing.T, at string, got []hotty.Event, want []vectorEvent, named ...bool) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d events %v, want %d", at, len(got), got, len(want))
		return
	}
	for j, w := range want {
		g := got[j]
		if g.Kind != w.E || g.Surface != w.S || g.Target != w.T {
			t.Errorf("%s: event %d is %s s=%s t=%s, want %s s=%s t=%s", at, j, g.Kind, g.Surface, g.Target, w.E, w.S, w.T)
			continue
		}
		if w.Detail == nil {
			continue
		}
		gd, wd := fromMsgpack(g.Detail), fromJSON(w.Detail)
		// This host lays nothing out, so it knows no element's area.
		if m, ok := wd.(map[string]any); ok {
			delete(m, "area")
			// The runner supplies actual cell inputs for coordinate moves.
			// Named moves supply an element, but have no box centre.
			if len(named) > 0 && named[0] {
				if g, ok := gd.(map[string]any); ok {
					for _, field := range []string{"c", "r"} {
						if _, present := m[field]; present {
							delete(m, field)
							delete(g, field)
						}
					}
				}
			}
			// Where and how fast (conformance/README.md): written in
			// cells, null for none, and one the vector leaves out checked
			// as two floats only, as is one after named moves, which give
			// no box centre.
			g, _ := gd.(map[string]any)
			for _, k := range []string{"translation", "velocity", "origin", "offset"} {
				v, listed := m[k]
				got, has := g[k]
				switch {
				case listed && v == nil && has:
					t.Errorf("%s: event %d has %s %v, want none", at, j, k, got)
				case listed && v != nil && !(len(named) > 0 && named[0]) && !inCells(got, v):
					t.Errorf("%s: event %d %s %v, want %v cells", at, j, k, got, v)
				case has && !twoFloats(got):
					t.Errorf("%s: event %d %s %v is not two floats", at, j, k, got)
				}
				delete(m, k)
				delete(g, k)
			}
			if len(m) == 0 && gd == nil {
				continue
			}
		}
		if !reflect.DeepEqual(gd, wd) {
			t.Errorf("%s: event %d detail %#v, want %s", at, j, gd, w.Detail)
		}
	}
}

// fromMsgpack is a body's value: ints as int64, floats as float64; nil
// for none.
// twoFloats reports whether v, decoded from msgpack, is two floats.
func twoFloats(v any) bool {
	l, ok := v.([]any)
	if !ok || len(l) != 2 {
		return false
	}
	for _, x := range l {
		if _, ok := x.(float64); !ok {
			return false
		}
	}
	return true
}

// inCells reports whether v, two floats in CSS pixels, is want, a pair in
// cells, within a CSS pixel of it times the host's cell.
func inCells(v, want any) bool {
	w, ok := want.([]any)
	if !twoFloats(v) || !ok || len(w) != 2 {
		return false
	}
	cell := DefaultCaps().CellCSS
	for i, size := range []float64{cell.W, cell.H} {
		var c float64
		switch n := w[i].(type) {
		case float64:
			c = n
		case int64:
			c = float64(n)
		default:
			return false
		}
		if math.Abs(v.([]any)[i].(float64)-c*size) > 1 {
			return false
		}
	}
	return true
}

func fromMsgpack(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	v, err := msgp.NewReader(bytes.NewReader(b)).ReadIntf()
	if err != nil {
		return fmt.Sprintf("not msgpack: %x", b)
	}
	return normal(v)
}

func normal(v any) any {
	switch v := v.(type) {
	case uint64:
		return int64(v)
	case float32:
		return float64(v)
	case []any:
		for i := range v {
			v[i] = normal(v[i])
		}
	case map[string]any:
		for k := range v {
			v[k] = normal(v[k])
		}
	}
	return v
}

// ofType says why v is not of type t (conformance/README.md, Send: types),
// or nothing when it is: a field t names that v lacks is not checked.
func ofType(v, t any, at string) string {
	switch t := t.(type) {
	case string:
		ok := false
		switch t {
		case "int":
			_, ok = v.(int64)
		case "float":
			_, ok = v.(float64)
		case "str":
			_, ok = v.(string)
		case "bool":
			_, ok = v.(bool)
		}
		if !ok {
			return fmt.Sprintf("%s: %T %v, want %s", at, v, v, t)
		}
	case []any:
		a, ok := v.([]any)
		if !ok {
			return fmt.Sprintf("%s: %T, want an array", at, v)
		}
		for i, x := range a {
			if why := ofType(x, t[0], fmt.Sprintf("%s[%d]", at, i)); why != "" {
				return why
			}
		}
	case map[string]any:
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s: %T, want a map", at, v)
		}
		for k, x := range m {
			f, ok := t["*"]
			if !ok {
				f, ok = t[k]
			}
			if !ok {
				continue
			}
			if why := ofType(x, f, at+"."+k); why != "" {
				return why
			}
		}
	}
	return ""
}

// fromJSON is a vector's value: a number with a fraction or an exponent a
// float64, any other an int64.
func fromJSON(raw []byte) any {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return nil
	}
	return numbers(v)
}

func numbers(v any) any {
	switch v := v.(type) {
	case json.Number:
		if strings.ContainsAny(string(v), ".eE") {
			f, _ := v.Float64()
			return f
		}
		n, _ := v.Int64()
		return n
	case []any:
		for i := range v {
			v[i] = numbers(v[i])
		}
	case map[string]any:
		for k := range v {
			v[k] = numbers(v[k])
		}
	}
	return v
}

// vectorControl is a vector's control as the program sends it: a first, the
// rest in a stable order.
func vectorControl(m map[string]string) hotty.Control {
	keys := make([]string, 0, len(m))
	for k := range m {
		if k != "a" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var c hotty.Control
	if a, ok := m["a"]; ok {
		c = hotty.With(c, "a", a)
	}
	for _, k := range keys {
		c = hotty.With(c, k, m[k])
	}
	return c
}

// requirements is a vector's requires: one name, or a list of them.
type requirements []string

func (r *requirements) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*r = requirements{one}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(r))
}

// implements lists the requirements this host can exercise. The host
// has no layout; pointer gestures that need hit testing are outside the
// test host's send, inspect and key steps (SDK.md §4.4).
var implements = map[string]bool{
	"hover": true, "count": true, "motion": true, "cells": true, "menu": true, "speaks-0.11": true, "menu-key": true,
	"zones": true, "padswipe": true,
}

// zoneInputs are the requirements a vector of zones may have besides, which
// this host exercises over the cells alone (zoneStep): its pointer, touch
// and pinch steps name no surface.
var zoneInputs = map[string]bool{"mouse": true, "touch": true, "pinch": true}

func TestConformanceVectors(t *testing.T) {
	data, err := os.ReadFile("../testdata/conformance/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Vectors []struct {
			Name     string            `json:"name"`
			Requires requirements      `json:"requires"`
			Steps    []json.RawMessage `json:"steps"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Vectors) == 0 {
		t.Fatal("no vectors")
	}
	for index, vec := range v.Vectors {
		t.Run(vec.Name, func(t *testing.T) {
			zoneVec := slices.Contains(vec.Requires, "zones")
			for _, r := range vec.Requires {
				if !implements[r] && !(zoneVec && zoneInputs[r]) {
					t.Skip("requires " + r)
				}
			}
			opts := []Option{Lenient()}
			if zoneVec {
				opts = append(opts, Caps(hotty.Caps{Features: append(DefaultCaps().Features, hotty.FeatureZones, hotty.FeaturePadSwipe)}))
			}
			h := New(t, opts...)
			steps := make([]vectorStep, len(vec.Steps))
			pointer := vectorPointer{fixture: index + 1}
			for i, raw := range vec.Steps {
				if err := json.Unmarshal(raw, &steps[i]); err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				_ = json.Unmarshal(raw, &fields)
				_, steps[i].HasEvs = fields["events"]
			}
			layoutFit := fits(steps)
			zones := zonePointer{fingers: map[int]int{}}
			if zoneVec {
				for _, st := range steps {
					if (st.Pointer != "" || st.Touch != "" || st.Pinch != "") && st.PointerSurface != "" {
						t.Skip("a zone vector with a surface needs layout")
					}
				}
			}
			for i, st := range steps {
				if zoneVec && (st.Pointer != "" || st.Touch != "" || st.Pinch != "") {
					zones.step(t, i, h, st)
					continue
				}
				if st.Inspect != nil {
					checkInspect(t, i, h, st)
					continue
				}
				if st.Pointer != "" {
					pointer.step(t, i, h, st)
					continue
				}
				if st.Touch != "" {
					t.Fatalf("step %d: touch requires an unsupported capability", i)
				}
				if st.Write != nil {
					// What the program writes that is not hotty's: this
					// host is a terminal, and takes it as one.
					_, _ = h.Write([]byte(*st.Write))
					continue
				}
				if st.Menu != "" {
					checkMenu(t, i, h, st)
					continue
				}
				if st.Key != nil {
					checkKey(t, i, h, st)
					continue
				}
				payload := ""
				if st.Payload != nil {
					payload = *st.Payload
				}
				if st.Base64 != nil {
					payload = string(st.Base64)
				}
				if st.Body != nil {
					payload = string(Body(string(st.Body)))
				}
				_, _ = h.Write([]byte(hotty.Encode(vectorControl(st.Send), []byte(payload))))
				replies, events := h.sentBoth()
				if st.HasEvs {
					want := st.Events
					if layoutFit {
						events = slices.DeleteFunc(events, func(e hotty.Event) bool { return e.Kind == hotty.EventFit })
						want = slices.DeleteFunc(want, func(e vectorEvent) bool { return e.E == hotty.EventFit })
					}
					checkEvents(t, fmt.Sprintf("step %d", i), events, want, pointer.named)
				}
				switch {
				case st.Reply == nil:
				case string(st.Reply) == "null":
					if len(replies) > 0 {
						t.Errorf("step %d: a reply where none is due: %+v", i, replies[0].Message.Control)
					}
				default:
					var want map[string]*string
					var types struct {
						Types json.RawMessage `json:"types"`
						Body  json.RawMessage `json:"body"`
					}
					if err := json.Unmarshal(st.Reply, &types); err != nil {
						t.Fatal(err)
					}
					reply := st.Reply
					if types.Types != nil || types.Body != nil {
						var all map[string]json.RawMessage
						_ = json.Unmarshal(st.Reply, &all)
						delete(all, "types")
						delete(all, "body")
						reply, _ = json.Marshal(all)
					}
					if err := json.Unmarshal(reply, &want); err != nil {
						t.Fatal(err)
					}
					if len(replies) == 0 {
						t.Errorf("step %d: no reply, want %v", i, want)
						continue
					}
					r := replies[0]
					// This host lays nothing out: auto rows are an estimate
					// (AutoRows), so a reply's r to r=auto is not checked.
					if st.Send["a"] == "place" && (st.Send["r"] == "" || st.Send["r"] == "auto") {
						delete(want, "r")
					}
					for k, val := range want {
						var got string
						has := true
						switch k {
						case "code":
							got = r.Code
						case "detail":
							got = r.Detail
						default:
							got, has = hotty.Lookup(r.Message.Control, k)
						}
						// null: the reply must not have the key.
						switch {
						case val == nil && (has && got != "" || k == "i" && r.HasOp):
							t.Errorf("step %d: %s=%q, want none (%v)", i, k, got, r.Message.Control)
						case val != nil && got != *val:
							t.Errorf("step %d: %s=%q, want %q (%v)", i, k, got, *val, r.Message.Control)
						}
					}
					// The fields body names, equal as values, each of its
					// type (conformance/README.md, Send: body).
					if types.Body != nil {
						got, _ := fromMsgpack(r.Message.Payload).(map[string]any)
						want, _ := fromJSON(types.Body).(map[string]any)
						for k, w := range want {
							g, ok := got[k]
							if w == nil && ok || w != nil && (!ok || !reflect.DeepEqual(g, w)) {
								t.Errorf("step %d: body %s = %#v, want %#v", i, k, got[k], w)
							}
						}
					}
					if types.Types != nil {
						if r.Re == "q" && r.Caps == nil {
							t.Errorf("step %d: the capabilities do not decode: %x", i, r.Message.Payload)
						}
						var tt any
						_ = json.Unmarshal(types.Types, &tt)
						if why := ofType(fromMsgpack(r.Message.Payload), tt, "body"); why != "" {
							t.Errorf("step %d: %s", i, why)
						}
					}
				}
			}
		})
	}
}

// checkMenu runs a menu step (conformance/README.md): the level the host
// shows, or a pick by name and the events it makes.
func checkMenu(t *testing.T, i int, h *Host, st vectorStep) {
	t.Helper()
	switch st.Menu {
	case "shown":
		var want []struct {
			Key     string `json:"key"`
			Label   string `json:"label"`
			Group   bool   `json:"group"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal(st.Expect, &want); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		got := h.Shown()
		if len(got) != len(want) {
			t.Errorf("step %d: shows %+v, want %+v", i, got, want)
			return
		}
		for j, w := range want {
			g := got[j]
			if g.Key != w.Key || g.Label != w.Label || (len(g.Items) > 0) != w.Group || g.Enabled != w.Enabled {
				t.Errorf("step %d: item %d is %+v, want %+v", i, j, g, w)
			}
		}
	case "pick":
		h.drain()
		h.Pick(st.Name)
		_, got := h.sentBoth()
		checkEvents(t, fmt.Sprintf("step %d (pick %s)", i, st.Name), got, st.Events)
	default:
		t.Fatalf("step %d: menu step %q", i, st.Menu)
	}
}

// fits reports whether a vector asks for fit events.
func fits(steps []vectorStep) bool {
	for _, st := range steps {
		if st.Send["f"] == "1" {
			return true
		}
	}
	return false
}

func checkInspect(t *testing.T, i int, h *Host, st vectorStep) {
	t.Helper()
	s := h.Surface(st.Inspect[0])
	var e Element
	ok := false
	if s != nil {
		e, ok = s.Element(st.Inspect[1])
	}
	if string(st.Expect) == "null" {
		if ok {
			t.Errorf("step %d: #%s exists", i, st.Inspect[1])
		}
		return
	}
	if !ok {
		t.Errorf("step %d: no #%s in %s", i, st.Inspect[1], st.Inspect[0])
		return
	}
	var want struct {
		Tag      *string           `json:"tag"`
		Attrs    map[string]string `json:"attrs"`
		Text     *string           `json:"text"`
		Children *[][]*string      `json:"children"`
	}
	if err := json.Unmarshal(st.Expect, &want); err != nil {
		t.Fatal(err)
	}
	if want.Tag != nil && e.Tag != *want.Tag {
		t.Errorf("step %d: tag %q, want %q", i, e.Tag, *want.Tag)
	}
	if want.Attrs != nil && !reflect.DeepEqual(e.Attrs, want.Attrs) {
		t.Errorf("step %d: attrs %v, want %v", i, e.Attrs, want.Attrs)
	}
	if want.Text != nil && e.Text != *want.Text {
		t.Errorf("step %d: text %q, want %q", i, e.Text, *want.Text)
	}
	if want.Children != nil {
		var got [][]*string
		for _, c := range e.Children {
			tag, text := c.Tag, c.Text
			var id *string
			if c.HasID {
				cid := c.ID
				id = &cid
			}
			got = append(got, []*string{&tag, id, &text})
		}
		if len(got) != len(*want.Children) {
			t.Errorf("step %d: %d children, want %d", i, len(got), len(*want.Children))
			return
		}
		for j, w := range *want.Children {
			for k := range w {
				if (w[k] == nil) != (got[j][k] == nil) || w[k] != nil && *w[k] != *got[j][k] {
					t.Errorf("step %d: child %d: %v, want %v", i, j, deref(got[j]), deref(w))
					break
				}
			}
		}
	}
}

func deref(ss []*string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		if s != nil {
			out[i] = *s
		}
	}
	return out
}
