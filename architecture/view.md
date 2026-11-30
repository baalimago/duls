# View

How a run becomes the lines duls prints on a terminal: the phase line, the
strip, the columns, the marks, the footer, phase 3's sections, and the width
bounds.

Read this when: changing any line of the visual answer, adding a column, or
touching the width adaptation.

## Key files

| File | Purpose |
|------|---------|
| `internal/view/view.go` | `Renderer`, `Lines`, `Options` (`Style`, `Width`, `Bytes`, `Limit`, `Provisional`), `MinWidth`, `MaxWidth`, `rowIndent`, `displayRows`, `layoutOf`, `rowLine`, `totalsLine`, `typesLine`, `rolesLine`, `footerLines`, `footerParts`, `peek`, `strip`, `stripWidths`, `byteSize`, `siCount`, `mark`, `cut`, `pad`. |
| `internal/view/phases.go` | `PhaseLine`, `Phase`, `PhaseState` (`Waiting`, `Working`, `Done`, `Cut`, `Skipped`), `Clock`, `spinner`: the phase line. |
| `internal/view/content.go` | `Sections`, `Content`, `accountingLine`, `kindLine`, `bar`, `factsOf`, `hotLine`, `noteLine`: phase 3's sections. |
| `internal/app/live.go` | `live.phaseLine` and `live.answer`: the phases' clocks and the order of the answer's blocks. |
| `internal/plan/plan.go` | The `View`, `Entry`, `Item` and `Totals` values the renderer draws. |
| `internal/tui/style.go` | `Style`, `Dim`, `Bold`, `Segment`, and the depth the renderer paints at. |

## The answer

```text
  ✓ walk <0.1s   ✓ count <0.1s   ✓ inspect <0.1s
  ██████████████████████████████████████████████████░

  6 files · 718 B · 10 lines
  types  100% .md
  lines  100% docs
  entry       files   size  share largest inside, without a row of its own
  ■ README.md       -  700 B      - 1 line
  ■ meetings        3   12 B     2% a.md 3 · b.md 2 · c.md 1
  ■ people          2    6 B     1% ana.md 2 · ben.md 1

  inspected 6 of 6
  text      ████████████████████████ 100%      6  .md · 10 words
  hot  README.md 700 B · meetings/a.md 4 B · meetings/b.md 4 B (size)

  text             4  notes with no inbound link  meetings 3 · people 1
```

The first line is the phase line (below). Then comes the strip: `█` segments
that split the clamped width over the top-level and folded rows by their byte
totals, one palette colour per segment, and the folded segment dim. A blank
line follows it. The strip and its blank line appear only when the view has a
row whose bytes the strip can show, so a view without such a row goes from the
phase line straight to the totals line.

Then come the dimmed totals line, the type line when the walk counted a file,
the role line in an answer with a role to print, the dimmed header, and one
row per entry behind a `■` box in the entry's colour; the folded row's box is
dim. Every line except the strip starts with two spaces and ends without
trailing spaces. The header is a fixed sentence, cut to the width.

The type line names the share of each type as a percentage of the file count,
largest first, and counts the types that did not fit as `+N more`. A share
that rounds to zero prints `<1%`, never `0%`, since the type has files. A name with
no extension prints `(none)`. The line is cut with `…` like the peek column, so
a narrow terminal shows fewer types.

The role line starts with `lines` and names each role with more than zero
proven lines as its share of the proven line total, in the plan's order:
`lines  40% source · 30% test · 15% docs`. A share below one percent prints
`<1%`. Every share carries `~` when the line total is a lower bound. A role
with a file the count neither proved nor skipped prints `? <role>`, never a
zero; a role whose every file the policy skipped is left out. A provisional
view, the frame's, never draws the line. It is cut with `…` like the type line
([role.md](./role.md)).

A row's name is its path, indented two spaces per depth. A folded row's name is
`+N smaller`, N counting its named entries and the root's unnamed files
(`len(Folded) + More`, [plan.md](./plan.md)). A file row prints `-` in the
files and share columns and its line count in the peek column.

A value the run cannot prove carries a mark: `~` before a lower bound and `?`
where the value is unknown. A file the run did not measure shows `?`; it never
shows a zero. A directory child in the peek column carries `~` before its file
count when the walk has not finished its subtree. A refused directory proves
nothing about its subtree, so the file count, the byte total and every row above
it are lower bounds.

Sizes use SI units with one decimal and the `999_500` knee of the next unit.
With `--bytes` the renderer prints exact integers and no unit scaling.

File and line counts use SI units too: a count below 1000 prints as an integer
and above it with one decimal and a `k`, `M`, `G` prefix at the same knee. The
rule covers the totals line, the files column, the peek column and the footer
counts. `--bytes` does not touch a count.

## The phase line

The first line of the visual form names the phases this run reaches, in
order: walk (phase 1), count (phase 2), inspect (phase 3). The planner is not
a phase: it reads no file, takes no measurable time, and runs again for every
frame, so the phase line never names it. Each phase is in one state:

- waiting: a dim `· name`;
- working: a cyan braille spinner, the name, and its running time;
- done: a green `✓`, the name and its time, bright and bold for 300 ms after it
  finished (the frame's flash), then calm; the answer prints it calm;
- cut: a yellow `◐`, the name, its time, and `· limit 2s` for a deadline or
  `· interrupt`;
- skipped, in the answer only: a dim `– name` with no time, for a phase the
  run ended without, such as the count and inspect after a cut walk, or
  inspect after a cut count. A cut walk leaves the count nothing to do, so the
  count is never started and the answer's phase line agrees with the footer's
  `partial: walk`. A frame never shows it, because a waiting phase may still
  run.

A finished or cut phase shows the time from its start to the instant it
returned, locked then; the time is the phase's own, not the run's. A time
below 0.1 s prints `<0.1s`; above, it is rounded to the nearest tenth below
100 s (`3.2s`) and to the nearest second above (`1m40s`) (`Clock`).

The phases are joined by three spaces, then two when the line does not fit;
then finished phases drop their times and the separator becomes one space;
then the line is cut. Elapsed time appears on this line and nowhere else in
the visual form or the document.

## Phase 3's sections

`Sections` draws phase 3 below the view, after a blank line, when the pass
ran:

1. its accounting, dim: `inspected N of M`, then `unreadable`, `vanished` and
   `skipped dirs` when nonzero;
2. one bar per kind (at most 8, by bytes): the kind, the bar, the share of the
   walk's bytes, the files, then the first three extensions and the kind's
   headline facts (the dimensions, the zip's entries and unpacked bytes, the
   words and links, the Go modules and packages). The bar is the kind's
   inspected bytes over the walk's bytes in eighth blocks, one sixth of the
   width between 8 and 24 cells, so a bar only grows while the pass runs. It
   is painted in `Style.Accent`, one neutral hue, never a strip colour, so a
   bar is never read as an entry;
3. the hot line, once the ranking is known: `hot`, the top ranked files with
   their churn (git), their size (size) or alone (mtime), and the source,
   `(git, 8 commits)`, `(size)`, `(mtime)`, plus `git cut`, `git failed` or
   `git shallow` when a log fell back; files are dropped before the source;
4. after a blank line, at most 8 notes: the kind tag, the quantity (bytes or a
   count), what it is, and its two largest locations with `+N` for the rest.

Below 80 columns the extensions and the locations are dropped before anything
is cut. Below 60 columns a note also drops its kind tag and its quantity
column narrows to the widest quantity, so what it is still reads; only then
does the what column narrow to fit. `--bytes` prints every size as an
exact integer here too.

## Columns and width

The width is clamped to `[MinWidth, MaxWidth]`, that is 40 to 150 columns. A
stream that reports no width gets 150.

Every width is a display width, `tui.Cells` ([tui.md](./tui.md)): a CJK
rune or an emoji takes two columns, a combining mark none. The fixed columns
are 6 cells each for files, size and share, plus four spaces — two of the row
margin `rowIndent` and the box with its space. The name column takes the
longest name plus one cell, bounded so the peek column keeps at least 8 cells.
The peek column takes the rest.

`cut` shortens a string to its display width and ends it with `…`; a wide rune
that would straddle the edge is left out, so the result may be one column
short. Measure before you paint: every width is counted on unpainted text, so
escape bytes never count as columns.

## The footer

The footer is dimmed text after the rows. It appears when the view is partial,
when records were reused, when an exclude pattern was given, or when any
skipped, unknown, unreadable, refused-directory or other-filesystem count is
nonzero. It states:

- `partial: <phase> deadline <limit>` when a deadline stopped a phase, naming
  the walk or the count that stopped and the limit it obeyed, and
  `partial: <phase> interrupt` when an interrupt stopped it.
- `not scanned N` when the count never dispatched a file, that is
  `Files − Measured − Skipped − Unknown`. It is zero after a completed count,
  and a cut run prints it whenever the count stopped on the walk's own
  deadline: those are files the walk proved and the count never opened. It is
  never a count of what a cut walk left unseen, because no phase can name the
  files an open frontier holds; the `partial:` part states that limit.
- `skipped N`, `unknown N`, `unreadable N` for the accounting, and
  `changed dirs N` for the directories the count found changed since the
  walk, whose files are in `unknown`.
- `unreadable dirs N` for the directories the walk could not list.
- `io errors N` for the entries the run skipped for an I/O error (`EIO`, a
  failing disk), apart from the permission counts; while it is above zero the
  file, byte and line totals print `~`.
- `other filesystems N` for the directories the walk left because another
  filesystem is mounted there.
- `excluded N` for the directories and regular files the exclude patterns left
  out. It is printed whenever a pattern was given, `excluded 0` included, so a
  pattern that matched nothing is visible.
- `filesystem X used of Y` for the device that holds the root, when the plan
  carries it. It is the quantity `df` prints, so it explains the difference
  between the rows and what the device allocates: refused directories, mounts
  the walk left, files the root may not read, and the space no name holds any
  more. The rows are a part of it, never another quantity beside it.
- `cache reused` when stored facts were used.

It never prints elapsed time or a record's age. A footer that does not fit the
width continues on the next line, so no count is hidden at 40 columns.

With `Options.Provisional` set — the frame's case — the line total is marked a
lower bound and no footer is printed, because a run that is still counting
proves nothing final. The answer clears it.

## Gotchas

- The strip is the only line that fills the width exactly; every other line is
  at most the width.
- The live frame draws the phase line, a provisional view and phase 3's
  sections from the pass's live facts, without the hot line, which needs the
  join ([frame.md](./frame.md)).
- An empty view renders the phase line, the totals line and the header, and no
  rows. No entry carries bytes, so no strip is drawn.
- The renderer bounds display cells by `tui.Cells`. A terminal that draws a
  rune at another width than Unicode's table says (an emoji ZWJ sequence as
  one glyph, an Ambiguous rune as two in a CJK locale) disagrees with the
  layout ([tui.md](./tui.md)).
- A row's colour comes from the entry, not from the row index, so a frame and
  the final view agree on every colour.
- The renderer always paints. Its only consumer is the visual form: a stream
  that is not a terminal gets the agent document instead, so no line of this
  file ever reaches a pipe.

## Related

- [plan.md](./plan.md): where entries, shares and marks come from.
- [agent.md](./agent.md): the same facts as the document a pipe gets.
- [tui.md](./tui.md): the form gate, the palette and the width source.
- [frame.md](./frame.md): how the report is drawn while the run works.
- [inspect.md](./inspect.md), [activity.md](./activity.md): the facts the
  sections draw.
- [frame.md](./frame.md): the same renderer, drawn while the run continues.
