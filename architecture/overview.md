# Overview

duls prints the size view of a directory: the view slivingdoc prints when an
initial pull materializes a notebook into an empty directory, plus a line that
splits the lines by role. It walks one
directory without reading content, counts the lines of the files the view can
show, and answers a colour terminal with the visual view and a pipe with a
JSON document. A program's document also carries phase 3: measured facts read
from file content inside the same deadline. It has no server, no network, and
no configuration file of its own; it reads the pattern files `-X` names. The
only state outside the scanned directory is a cache of proven facts: line
counts and phase 3's per-file facts.

Read this when: changing the pipeline, adding a package, or checking an
invariant before a change.

## Key files

| File | Purpose |
|------|---------|
| `main.go` | The process entry point: `cli.Run` over `os.Args` and the process streams. |
| `internal/cli/cli.go` | `Run`, `withProcessEnv`, the `command` interface, and the `router` that turns one command line into one exit code. |
| `cmd/duls/duls.go` | The command: flags, help, the positional path, the `-X` files and `scan.NewExclude`, and the call into `app.Run`. |
| `internal/scan/exclude.go` | `Exclude`, `NewExclude`: the exclude patterns, compiled by `cmd/duls`, applied by the walk and the count. |
| `internal/app/run.go` | `Request`, `Run`, `resolveRoot`, `openStore`, `content`, `writeAgent`: resolve the directory, walk, count, inspect, encode or render, erase the frame, write, flush the store. |
| `internal/app/options.go` | `Options` (streams, environment, working directory, the form, style and width seams), `Abs`, `Out`, `ErrOut`, `EnvLookup`. |
| `internal/app/version.go` | `Version` and `VersionLine`. |
| `internal/scan/walk.go` | `Walker`, `Snapshot`, `Dir`, `Sink`: phase 1, the metadata walk. |
| `internal/measure/measure.go` | `Counter`, `Result`, `Fact`: phase 2, the line count. |
| `internal/role/role.go` | `Of`, `Role`, `Tally`: a file's role from its path, used by both phases. |
| `internal/inspect/inspect.go` | `Inspector`, `Result`: phase 3, the content pass ([inspect.md](./inspect.md)). |
| `internal/activity/git.go` | `Read`, `Log`, `Cap`: phase 3's read-only git log ([activity.md](./activity.md)). |
| `internal/activity/activity.go` | `Rank`, `Result`: phase 3's ranking ([activity.md](./activity.md)). |
| `internal/plan/plan.go` | `Planner`, `Plan`, `View`, `Entry`, `Totals`: the rows. |
| `internal/view/view.go` | `Renderer`, `Lines`: the lines of the visual form. |
| `internal/agent/agent.go` | `Encode`, `Document`: the JSON document of agent mode. |
| `internal/frame/frame.go` | `Rasterizer`: the live outline on a terminal. |
| `internal/cache/cache.go` | `Open`, `Store`: proven facts between runs, appended by a background writer ([cache.md](./cache.md)). |
| `internal/tui/style.go` | `Form`, `DetectForm`, `Style`, `DepthOf`, `IsTerminal`, `Width`, `Dim`, `Segment`. |

## Flow

```text
argv
  |
  v
main.go  os.Exit(cli.Run(ctx, os.Args, Options{Stdout, Stderr}))
  |
  v
internal/cli.Run
  withProcessEnv: a nil Env becomes os.Environ()
  router.run:
    command.Parse(args)      flags, --, one optional path, the -X files,
                             scan.NewExclude over every pattern
    command.Run(ctx)         version, or app.Run
  |
  v
internal/app.Run             ctx ends on the deadline or the first SIGINT
  resolveRoot                an absolute directory, resolved through a link
  os.Stat                    it must be a directory
  scan.Preset(mode)          workers and read buffer
  formOf                     -json, else the stream and NO_COLOR
  frame.New                  enabled only on the visual form; its ticker
                             moves the phase line every 100 ms
  cache.Open                 disabled when the store cannot or must not exist
  scan.Walk                  phase 1: enumerate and stat, no content; the
                             exclude patterns leave entries out and count them
  measure.Count              phase 2: count the admitted files, leaving out
                             what the patterns left out
  plan.Plan(snapshot, held)  the answer's rows
  content                    phase 3 when phases 1 and 2 finished, in both
                             forms: its producers run concurrently and are
                             joined; inspect.Inspect reads kinds, facts,
                             duplicates; activity.Read runs git read-only;
                             at the join activity.Rank ranks what is hot
  agent ?
    agent.Encode             the rows and phase 3 as one JSON document
    io.WriteString(stdout)   the document
  visual ?
    report.answer            the phase line, view.Lines, view.Sections
    frame.Erase              stops the ticker; before the first byte of the
                             answer
    io.WriteString(stdout)   the lines
  store.Finish(1 s)          after the answer: the writer's tail, silently
```

The deadline covers the walk, the count and phase 3. Rendering and the write
run after it. A store failure never changes the answer.

## Package map

```text
duls/
|-- main.go
|-- cmd/duls/                the command: flags, help, Parse, Run
|-- internal/
|   |-- activity/            phase 3: the read-only git log and what is hot
|   |-- agent/               the JSON document a program reads
|   |-- app/                 process body: Options, Run, Request, the composition
|   |-- cache/               the global fact store and its writer
|   |-- cli/                 the router: parsing, help, the one error line
|   |-- frame/               the live outline on a terminal
|   |-- inspect/             phase 3: kinds, per-kind facts, duplicates, notes
|   |-- measure/             phase 2: the line count, the policy, the proof
|   |-- plan/                the rows: ordering, promotion, folding, shares
|   |-- role/                a file's role from its path below the root
|   |-- scan/                phase 1: the parallel metadata walk, the exclude patterns
|   |-- tui/                 the form gate, palette, width
|   |-- view/                the lines: strip, columns, marks, footer
|   `-- integrationtest/
|       |-- itest/           the black-box toolkit: build once, run, PTY
|       `-- cli/             the behavioral scenarios
`-- architecture/
```

Interfaces belong to the package that consumes them. `internal/cli` owns its
three-call `command` view. `internal/app` owns the `Options` seams and joins
the phases. `cmd/duls` compiles `scan.Exclude`. `internal/measure` consumes
`scan.Dir` and `scan.Exclude` and offers facts to `cache`. `internal/cache` implements `measure.Measured` and `inspect.Remembered`. `internal/scan` and
`internal/measure` both call `role.Of`, so the census and the tally agree on
every file. `internal/inspect` consumes `scan.Dir` and `scan.Exclude` too, and
calls `role.Of` to split text into code and text; it owns its `Sink`.
`internal/activity` ranks over `inspect.Result.Files` and runs `git`.
`internal/agent` reads `inspect.Result` and `activity.Result`. No package exists
only to forward a function.

## Invariants

A change that touches one of these updates this doc and the matching doc in
the same commit.

- **The view is a pure function of the facts and its declared completeness.**
  A completed cold run is exact. A run that reused stored facts may report
  counts at most the trust window old, and its footer says so. A cut run is a
  declared partial view. The visual form's phase line is the one exception:
  it states each phase's elapsed time.
- **Size is bytes.** Rows are ordered and shared by `st_size`; files and lines
  are counts. A row's share is never a different quantity from its size.
- **No unknown cell and no false zero.** A value the run cannot prove renders
  `?` for unknown or `~` for a lower bound. A policy-skipped file leaves the
  line denominator, so the line total stays exact. A refused or vanished
  directory leaves its subtree open, and every total above it is a lower bound.
- **The footer is a fact about this run.** It names the phase that stopped
  and its cause, the limit a deadline set, the entries the exclude patterns
  left out when a pattern
  was given, and whether stored facts were reused. It never prints
  elapsed time or a fact's age. When the run's totals are lower bounds it also
  states the root's device usage, the figure `df` prints, so the space the run
  could not reach is declared rather than missing.
- **Two forms, one fact set.** A colour terminal gets the visual view. A
  pipe, a named file, `/dev/null`, a non-empty `NO_COLOR`, and `-json` get the
  agent document, which carries no escape sequence, and no such stream
  receives a frame.
- **The agent document states the facts.** Every number is the planner's own
  value, and `-bytes` never changes it. A quantity that does not belong to a
  row's kind, or that the run did not prove, has a null value or no key at
  all, never a zero.
- **The visual form adds presentation only.** Its colour, its strip, its
  blank line, its boxes, its SI units and its marks present the same facts, so
  the document's exact values are the reference behind every printed number.
  Its phase line adds the one fact the document does not carry: each phase's
  state and elapsed time.
- **A role is a function of the path.** A file's role is read from its path
  below the root alone, never from its content, so the walk applies it without
  opening a file and both phases agree on it. A file's kind is a second axis,
  read by phase 3 from its content ([inspect.md](./inspect.md)).
- **Phase 3 is measured, bounded and declared.** It reads content inside the
  root only, through an `os.Root` and `scan.OpenRegular`, after the count and
  inside the same deadline, and starts only when the walk and the count
  finished. A pass that never started adds nothing; a cut pass states the facts
  it folded whole and names `inspect` as the phase that stopped. It lists the
  walk's directories with the walk's filters and only while each directory's
  witness matches the walk's, so it never reads a file the walk did not count.
  A failure in it is a counted fact, never an error, and its document is a
  bounded summary.
- **git runs read-only and runs nothing else.** Phase 3's activity is the one
  external process: `git rev-parse` and `git log` in the root, with no pager,
  no external diff, no textconv, no fsmonitor, no signature program, no
  mailmap, no optional lock and no prompt, so a repository's configuration
  never runs a program. `GIT_ALLOW_PROTOCOL=none` refuses every transport on
  every git since 2.6.1, so a lazy fetch reaches no remote and runs no
  transport program; git 2.45 and later also get `--no-lazy-fetch` and
  `GIT_NO_LAZY_FETCH=1`, and an older git rejects that flag and falls back.
  git has its own cap, `Cap` (60 s), whatever the run's deadline, so a FIFO
  git opens cannot hold the run. A git that is absent, refused, shallow,
  failed, cut or capped is a stated status and a fallback ranking, never an
  error ([activity.md](./activity.md)).
- **Line fidelity.** One line per LF, plus the final run when the content does
  not end in LF; empty content has zero lines; a CR is part of its line.
- **The walk's reach.** The walk never follows a symlink below the root and
  never opens a special file. Only regular files count. Hidden entries are
  skipped unless `--all` is set. Directories and regular files an exclude
  pattern matches are left out of both phases and counted; an exclusion is the
  user's choice, so it never lowers a total to a bound. A root named through a
  symlink is resolved. A
  directory on another device than the root is not entered: another filesystem
  is mounted there, so it stays open, is counted in the footer, and makes every
  total above it a lower bound.
- **The cache is derived state.** Deleting the store changes only speed and
  the footer's cache token. Structure is always exact. Content is at most
  `--refresh` old (7 days by default; the witness proves a file unchanged), and only a proven fact is stored: the count's line counts
  and phase 3's per-file facts, appended by a background writer while the run
  works and given a 1 s tail after the answer ([cache.md](./cache.md)).
- **The tool never finds itself.** A run never shows its store: a store inside
  the scanned root stays open and the walk leaves its directory out, and a root
  inside the store's directory disables the store.
- **An ended context is not a failure.** A spent deadline and an interrupt
  stop the phase that runs and render what is held, its cause named
  (`deadline` with its limit, or `interrupt`), exit 0. A second interrupt
  kills the process. A failure never prints a partial view. A permission refusal below the
  root is not a failure: the run declares the open subtree and exits 0.
- **The frame never outlives the answer.** A frame is written only to a
  terminal, from the first observation and every 100 ms tick, at most once
  per 16 ms and never more often than one frame's drawing cost in five allows,
  and it rewrites only the cells that changed. It is erased before the first
  byte of the final view, which prints whole where the frame was, and its
  ticker goroutine has exited before `app.Run` returns. A frame taller than
  the terminal shrinks to the phase line, the strip and the totals, and the
  erase clears exactly the lines it drew.
- **The visual layout.** Top to bottom: the phase line; the strip, the
  totals, type, role and header lines, the rows and the footer; then, after a
  blank line, phase 3's sections: its accounting, at most 8 kind bars in one
  neutral accent, the hot line, and after another blank line at most 8 notes
  ([view.md](./view.md)).
- **The bounds are constants.** At most 8 rows and at most 6 children per row.
  No flag changes them.
- **Errors are returned, never logged, and never panic.** The one exception is
  the store: a cache read or write failure is a miss, never an error line.
- **Every goroutine is joined on a cooperative stop.** The walk, the count and
  phase 3 return only after their goroutines have exited, on success, on
  error, on deadline, and on interrupt.

## Related

- [scan.md](./scan.md): phase 1.
- [measure.md](./measure.md): phase 2.
- [inspect.md](./inspect.md): phase 3.
- [activity.md](./activity.md): phase 3's git log and what is hot.
- [plan.md](./plan.md): the rows.
- [view.md](./view.md): the lines.
- [agent.md](./agent.md): the document.
- [frame.md](./frame.md): the live outline.
- [cache.md](./cache.md): the store.
- [cli.md](./cli.md): the command surface.
- [errors.md](./errors.md): the one error line.
- [testing.md](./testing.md): the gates.
