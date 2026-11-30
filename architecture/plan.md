# Plan

How a walk's fact set and a count's proof become the rows of the view: the
byte-first ordering, the promotion of large subdirectories, the folding of
small top-level entries, the peek column, and the bounds.

Read this when: changing what the view counts, how rows are chosen or
ordered, or how shares and the peek column are computed.

## Key files

| File | Purpose |
|------|---------|
| `internal/plan/plan.go` | `Planner`, `Plan`, `View`, `Entry`, `Item`, `Totals`, `TypeShare`, `RoleShare`, `roleShares`, `Measured`, `Kind`, `Entries`, `Children`, `Palette`, `Share`, `tree`, `tree.unnamed`, `foldedEntry`, `row`, `group`, `totals`. |
| `internal/scan/walk.go` | `Snapshot`, `Dir`, `Child`, `Stop`: the facts the planner reads. |
| `internal/measure/measure.go` | `Result`, which the caller maps to `Measured`. |
| `internal/app/run.go` | The one caller: it maps `Snapshot` and `Result` to `Plan`. |

## Flow

```text
Plan(snapshot, measured)
  totals            files, bytes, lines, declared completeness, footer counts
  tree              one node per directory the walk reported
  groups            the root's directories and its named files
  unnamed           the root's other files: its totals less its directories'
                    and its named files', counted and summed, never named
  sort              bytes descending, then name
  fold              keep the first 7 when there are more than 8 groups or
                    any unnamed file, fold the rest and the unnamed files
  promote           a directory with 2 or more files becomes a row while a slot
                    remains, largest first, after its parent
  entry()           a row per group: name, path, files, bytes, exactness,
                    share, the six largest children, the count of the rest,
                    the colour
  |
  View{Totals, Entries}
```

## Ordering

Rows are ordered by bytes, never by lines. A directory's size is the byte
total its subtree holds; a file's size is its own `st_size`. Ties break by
name, so the order is total and the view is deterministic.

`Share` is the rounded percentage of the view's bytes:
`(200*part + whole) / (2*whole)`, and 0 when the whole is not positive. It
renders `<1%` when it rounds to zero. The function `plan.Share` is the one
rounding; the encoder applies it to phase 3's kind shares too.

## Promotion and folding

A view has 8 row slots. The root's largest entries fill them first, largest
first. When the root has more than 8 entries, the first 7 become rows and the
rest fold into one `Folded` row, which names them in their sorted order, sums
their files and bytes, and renders `+N smaller`.

The walk names only a directory's 6 largest children (`Dir.Kids`, Walk.5), so
the root's own files beyond them have no name: only their count and bytes are
known, as the root's totals less its directories' totals and its named
files. They always fold: the `Folded` row counts them in `More`, adds their
files and bytes, and its `+N smaller` counts them with the named entries (N =
`len(Folded) + More`). A root with such files therefore always has a
`Folded` row, which takes the eighth slot from promotion. Every file and byte
of the totals is in a top-level row (a file row stands for one file) or the
folded one, so the top-level rows sum to `Totals.Files` and `Totals.Bytes`.
The unnamed files make the folded row a lower bound while the root's own
listing is open (a frontier at the root).

A promoted row needs no such remainder: it is a directory row, whose files
and bytes are its subtree's totals, and its children that do not fit in its 6
named ones are counted in `More` and render `+N more`. Only the root's level
is split into rows, so only the root's unnamed files needed a home.

A directory with 2 or more files and no row of its own is promoted into a
free slot, largest first, placed after its parent's subtree. A promoted row
is indented two spaces per path element. Promotion repeats until no slot
remains or no such directory is left.

The bounds are constants: at most 8 rows, at most 6 children per row, and at
most 6 file types. No flag changes them.

## The peek column

A directory row lists up to 6 children that have no row of their own: a
directory with its file count, a file with its line count. The rest become
`More` and render as `+N more`.

A child's line count comes from `Measured.Lines`, which the count fills only
for the files the peek column can show. A child the run did not measure
carries `-1` and renders `?`.

A subtree that the walk did not finish is not exact: its row lists the children
the walk has proved so far, and a directory child whose file count is a lower
bound carries `Exact` false. The row's bytes are a lower bound too. A folded row
is a lower bound when one of the entries it stands for is.

## Totals

`Totals.Files`, `Bytes` and `Lines` come from the snapshot and the count.
`BytesExact` is false when the walk stopped, a refused directory left a
subtree open, another filesystem was left unentered, or the walk could not read
a file's size: the byte total then omits a file the run counted. `LinesExact` is
false when any file is unknown or unreadable, when either phase stopped, or when
a directory was refused or a filesystem was left unentered.

`Totals.Stopped` and `Totals.StoppedPhase` name the phase that stopped: the
walk when the snapshot stopped, the count when only the count did. A refusal
stops nothing, and neither does a mounted filesystem, so neither is a stop:
they are counted in `UnreadableDirs` and in `OtherFilesystems`.

`Totals.Filesystem` is the device that holds the root, stated under the same
condition as the lower bounds: the device allocates what the run could not
reach, so a reader that sees the device's used bytes beside a lower-bound total
can see how much is missing. An exact run states no device. A run whose platform
cannot report the device states none either.

`Totals.Excluded` and `Totals.Exclude` carry the snapshot's exclusion count
and patterns. An exclusion is the user's choice, not a gap, so it never makes
`BytesExact` or `LinesExact` false and never states the device.

`Totals.Skipped`, `Unknown`, `Unreadable`, `UnreadableDirs`,
`OtherFilesystems`, `Excluded` and `Reused` are the footer's counts. The planner prints
nothing; the renderer decides the text.

`Totals.Types` holds at most 6 file types, largest by file count first, ties by
extension. `Share` is the rounded percentage of `Totals.Files`, the same
rounding the rows use. `TypesMore` counts the types that did not fit. An empty
census gives no types, so a view with no files has no type line.

`Totals.Roles` holds every role the walk counted a file in or the count
measured or skipped a file of. `Files` is the larger of the walk's role census
and the count's measured and skipped files, `Lines` the count's proven lines
for the role and -1 when it proved none, `Share` the rounded percentage of
`Totals.Lines`, 0 when `Lines` is -1, and `Skipped` the files the policy
skipped. The order is proven lines descending, then files descending, then
role order. Unlike the types, the roles are not bounded: there are seven.
([role.md](./role.md))

## Gotchas

- A file row reports `Files == 0`; its bytes are its own, so it is always exact.
  It stands for one file when the rows are summed, and a folded file counts
  one file in the folded row's `Files`.
  A directory row reports its subtree's files, bytes and share, and is a lower
  bound while its subtree is open.
- A share never exceeds 100 %: the walk folds the files it counted in an
  unfinished subtree into its ancestors, so no row outweighs the totals.
- `Entry.Lines` is `-1` unless the count proved a value for that exact path.
- `Item.Exact` is false only for a directory child of an unfinished subtree: a
  file item states its own bytes, so it is always exact.
- Promotion competes for the same 8 slots as the top level: a promoted row can
  push a smaller top-level entry into the folded row.
- `Color` derives from the top-level ancestor's path, not from the row order,
  so a row keeps its colour while the order changes between frames.
- `Entry.Depth` counts path elements; the root's rows are depth 0.
- `Entry.Path` is the row's slash-separated path below the root, so a promoted
  row is `meetings/autumn`. A Folded row has none: it stands for several
  top-level entries, which it keeps in `Folded`, and for `More` unnamed root
  files.
- The planner renders no text. `+N smaller`, `+N more` and the marks are the
  renderer's, and the agent document composes its own folded name.

## Related

- [scan.md](./scan.md): the facts the planner reads.
- [measure.md](./measure.md): the line counts and the accounting.
- [view.md](./view.md): how rows become lines.
