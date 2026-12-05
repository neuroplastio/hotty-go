package hottytest

import (
	"testing"

	"neuroplast.io/hotty-go"
)

func TestAuxPointerOwnership(t *testing.T) {
	h := shown(t, "s", `<input id=f><button id=a value="" data-on="aux drag">A</button>
<button id=b data-on=aux>B</button><a id=link target=_blank href=/x data-on=rightbutton>Link</a>`)
	send(h, hotty.Place("s", hotty.Placement{Cols: 12, Rows: 3, Press: hotty.On}), hotty.Focus("s", "f"))
	h.drain()

	middle, primary := hotty.ButtonMiddle, hotty.ButtonPrimary
	if err := h.PointerDown("s", "a", middle, 0, 0); err != nil {
		t.Fatal(err)
	}
	_ = h.Click("s", "b", "alt")
	_ = h.Press("s", "b")
	_ = h.PointerUp("s", "a", middle, 1, 0, "alt")
	expect(t, sent(h), `ev auxclick t=a {"button":1,"c":1,"mods":2,"r":0,"value":""}`)
	if focus := h.Surface("s").Focused(); focus != "f" {
		t.Fatalf("focus = %q after Alt on release", focus)
	}

	_ = h.PointerDown("s", "a", middle, 0, 0)
	_ = h.PointerUp("s", "b", middle, 4, 0)
	_ = h.ContextMenu("s", "link", 0, 1)
	_ = h.AuxClick("s", "link", hotty.ButtonSecondary, 0, 1)
	expect(t, sent(h))

	if err := h.DragStartButton("s", "a", middle, 0, 0); err != nil {
		t.Fatal(err)
	}
	_ = h.Click("s", "b")
	_ = h.Press("s", "b")
	_ = h.DragEnd("a", 2, 0)
	expect(t, sent(h), `ev dragstart t=a {"button":1,"c":0,"pointer":"mouse","r":0}`, `ev dragend t=a {"c":2,"r":0,"translation":[18,0],"velocity":[0,0]}`)

	_ = h.PointerDown("s", "b", middle, 3, 0, "shift")
	_ = h.PointerDown("s", "b", primary, 3, 0, "alt")
	_ = h.PointerUp("s", "b", middle, 3, 0)
	_ = h.Click("s", "b")
	_ = h.PointerUp("s", "b", primary, 3, 0)
	expect(t, sent(h))
	if !h.Key("x") {
		t.Fatal("Shift press or suppressed second press took the keyboard")
	}
	_ = h.PointerDown("s", "a", middle, 0, 0, "alt")
	_ = h.PointerUp("s", "a", middle, 0, 0)
	if h.Key("z") {
		t.Fatal("Alt press retained the keyboard")
	}
	expect(t, sent(h), `ev change t=f {"rev":1,"value":"x"}`, "ev blur t=", `"z"`)
}

// A paced surface holds its drags while a round is out, and merges them,
// points and all, until the program's ack covers the round (SPEC §9.10);
// the pointer over an element with move says where it is, and out when it
// leaves (SPEC §9.4).
func TestPacedDragsAndMoves(t *testing.T) {
	h := New(t)
	send(h, hotty.Doc("p", `<div id=brush data-on="drag path" data-steps="100 100">b</div><div id=m data-on=move>m</div><p id=n>n</p>`),
		hotty.Place("p", hotty.Placement{Cols: 10, Rows: 4, Pace: hotty.On}))
	h.drain()
	if !h.Paced("p") {
		t.Fatal("not paced")
	}
	if err := h.DragStartStep("p", "brush", 0, 0, 1, 1); err != nil {
		t.Fatal(err)
	}
	_ = h.DragPath([]hotty.Point{{X: 2, Y: 1, MS: 8}}, nil)
	_ = h.DragMoveStep("brush", 1, 0, 2, 1)
	_ = h.DragPath([]hotty.Point{{X: 3, Y: 2, MS: 16}}, nil)
	_ = h.DragMoveStep("brush", 1, 0, 3, 2)
	// The dragstart is out: the drags wait for the program.
	expect(t, sent(h), `ev dragstart t=brush {"c":0,"pointer":"mouse","r":0,"x":1,"y":1}`)
	send(h, hotty.Ready("p", hotty.Ack(1)))
	expect(t, sent(h), `ev drag t=brush {"c":1,"pts":[[2,1,8],[3,2,16]],"r":0,"x":3,"y":2}`)
	send(h, hotty.Ready("p", hotty.Ack(2)))
	_ = h.DragEnd("brush", 1, 0)
	expect(t, sent(h), `ev dragend t=brush {"c":1,"r":0,"translation":[9,0],"velocity":[0,0],"x":3,"y":2}`)

	if err := h.PointerMove("p", "m", 4, 1, false); err != nil {
		t.Fatal(err)
	}
	send(h, hotty.Ready("p", hotty.Ack(4)))
	_ = h.PointerMove("p", "n", 5, 2, false)
	expect(t, sent(h), `ev move t=m {"c":4,"pointer":"mouse","r":1}`, `ev move t=m {"out":true}`)

	// A key's bytes send what is held first.
	send(h, hotty.Ready("p", hotty.Ack(5)))
	_ = h.PointerMove("p", "m", 4, 1, false)
	_ = h.PointerMove("p", "m", 6, 1, false)
	h.Type("x")
	expect(t, sent(h), `ev move t=m {"c":4,"pointer":"mouse","r":1}`, `ev move t=m {"c":6,"pointer":"mouse","r":1}`, `"x"`)
}
