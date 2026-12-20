# hotty-go

hotty-go is the Go SDK for [hotty](https://github.com/neuroplastio/hotty),
HTML over the TTY. With it, a terminal program shows small HTML documents,
called surfaces, on rectangles of cells, and hears what the user does in
them. A surface can be a card left in the scrollback, a chart that streams,
a form that asks, or the panels of a full-screen Bubble Tea program.

It speaks hotty 0.13, 0.12 and 0.11 (`hotty.Versions`, SPEC §4, §15): a host of
any of them is a host to it, and `Caps.V` says which. Its query lists them
(`a=q:n=1:v=0.11,0.12,0.13`, SPEC §4); a terminal of no version it lists is no host
to it, and the program draws in cells. A key is named as
[myelin key names](https://github.com/neuroplastio/myelin/blob/myelinkey/v0.1.0/myelinkey/SPEC.md)
names it (`ctrl+a`, `arrow_left`, `shift+g`; SPEC §10.4), and a host's
replies and events carry msgpack bodies (SPEC §3.3).

A document puts a focused element's bindings in `data-keys` and
bindings for its descendants in `data-keys-inner`. For example, put
`hotty.TerminalKeys` in the `data-keys-inner` of the element holding the
fields and use `hotty.Resolve(platform, hotty.ReaderInput, "", hotty.TerminalKeys)`
to edit a single-line field in cells.

For element menus, subscribe with `data-on="contextmenu"` and handle
`hotty.EventContextMenu`. Place the menu at `Event.At` if present, or by
`Event.Area` for the menu key. The `aux` opt-in reports other buttons as `hotty.EventAuxClick` at
release. Use `rightbutton` to take the secondary button that way too.
A drag handler for the primary button checks for `hotty.ButtonPrimary`
on `hotty.EventDragStart`.

Events from a pointer carry its kind in `Event.Pointer`
(`hotty.PointerMouse`, `PointerPen`, `PointerTouch`; `hotty.PointerKind`
takes a later kind as the mouse), and `hottytea.Session.Pointer` and
`hottyterm.Term.Pointer` keep the kind of the last `hotty.EventPointer`,
for a program that draws its hints in cells. Key a touch's drag by
`Event.Surface` and `Event.Finger` (`HasFinger` false for the mouse's and
a pen's), and drop what a `hotty.EventDragEnd` with `Event.Cut` drew. `data-on="gesture"` brings
`hotty.EventGestureStart`, `EventGesture` and `EventGestureEnd`, each
with the whole transform since the start in `Event.Gesture`, and
`data-on="wheel"` brings `hotty.EventWheel`, CSS pixels in `Event.Wheel`,
`Precise` for a touchpad's. A gesture's turn is `Gesture.Rotation`, which a
0.11 host names `angle`. Not every host has fingers or a touchpad: give a
canvas keys or controls to zoom and pan there too. Style for touch with
`@media (pointer: coarse)`; no capability says it.

A `hotty.EventDragEnd` carries where and how fast the drag was let go,
`Event.Translation` and `Event.Velocity`, and a `hotty.EventGestureEnd` how
far the fingers' centre moved and where it began, `Event.Translation` and
`Event.Origin`, in CSS pixels, so a program commits a move without steps.
A 0.11 host sends none of them: they are nil.

A map with `data-on="drag gesture wheel"` and `touch-action: none` pans
and zooms like this:

```go
switch ev.Kind {
case hotty.EventWheel:
	w := ev.Wheel
	if !w.Precise || ev.Mods&hotty.ModCtrl != 0 { // notches, or a browser's pinch
		m.ZoomAt(w.Col, w.Row, math.Pow(1.0015, -w.DY))
	} else { // a touchpad's two fingers; the sensitivity is the app's
		m.PanBy(w.DX*m.Sensitivity, w.DY*m.Sensitivity)
	}
case hotty.EventGestureStart:
	m.start = m.view // each gesture carries the whole transform since its start
case hotty.EventGesture, hotty.EventGestureEnd:
	g := ev.Gesture
	m.view = m.start.ScaledAbout(g.Scale, g.Col, g.Row)
}
```

On a surface placed with `Pace`, a host whose features list
`hotty.FeatureFeedback` moves what is dragged, pinched or wheeled itself
until the program answers, as the document's `data-release`,
`data-wheel="move"`, `data-zoom` and `data-ink` say, through
`--hotty-translate-x` and the other properties of SPEC §9.11. The program
answers `hotty.EventDragEnd`, `EventGestureEnd`, `EventWheelEnd` and
`EventCoastCancel` with the delta that puts the element where
`Event.Translation` or `Event.To` says, or with `hotty.Ready`, which sends it
back. `aim` beside `drag` in `data-on`, under a `dismiss` or `snap`
release, brings `hotty.EventAim`, where a release would settle, while the
element is dragged. A `hottytea.Session`
sends the `hotty.Ready` a program owes when it sends the surface nothing
else; with `hottyterm`, call `Term.Ready`.

In 0.13, `data-ink="variable"` draws a stroke as wide as the pen presses,
or, with no pressure, as slow as the pointer moves, and `data-pan-gain="2"`
on an element the wheel moves doubles a touchpad's pan, in what the host
shows and in what the program hears.

A host whose features list `hotty.FeatureMotion`, in 0.13, moves a whole
scene itself (SPEC §5.6). The program sends a stage's document, then sources,
documents of a fixed size that are never placed, and a plan: where each
view is, what its gestures do, and the pose each action leads to.

```go
_, _ = io.WriteString(out, hotty.Sync(
	hotty.Doc("scene", "<p>The pane</p>"), // what a host without motion would show
	hotty.Source("pane", "scene", 80, 24, pane),
	hotty.Source("next", "scene", 80, 24, next),
	"\x1b[H", // a stage is at the top left of the alternate screen
	hotty.Motion("scene", cols, rows, hotty.MotionPlan{
		Rev:   rev,
		Views: []hotty.MotionView{{ID: "pane", Src: "pane", R: &full, Hit: &hotty.MotionHit{Left: "next"}}},
		Routes: map[string]hotty.MotionRoute{
			"next": {Views: []hotty.MotionView{{ID: "next", Src: "next", R: &full}}, Shift: hotty.Vec2{X: -full.W}},
		},
	}),
))
```

The host runs the drag, its return and its finish by its own clock. The
program hears one `hotty.EventMotion`, its `Target` the action, once one is
taken, and answers with a plan of a greater `Rev` whose `Ack` is the action.
A plan with a `Camera` pans and zooms its `World` views, and
`hotty.EventCamera` says now and then where it is. With `hotty.FeatureCells`, a
view can show the terminal's own cells: declare them with `hotty.Cells`,
place that surface over them, and name it in `MotionView.Cells`.

`hottytest` speaks all three versions. It applies focus fixup after document
changes and can play clicks, context menus and drags, a finger's drag
each (`TouchDragStart`), gestures, the wheel and the kind of pointer
(`UsePointer`), and gestures on a stage (`StageDrag`, `StageTap`). It has no layout,
so a scroll moves nothing and a hit names no element (SDK.md §4.4).

The SDK:

- encodes the protocol, and cuts it out of a byte stream, for a program
  that reads its terminal raw or a relay that reads another's output;
- finds out whether the terminal is a hotty host;
- keeps surfaces on screen while a full-screen frame changes;
- edits a text field in cells as a host edits it on a surface, with the
  keymap the program gives both (`hotty.TerminalKeys`, `hottyedit`);
- converts Markdown, tables and images into documents;
- tests programs against a host that runs inside `go test`.

Every program has three renditions (SPEC §14): surfaces on a host, cells on
any other terminal, and plain data into a pipe. The examples show all three.

```go
t, err := hottyterm.Open("hello") // the terminal, whatever stdout is
if err != nil {
	fmt.Println("Hello.") // no terminal: a pipe, a cron job
	return
}
defer t.Close()
if !t.Detect(ctx) {
	fmt.Println("Hello.") // a terminal that is not a host
	return
}
_ = t.LineStart(ctx)
_, _ = t.Print("hello", `<p>Hello, <b>HTML</b> in the terminal.</p>`, hotty.Placement{Cols: 40, Rows: 1})
_, _ = t.Fence(ctx) // the host's replies, before the shell reads the terminal
```

Testing it needs no terminal:

```go
h := hottytest.New(t)
run(ctx, hottyterm.New(h, h, "hello", h.TermSize, nil))
h.Surface("hello-hello").Text() // "Hello, HTML in the terminal."
```

The reference is in [docs/api](docs/api) and on
[pkg.go.dev](https://pkg.go.dev/neuroplast.io/hotty-go).

## Install

The SDK is a few modules, so that a program takes on only the dependencies
of what it imports:

| module | packages | needs |
| --- | --- | --- |
| `neuroplast.io/hotty-go` | `hotty`, `chart`, `form`, `series`, `braille`, `blocks` | the standard library, and tinylib/msgp's runtime for a host's msgpack bodies |
| `neuroplast.io/hotty-go/hottyterm` | `hottyterm` | ultraviolet, for the terminal's input |
| `neuroplast.io/hotty-go/hottytea` | `hottytea` | Bubble Tea |
| `neuroplast.io/hotty-go/hottyedit` | `hottyedit` | uax29, Unicode's grapheme segmentation |
| `neuroplast.io/hotty-go/hottytest` | `hottytest` | x/net/html, hottyedit |
| `neuroplast.io/hotty-go/hottyvt` | `hottyvt`, `asciicast` | x/vt, a terminal emulator; asciicast, the standard library |

```
go get neuroplast.io/hotty-go neuroplast.io/hotty-go/hottyterm
```

0.13.x speaks hotty 0.13, 0.12 and 0.11; the patch number is this repository's own.

Up to v0.7.0 the modules were `github.com/neuroplastio/hotty-go/...`; from
v0.7.1 they are `neuroplast.io/hotty-go/...`, so upgrading changes the import
paths.

## Packages

<!-- docgen:packages -->
| package | what it is |
| --- | --- |
| [`hotty`](docs/api/hotty.md) | Package hotty speaks hotty, HTML over the TTY (https://github.com/neuroplastio/hotty), from a Go program. |
| [`blocks`](docs/api/blocks.md) | Package blocks draws bars in terminal cells with the block elements (U+2581–U+2588): a column's height in eighths of a row, as a bar chart or a histogram in text has it. |
| [`braille`](docs/api/braille.md) | Package braille draws in terminal cells with the Unicode braille patterns (U+2800–U+28FF): each cell is two dots across and four down, so a line chart in text has four times the rows and twice the columns of its cells. |
| [`chart`](docs/api/chart.md) | Package chart draws line charts for hotty surfaces, as inline SVG that a program changes with deltas as values arrive, and in cells for a terminal that is not a host (Spark). |
| [`form`](docs/api/form.md) | Package form is a form for a hotty surface: a spec, the document it makes (real HTML controls, with ids a program can focus and change with deltas), and what a submit event brings back, read into typed answers. |
| [`hottyedit`](docs/api/hottyedit.md) | Package hottyedit edits a text field as a hotty host edits one (SPEC §10.2), for a program that draws its fields in cells: the same actions, the same words and lines, the same caret. |
| [`hottytea`](docs/api/hottytea.md) | Package hottytea is hotty for a full-screen Bubble Tea program: it finds out whether the terminal is a hotty host, keeps the program's surfaces on screen as its frame changes, and turns what the host sends into messages. |
| [`hottyterm`](docs/api/hottyterm.md) | Package hottyterm is hotty for a program that is not a full-screen Bubble Tea program: a command that prints documents and exits, one that asks a question, a chart that streams. |
| [`hottytest`](docs/api/hottytest.md) | Package hottytest is a hotty host that runs inside a test. |
| [`hottyvt`](docs/api/hottyvt.md) | Package hottyvt shows a terminal's screen on a hotty surface: what a program would write to a terminal goes in, and HTML comes out, first as an element of a document and then as deltas for the rows that changed. |
| [`hottyvt/asciicast`](docs/api/hottyvt-asciicast.md) | Package asciicast reads terminal recordings in asciinema's asciicast format, versions 2 and 3: a header with the terminal's size, then what the recorded program wrote, each piece at the time it wrote it, with markers a recording may carry between them. |
| [`pace`](docs/api/pace.md) | Package pace paces a surface's frequent events by the program's answers, as a host does for a surface placed with pace=1 (SPEC §9.10). |
| [`series`](docs/api/series.md) | Package series reads numbers from a stream of text, as plotting tools such as youplot and asciigraph do: lines of numbers separated by spaces, tabs or commas, a column a series, and a first line with no numbers naming them. |
<!-- /docgen:packages -->

## Examples

Each example is a program for one use case. It works in a hotty host, in
any other terminal, and into a pipe, and its tests run it in each.

The examples are a module of their own (`examples/go.mod`), built against
the SDK beside them: what they import is never the SDK's dependency. Run one
from there:

```
cd examples
go run ./dashboard https://example.com
```

<!-- docgen:examples -->
| example | use case | what it shows |
| --- | --- | --- |
| [ask](examples/ask) | Ask asks for what a deploy needs with a form, and prints the answers as JSON for the script that ran it. | It shows a surface the program reads events from: the form is the program's while it asks, takes the keyboard, reports a submit, and shows what is wrong without a round trip per key; then a detached summary replaces it, so nothing is left that reports to the shell (SPEC §5.5, §10). |
| [card](examples/card) | Card prints the result of a deploy as a card that stays in the scrollback, as a box of text where the terminal is not a hotty host, and as one line of data into a pipe. | It shows the three renditions every hotty program has (SPEC §14): which one a run takes, and how each is made. |
| [dashboard](examples/dashboard) | Dashboard watches HTTP endpoints, full screen: whether each is up, and its latency charted as the probes come back. | It is a Bubble Tea program, and each endpoint is a card on a surface that hottytea keeps in place as the frame changes. |
| [hello](examples/hello) | Hello prints a line of HTML in the terminal, and a line of text where the terminal cannot show HTML. | It is the smallest hotty program: open the terminal, ask whether it is a host, print a document at the cursor, and read the host's replies before exiting, so that none is left for the shell. |
| [livechart](examples/livechart) | Livechart charts the numbers a command prints, live, below the command line, and leaves the chart in the scrollback when the command ends. | series.Parser reads the numbers: a column a series, named by a first line with no numbers, or with -key the number after KEY=. |
| [markdown](examples/markdown) | Markdown shows a Markdown file among a command's output, its images and tables included, and leaves it in the scrollback. | The SDK has no Markdown in it: the program renders with a Markdown library (goldmark) and sends the HTML, the way it would any other. |
| [progress](examples/progress) | Progress shows a task's progress as a bar that moves in place, and leaves its last state in the scrollback. | It shows the cheap way to change a surface many times a second: a custom property moves the bar (hotty.OpVar) and text ops change the labels (hotty.OpText), a few dozen bytes each, in one delta so the host shows them together (SPEC §6). |
| [replay](examples/replay) | Replay plays a terminal session back on a surface, at the size it was recorded and scaled to fit, and leaves its last frame in the scrollback. | It shows a terminal inside a document: hottyvt keeps a terminal emulator of the session's size, apart from the terminal the program runs in, and sends its screen as HTML, then a delta per row that changes, in synchronized output so the host shows each frame whole (SPEC §6). |
<!-- /docgen:examples -->

## Documentation

The API reference in [docs/api](docs/api) is written from the code by
`internal/docgen`: the doc comments, the Example functions, and the
examples' package comments. `make docs` writes it again, as does
`go generate ./...`. The tables above are written the same way, between
their markers; the rest of this file is not. CI fails when what is checked
in is not what `make docs` would write, and when an exported identifier has
no doc comment.

## Development

The toolchain is in `mise.toml`: run `mise install` first.

- `make check` is the gate: formatting, tidy modules, vet, a build with a
  32-bit int (TinyGo's wasm has one), staticcheck, the tests with the race
  detector, coverage, and the documentation being current, in every module.
- The modules build against each other as they are in the repository:
  each nested `go.mod` replaces the others with their directories. What a
  program that uses the SDK gets are the requirements between them, which
  `make pin REV=…` sets: before a release to a pushed commit, and for a
  release to its version (`make pin REV=v0.6.0`), committed and pushed.
  `make tag V=v0.6.0` then tags every module at that commit (`v0.6.0`,
  `hottyterm/v0.6.0`, …). It refuses unless the version's first two
  numbers are the hotty version (`hotty.Version`, the vectors'), the tree
  is clean and pushed, and every requirement between the modules names
  that version.
- `make cover` runs the tests with coverage, prints a table by package, and
  fails when a public package is under `COVER_MIN` (85%).
- `make docs` writes the documentation.
- `make vectors` copies the conformance vectors from a checkout of
  [neuroplastio/hotty](https://github.com/neuroplastio/hotty)
  (`HOTTY_DIR`, by default `../../hotty/main`).

Licensed under Apache-2.0.
