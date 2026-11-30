# Frame

How a visual run draws its report while it works: the live model, the
trigger, the throttle, the ticker, the cell-level repaint, the size it follows,
the height fallback, and the one erase before the answer.

Read this when: changing the animation, the phase line's clock, the throttle,
or anything that writes to a terminal before the final view.

## Key files

| File | Purpose |
|------|---------|
| `internal/frame/frame.go` | `New`, `Options` (`Tick`, `Size`, `Lines`), `Rasterizer`, `Request`, `Start`, `Erase`, `due`, `frameDuty`, `paint`, `redraw`, `eraseSeq`. |
| `internal/frame/cells.go` | `cells`, `cell`, `repaint`, `changed`, `render`, `gapToMerge`: the cell-level diff of one line, placed by `tui.RuneCells`. |
| `internal/app/live.go` | `live`, `newLive`, `stage`, `begin`, `end`, `Publish`, `inspecting`, `count`, `phaseLine`, `lines`, `compact`, `answer`: the report the frame draws, and the final one. |
| `internal/app/run.go` | Builds the frame and the live model, starts the ticker, marks each phase's start and end, and erases the frame before the write. `countSink` adds the walk's files and directories to phase-2 progress. |
| `internal/view/phases.go` | `PhaseLine`, `Phase`, `PhaseState`, `Clock`: the phase line. |
| `internal/view/content.go` | `Sections`: phase 3's lines. |
| `internal/tui/style.go` | `Width`, `Height`: the terminal's columns and rows, 0 when unknown. |
| `internal/tui/cells.go` | `Cells`, `RuneCells`, `Control`: the display width the frame places cells by and the view lays columns out by ([tui.md](./tui.md)). |

## Flow

```text
app.Run (visual form)
  report = newLive(planner, renderer, opts, now, limit)
  raster = frame.New(Options{Out, Enabled, Trigger 0, Interval 16ms,
                             Tick 100ms, Size: Width and Height now, Now,
                             Lines: report.lines})
  defer raster.Erase()            the ticker and the frame never outlive Run
  raster.Start()                   ticker goroutine: Request every Tick
  report.begin(walk) ... end(walk) each phase's start and end, with its cause
  walk, count  -> report.Publish   (scan.Sink) the facts held; a falling
                                   counter is ignored; Request
  count returns -> report.count     the count's result: later frames plan with
                                   its lines, not its progress
  inspect      -> inspecting{}     (inspect.Sink) Progress.Facts; Request
  lines = report.answer(...)       phase line settled, view, sections, at the
                                   terminal's width when the answer prints
  raster.Erase()                   stop the ticker, join it, clear the block
                                   and the screen below it
  write lines                      the answer prints whole where it was

Request()
  disabled, failed, erased, not due   -> return
  columns, rows = Size()              asked on every request
  lines = Lines(rows-1, columns)      the report at that width, or its compact
                                      form; rows 0 (unknown) -> compact
  size changed since the last frame   -> write redraw(lines): up to the block's
                                      top, clear below, every line whole
  empty or equal to the frame on screen -> draw nothing
  write paint(last, lines)
  lastAt, lastCost                    the next frame waits five times this
```

## Behavior

A frame is written only for the visual form, that is, only on a colour
terminal. A `-json` run, a pipe, a file, `/dev/null`, and a non-empty
`NO_COLOR` all run without a frame, without a ticker and without a single
escape byte.

**One live frame for the whole report.** The frame draws what the answer will
be, as far as the run knows it: the phase line, the view of the facts held
(the walk's live tree, then its snapshot with the count's progress, then its
snapshot with the count's result once the count returns, so no row keeps a
`?` the count resolved), and phase 3's sections from the content pass's
`Progress.Facts`, the same
`derive` its result uses, so every frame is a correct partial view. The
ranking joins only at the end, so the live frame has no hot line. The live
view is provisional: lower-bound marks and no footer or role line.

**The phase line moves on its own.** `Start` runs a ticker goroutine that
requests a frame every `Tick` (100 ms), so the spinner and the running time
move while no observation arrives. The spinner frame is the working phase's
elapsed time in tenths. A finished phase is bright for 300 ms after its end,
then a calm `✓` ([view.md](./view.md)). `Erase` stops the ticker and waits for
its goroutine before it clears the block, and `app.Run` defers `Erase`, so the
goroutine has exited before `Run` returns on every path: an answer, a failure,
a deadline, an interrupt.

**Throttle.** The first frame may appear at once (the composition sets the
trigger to zero). Later frames need at least `Interval` (16 ms) since the last
one, and at least five times the last frame's cost: the time `Lines` took plus
the block it wrote. Observations and ticks only request; the throttle decides.

**Small updates.** A repaint moves the cursor once to the top of the block and
walks it line by line. An unchanged line is passed over with a cursor move. A
changed line is split into cells, each a visible rune with the zero-width
marks that follow it, its display width by `tui.RuneCells` (2 for an East
Asian wide or fullwidth rune or an emoji, 1 otherwise), and the colour codes in
force where it is drawn; the runs of cells that differ are rewritten from
their first display column (`\r` and a cursor-forward), each with its colour
codes, and runs separated by at most three unchanged cells are merged, because
the cursor move costs about as much. Once a cell of another width changes,
every later cell moves, so the run goes to the end of the line. A line
narrower than before clears its tail. So the phase line's repaint writes the
spinner cell and the clock's digits, and a growing count rewrites its digits.
A line with an escape other than a colour code, a control rune, or a
zero-width mark with no glyph before it is rewritten whole. New lines are
appended below the old block, and lines the new block no longer has are
cleared, with the cursor left below the new block.

**The size it follows.** `Request` asks `Options.Size` for the terminal's
columns and rows on every frame, and `Lines` draws the report at that width.
When either changed since the last frame, the rasterizer moves to the block's
top, clears from there to the end of the screen (`\x1b[J`), and draws every
line whole at the new size: after a resize no cell is where the diff believes
it is. The answer is laid out for the width the terminal has when it prints,
not the width the run began with.

**The height fallback.** The cursor cannot reach a row the terminal scrolled
into its scrollback, so a block must fit under it. `Options.Size` reports the
terminal's rows (`tui.Height`), and `Lines` gets rows-1; when the report is
taller, the live model returns the compact frame: the phase line, the strip
with its blank line, and the totals line, as much of it as fits. An unknown
height (0: no size, or a pseudo-terminal that reports 0x0) gets the compact
frame too, never the unbounded report. The full report prints at the end in
any case.

**The answer: erase, then print.** The last frame does not become the answer.
`Erase` clears the lines of the last frame, then the screen below the block's
top (`\x1b[J`), so an echo the terminal wrote below the block, such as the
`^C` of an interrupt or typed-ahead keys, does not stay inside the answer. The
answer prints whole from where the frame's block started: the phase line with
every flash settled, the view with its footer, and phase 3's sections. After
`Erase`, `Request` and `Start` write nothing and a second `Erase` writes
nothing.

**No echo while the frame is live.** The frame moves its cursor relative to
where it left it, so anything else that moves the cursor breaks it. A key
typed during the run is echoed by the terminal's line discipline: an Enter on
the bottom row writes a line feed that scrolls the whole screen up one row,
the next repaint lands one row low, and the frame's top line stays above the
answer. So the composition turns the terminal's echo off for the frame's life
(`tui.HoldEcho`, `ECHO` and `ECHONL`) and back on after the erase, before the
answer prints, and on every other path. Typed keys still reach the shell,
which shows them at its next prompt. A second Ctrl-C kills the process with
the echo off; bash and zsh restore the terminal for their next command.

**Monotone.** The live model ignores a walk or count observation whose file,
byte, line or directory counter is lower than the last one it took, so the
frame never moves backwards. Counters are cumulative per phase, so the
composition joins the count's counters to the walk's totals. Kind bars only
grow: a bar is the kind's inspected bytes over the walk's bytes.

A write failure disables the rasterizer for the rest of the run. It never
returns an error, never panics, and never retries.

## Gotchas

- A tree is built under the walk's aggregate lock, so a frame that draws pauses
  the walk's fold for the length of one snapshot. The ticker draws too, every
  100 ms at most, and the interval stretch keeps drawing to a fifth of the run.
- The first paint has no cursor movement: it draws the whole block. Every
  later paint starts with one cursor-up to the top of the block.
- A repaint relies on the terminal's colour state being reset at the end of
  every line, which every styled token does.
- The cell model and the view share one width, `tui.Cells`: East Asian Wide
  and Fullwidth by Unicode's table, which marks every default-emoji
  presentation wide; Ambiguous runes are one column, as outside a CJK locale.
  A terminal that draws an emoji ZWJ sequence or a flag as one glyph, or an
  Ambiguous rune two columns wide, disagrees with it, and its lines drift
  until the next redraw.
- A terminal that reflows its scrollback on resize (most do, by rewrapping
  long lines) can move the block's top before the next frame asks for the
  new size. The redraw clears from where the block's top was; rows the
  terminal already rewrapped above it cannot be reached, so a resize mid-run
  may leave stale frame lines in the scrollback. The answer itself prints
  whole and correct.
- The live model calls the walk's `Tree` and the pass's `Facts` while it holds
  its own lock; neither producer calls the sink while holding its lock, so the
  order is safe.
- `Options.Now` in `frame` and `app.Options.Now` are the test clocks. The
  ticker itself runs on the wall clock.

## Related

- [view.md](./view.md): the lines the frame draws, the phase line and the
  sections.
- [inspect.md](./inspect.md): the sink that carries phase 3's facts.
- [scan.md](./scan.md): the walk's progress.
- [measure.md](./measure.md): the count's progress.
- [tui.md](./tui.md): the terminal's width and height.
