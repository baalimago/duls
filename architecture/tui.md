# Terminal presentation

How a stream decides between the visual view and the agent document, what the
palette is, how the terminal's size is read, how wide a rune is drawn, and
which seams make the rendering testable without a terminal.

Read this when: adding a colour, a mark, or a style; changing the form gate; or
writing a test for the visual form.

## Key files

| File | Purpose |
|------|---------|
| `internal/tui/style.go` | `Form` (`Visual`, `Agent`), `DetectForm`, `Depth`, `Style`, `New`, `DepthOf`, `IsTerminal`, `Width`, `Height`, `Dim`, `Bold`, `Segment`, `Accent`, `Working`, `Done`, `Flash`, `Cut`, `segmentHues`. |
| `internal/tui/echo.go`, `echo_unix.go`, `echo_linux.go`, `echo_bsd.go`, `echo_other.go` | `HoldEcho`: the terminal's echo off while the frame is live. |
| `internal/tui/cells.go` | `Cells`, `RuneCells`, `Control`, `wide`: the display width of a string and of a rune, and the runes that cannot be placed cell by cell. |
| `internal/app/options.go` | `Options.Form`, `Options.Style`, `Options.Width`, `Options.Height` and `Options.Now`: the test seams, used when non-nil. |
| `internal/app/run.go` | It asks for the form and the depth of the stream the answer goes to, and the size on every frame and when the answer prints. |
| `internal/view/*.go`, `internal/frame/cells.go` | The consumers of `Cells` and `RuneCells`: every column, pad and cut of the view, and every cell of a repaint. |

## Flow

```text
app.Run
  form = opts.formOf(out, req.JSON)
    -json set                       -> Agent
    Options.Form != nil             -> Options.Form(out)
    else tui.DetectForm(out, EnvLookup(Env))
      NO_COLOR non-empty            -> Agent
      out is not a terminal         -> Agent
      otherwise                     -> Visual
  style = opts.styleOf()
    Options.Style != nil ? Options.Style() : tui.DepthOf(EnvLookup(Env))
      COLORTERM=truecolor | 24bit   -> Style, TrueColor
      otherwise                     -> Style, Basic
  width = opts.widthOf(out)           on every frame, and when the answer prints
    Options.Width != nil ? Options.Width(out) : tui.Width(out)
      no descriptor or no size      -> 0, which the renderer reads as 150
  height = opts.heightOf(out)         on every frame
    Options.Height != nil ? Options.Height(out) : tui.Height(out)
      no descriptor, no size, 0x0   -> 0, unknown: the compact frame
```

## Behavior

`DetectForm` chooses the answer's encoding. A colour terminal gets the visual
view, because that is what a person reads. A pipe, a file, `/dev/null`, and a
non-empty `NO_COLOR` get the agent document, because that is what a program
reads. `NO_COLOR` is honoured before the terminal gate, so piping the output of
a terminal process still gives the document when the variable is set.

**`-json` wins.** `Options.formOf` returns `Agent` for a `-json` run before it
asks the seam, the environment or the stream, so a program that asked for the
document always gets it. The seam is consulted next, and the stream last.

`IsTerminal` asks the terminal itself (`golang.org/x/term`) about the stream's
file descriptor. A pipe, a file, a buffer and `/dev/null` are not terminals; a
pseudo-terminal is. `Width` and `Height` ask the same descriptor for its
column and row counts (`term.GetSize`) and return 0 when it has none; a
pseudo-terminal nobody sized reports 0x0, which is the same unknown. They are
asked again on every frame, so the frame follows a resize, and once more when
the answer prints. The height bounds the live frame, never the answer
([frame.md](./frame.md)).

**Display width.** `Cells` is the one measure of how many columns a string
takes, and `RuneCells` of one rune: 0 for a control, a combining or enclosing
mark (Mn, Me, which includes the variation selectors), a zero-width space,
non-joiner or joiner, a word joiner and a BOM; 2 for an East Asian Wide (W) or
Fullwidth (F) rune; 1 for everything else, Ambiguous (A) runes included, as a
terminal outside a CJK locale draws them. Unicode's EastAsianWidth table marks
every rune whose default presentation is an emoji W, so emoji are 2. The view
pads, right-aligns and cuts by it, and a cut never splits a wide rune; the
frame places every repainted cell by it. `Control` names the C0 and C1
controls and DEL, which move the cursor or draw nothing, so the frame rewrites
a line holding one whole.

The W and F test is `golang.org/x/text/width`, not a table of our own: it is
generated from Unicode's EastAsianWidth.txt, so it is exact for every block
and stays current with an upgrade, where a hand-kept table drifts or rounds
whole blocks (U+1F321, a text-default thermometer, sits inside the pictograph
block but is one column). It comes from the Go project, like `x/sys` and
`x/term` beside it, and adds no third-party module. The zero-width classes
come from the standard library's `unicode` tables.

`DepthOf` reads `COLORTERM` and chooses the depth of a visual stream. It is the
only input to `New`, which returns a `Style` of that depth; the style has no
other mode, and a visual run is always styled.

The palette is slivingdoc's: the segment hues in 24-bit when `COLORTERM`
announces it, and their 16-colour codes otherwise. Beside them: `Accent`, the
one neutral hue of phase 3's kind bars, never a segment hue; and the phase
line's `Working` (cyan), `Done` (green), `Flash` (bright green, bold) and `Cut`
(yellow). Dim is `\x1b[2m`, bold is
`\x1b[1m`, and every styled token ends in `\x1b[0m`. An empty token stays
empty, so no method emits a bare reset.

The test seams are decisive: when `Options.Form`, `Options.Style` or
`Options.Width` is set, the stream is not consulted. `internal/app` tests use
them to prove the visual layout at an exact width; the black-box scenarios use
a real pseudo-terminal to prove the same gate end to end. The frame is enabled
only for the visual form, so the agent document never draws one.

`HoldEcho(out)` turns off the echo of typed keys on out's terminal while the
frame is live and returns the release that turns it back on, once; a stream
that is not a terminal, or whose echo is off already, is left alone. It uses
termios on Linux and the BSDs, macOS included, and holds nothing elsewhere
([frame.md](./frame.md)).

## Gotchas

- `NO_COLOR` on a terminal changes the form, not the colour: the answer
  becomes the agent document, which has no layout at all.
- `DetectForm` is called once per run. The form does not change while the
  answer is written.
- A pseudo-terminal's default post-processing rewrites LF to CRLF. A test
  that compares bytes must disable `OPOST` on the slave before the child
  starts.
- The runtime dependencies are the Go project's `golang.org/x/term`,
  `golang.org/x/sys` under it, and `golang.org/x/text` for the width table.
  The rest of the tool is the standard library.
- An emoji ZWJ sequence (`👨‍👩‍👧`) measures as its parts, 6 columns, and a
  flag as its two regional indicators, 2 each; a terminal that draws either as
  one glyph is narrower than the layout assumed. A symbol with text
  presentation by default stays 1 column even with VS16 (`✌️`), as `wcwidth`
  measures it.

## Related

- [view.md](./view.md): what a visual stream carries.
- [agent.md](./agent.md): what an agent stream carries.
- [testing.md](./testing.md): the pseudo-terminal scenarios.
