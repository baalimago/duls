# Testing

The two test layers, the strict gate, and what each layer is allowed to prove.

Read this when: adding a feature, writing a scenario, or changing the gate.

## Key files

| File | Purpose |
|------|---------|
| `Makefile` | `lint`, `test`, `qa`: the one Go test command. |
| `internal/scan/walk_test.go` | Phase 1: schedule independence, DirSeq, no open, deadline, interrupt, the stop's cause, permission (a listing or a child stat refused), a stat failure that ends the walk (ENAMETOOLONG), an injected `EIO` skipped and counted below the root and a failure at the root, joins, kids, presets, progress. |
| `internal/scan/exclude_test.go` | Exclude patterns: refusal with its index, the path-and-suffix rule, the zero value, walk counting and check order, and a benchmark. |
| `internal/scan/exclude_internal_test.go` | The fnmatch table recorded from glibc, the POSIX classes, each fast path against every suffix, and every refusal reason. |
| `internal/measure/measure_test.go` | Phase 2: dispatch order, policy, proof, accounting, deadline, progress, the store seam, a file swapped at open, an injected `EIO` at open as an unknown I/O error, a deadline spent at a chosen point (a trigger context whose `AfterFunc` ends the count's context in the same call), directories gone, swapped for a file or a FIFO, refused or changed since the walk as counted facts. |
| `internal/inspect/inspect_test.go` | Phase 3: every kind's facts, duplicates and notes, worker-count independence, the walk's filters, the large cap and `unhashed`, I/O failures as facts (`EIO` in `IOErrors`, any other in `Unreadable`), hard links, a directory swapped or changed since the walk, a FIFO swap, a root that is gone, the bounds, a cut after every fold, interrupt, joins. |
| `internal/inspect/sniff_internal_test.go` | `contentOf` against `net/http.DetectContentType` over a fixed corpus of more than 6000 heads (every signature as it is, after whitespace, in another case, cut short, changed, with text, binary and tag tails; mp4 boxes; random heads): the port decides every class the way net/http does. Only the test links `net/http`. |
| `internal/inspect/kind_internal_test.go`, `text_internal_test.go` | The sniff table, the names, the markdown rules (destinations, tasks, fences, inline code, long lines), the link resolver inside the root, and the test pairing. |
| `internal/activity/*_internal_test.go` | The `-z` parser (spaces, unicode, tabs, newlines, binary files as unknown churn, bots, mass commits, an author that starts with the mark, SHA-1 and SHA-256 marks, bad output), every git status through a stand-in git, the invocation's flags and environment (`--no-lazy-fetch` before the subcommand, `--no-mailmap`, `GIT_ALLOW_PROTOCOL=none`), git's own cap, a prefix holding a newline, a cut git, and the ranking by churn, mtime and size with tests, anchors and bounds. |
| `internal/scan/open_unix_test.go` | `OpenRegular` against a symlink, a FIFO, a socket, a directory, `ENOTDIR` and a missing path; `Relist` against a directory swapped for a file, a symlink or a FIFO, removed, or changed, and an unchanged one. |
| `internal/role/role_test.go` | The role rules and their precedence, the names, and a benchmark of `Of`. |
| `internal/plan/plan_test.go` | The rows: folding, ordering, shares, promotion, marks, determinism, colours, role shares. |
| `internal/view/view_test.go` | The lines: the strip, the columns, width, columns aligned by display width with CJK, emoji and combining marks, marks, the type and role lines, the footer. |
| `internal/tui/cells_test.go` | `Cells` at exact widths: ASCII, CJK, fullwidth, Hangul, emoji, combining and enclosing marks, a ZWJ sequence, VS16, Ambiguous symbols, controls. |
| `internal/view/content_test.go` | Phase 3's sections pinned at 150, 80 and 40 columns, `-bytes`, the hot line per source, and the phase line in every state and width, with `Clock`. |
| `internal/agent/agent_test.go` | The document: the keys, the null values, the accounting, the folded row, the unknown kind, the `inspect` key and the phase that stopped. |
| `internal/frame/frame_test.go` | The live frame: trigger, interval, cost stretch, the cell-level repaint (spinner and digits alone, a cleared tail, cells placed by display width for CJK, emoji and combining marks, a width change rewriting the rest, a control rune rewritten whole), geometry when the block grows and shrinks, the size asked per frame and the compact request for an unknown height, the whole redraw after a resize, the ticker and its exit, erase ending with a clear below. |
| `internal/cache/cache_internal_test.go` | The store: 50 000 offered facts all persisted and read back by directory, witness and trust window (7 days on a fake clock), expired facts dropped before any eviction, a touch persisted and ranking a reused directory over a later-written one in the next process, the tail skipping a batch that would overfill its shard, an idle writer healing a shard over its cap, every shard within its cap plus one batch after a flood, a torn record and a bad checksum ignored and cut, a shard over 1 MiB evicted to 7/8 newest-first, a 20 000-file directory split into records under 64 KiB, a note whose links pass the record cap stored without its read facts and no record framed over it, offers never waiting on a stuck disk (the queue keeps its bound), the 1 s tail on a fake clock, idle compaction, the disabled store. |
| `internal/cache/resume_test.go` | Resume: a count and a phase 3 cut after their first directory, then a run that reuses every fact and reads only the rest (a resumed pass equals a fresh one); runs at `a/b` and `a/d`, then one at `a` that reads only `a/c`. |
| `internal/app/run_test.go` | The composition: a real directory, refusals, an interrupt rendered as a cut, the write failure, the visual and agent forms, phase 3 present and absent, the count skipped after a cut walk, an injected `EIO` below the root skipped with lower-bound marks and `ioErrors`, the answer laid out at the width it prints at, and a context that ended between the count and phase 3. |
| `internal/app/live_test.go` | The live report: the tree an observation carries, no footer, falling counters ignored, the phase line through every state with a fake clock, phase 3's facts in the frame, the count's result replacing its progress, the frame at the width asked, and the compact frame. |
| `internal/app/options_test.go` | The environment lookup, stream fallbacks, seams. |
| `internal/cli/cli_test.go` | The router: help, version, bad flags, missing directory, streams, an interrupt as exit 0. |
| `cmd/duls/duls_test.go` | Parsing: flags after the path, `--`, one path, the flag values, the `-X` reader, and exclude failures. |
| `internal/tui/style_test.go` | The palette, the depth, and the form gate. |
| `internal/tui/style_pty_linux_test.go` | The terminal gate and width on a pseudo-terminal. |
| `internal/integrationtest/itest` | The black-box toolkit: build once, run the real binary, the PTY runner, the two interrupt runners (`RunOnTTYInterrupted`, `RunInterrupted`), `RunOnTTYTyping`, which presses a key once the frame is live, `FakeGit`, a stand-in git first on PATH, `Layout` (the size view), `Report` (the whole report with the phase line's times masked by `ClockRE`), `AfterErase` and `EraseEnd`, which split a stream at the frame's final erase, `Screen`, a model terminal of a given height whose cursor starts on a given row, so a line feed on the bottom row scrolls, and `PhaseLines` and `FrameRows`, which replay a stream on a model terminal and return the phase line's states and every row a frame held; `Tree` and `Settled`, the trees `Main` writes while the binary builds and hands out once the store's settle window has passed; `Cut` and `Started`, a context a test ends itself and a FIFO a stand-in writes to when it starts; and `MainWithStandIn`, the `TestMain` of a unit package that runs a stand-in program. |
| `internal/integrationtest/cli` | The scenarios: the visual view, the agent document, roles, flags, exclude patterns, paths, the deadline, the store, the frame, phase 3, and the store beside release v0.1.1's files. |

## Layers

**Unit tests** cover pure functions and defensive branches: the walk's
schedule independence, the count's order and proof, the planner's rows, the
renderer's lines, the encoder's document, the frame's timing, the store's
windows, the router's branches. They use the injected seams: `Options.Form`,
`Options.Style` and `Options.Width` in `app`, `frame.Options.Now`, and
`measure.Options.Open`.

**Black-box scenarios** cover the behavioral contract of the binary. They
build the released command once in `itest.Main`, run it as a real process in a
temporary directory, and compare events in with events out. They are the spec
for the command surface, the streams, the exit codes, the visual layout, the
document, the store, and the frame. Where a scenario and prose disagree, the
scenario is the spec.

**The pseudo-terminal scenarios** prove the character-device branch end to
end: the form gate, the true-color palette, the width gate, `NO_COLOR`, and
the frame's erase. A host without `/dev/ptmx` skips them with a message naming
that capability. The real-repository activity scenario skips without git; no
other skip is legitimate.

**Waiting.** No test waits on a stretch of real time. An in-process test of
concurrent code runs in a `testing/synctest` bubble: fake time advances only
when every goroutine of the bubble is durably blocked, `synctest.Wait`
returns when they are, and the bubble fails a test that leaves a goroutine
blocked, which replaces a goroutine-count baseline. A cut that must land
mid-run goes through a seam (an `Lstat` or `Open` or a sink that holds a
worker past the cut in fake time, a trigger context the test fires), since
fake time does not move while a worker is in a syscall. A seam sleeps past
the cut rather than wait on the context's `Done`: a context closes its
`Done` before it cancels its children, so a seam woken by `Done` can run on
while the code's own derived context is still live. A sleeping sink in a
bubble holds a walk of one worker: the walk publishes under a mutex, which is
not durably blocking. A test that runs a real process, a black-box scenario
or a unit test with a stand-in git, cannot be bubbled: it waits on an
observable event instead, an open fd, a byte on a FIFO (`itest.Started`),
the first bytes of a stream, and cuts with a context it ends itself
(`itest.Cut`); any poll is at most 100 ms, and no real sleep is longer. The
one real timer left in unit tests is the activity reader's own cap, 50 ms,
which no event reaches. The store keeps only a fact whose witness is 2 s
old, by the newer of the file's mtime and ctime, and a ctime cannot be set
back, so a store scenario reads a tree `itest.Main` wrote while the binary
built: `itest.Settled` waits out what is left of the window in sleeps of at
most 100 ms, while the scenarios that need no settled tree run.

## The gate

`make test` runs:

```sh
go test -race -count=3 -timeout=30s -coverpkg=./... -coverprofile=.build/cover.out ./...
```

and fails below 70 % statement coverage. 90 % is preferred; the tree is at
about 90 % today.

`make lint` runs `gofumpt -l`, `go vet`, `staticcheck`, and `go fix -diff`,
and fails on any output. `make qa` is both.

Do not weaken `-race`, `-count`, or `-timeout`. Do not add a build tag, an
environment variable, or a flag that hides a subset of the suite.

## Pipeline

`.github/workflows/validate.yml` calls the shared
`baalimago/simple-go-pipeline` validate workflow at a pinned commit. The
caller supplies this repository's gate: a prerun step for `go vet` and
`go fix -diff`, the shared `gofumpt` and `staticcheck` steps, and
`test-command: make test`, so CI runs the same command as the developer. On
a push to `master` the workflow reads the profile and rewrites the
`Test coverage:` line in `README.md`; a pull request never writes.
`.github/workflows/release.yml` calls the shared release workflow on a semver
tag and injects the tag into `internal/app.Version`.

## Gotchas

- The scenario binary is built by `go build`, not by the test binary, so its
  output has no coverage instrument. Coverage comes from the unit tests; the
  scenarios protect behavior.
- `TestScenarioKeyPressedDuringTheFrameLeavesNoResidue` presses Enter once the
  frame is live and replays the stream on a 24-row screen whose cursor starts
  on the bottom row: an echoed line feed there scrolls the screen, and the
  frame's top line used to stay above the answer. It must end with one phase
  line.
- The frame paints when the walk begins, so the erase scenario needs only a
  small tree of 200 files. The deep one writes 24000 files so that one walker
  stays busy past a frame interval, and proves a frame draws a row marked `~`
  while the walk runs, read from a model terminal (`itest.FrameRows`) because
  a repaint writes only the cells that changed; without the walk's live tree no frame draws a row at
  all. A 300 ms deadline bounds the rest of its run, since phase 3 would
  otherwise open every file. Both run in parallel.
- The phase 3 deadline scenario writes 32 sparse PNGs of 63 MiB: the count
  skips them unopened, and phase 3 must hash 2 GiB, so a 250 ms deadline cuts
  phase 3 and never the walk or the count. Sparse files cost no disk.
- `TestTailReturnsByItsBudget` measures the store's tail on the bubble's fake
  clock: a stuck writer holds `Finish` exactly its 1 s budget, and a drained
  one not at all. On real time the budget could only be raced; the fake clock
  also found that a spent budget waited again on its one-shot timer for a
  writer stuck in an append.
- `TestInspectCutAtAnyFoldIsConsistent` spends the deadline from the sink at
  each observation, with a clock that moves a second per reading so every
  fold publishes; the context is a test type whose `Err` turns into
  `DeadlineExceeded` on demand.
- `TestScenarioActivityReadsARealRepository` is the one test that needs the
  real git. It skips with `git is required: <cause>` when
  `exec.LookPath("git")` fails, the second capability skip beside the
  pseudo-terminal one. It builds a small repository in a temporary directory
  with the real git, with no user or system configuration, then sets traps (an
  external diff, a textconv driver, an fsmonitor, a pager, a signature
  program) and proves none runs. The other activity scenarios put
  `itest.FakeGit` first on PATH, so every byte git prints is canned, and they
  never skip.
- A stand-in git is written once, before any test runs (`itest.Main`, and
  `itest.MainWithStandIn` in the activity package's `TestMain`): executing a
  file that a parallel test still holds open for writing fails with
  `ETXTBSY`.
- A visual answer opens with the phase line, whose times change from run to
  run. `itest.Report` masks them as `#s`, so `TestScenarioOutlineOfATree` pins
  the whole report at 150 columns; `itest.Layout` cuts the size view out of it
  for the scenarios that assert only that. The outline fixture sets one mtime
  on every file, so its hot line ranks by size on any machine.
- A repaint writes only the cells that changed, so no captured line holds a
  whole frame. `TestScenarioPhaseLineShowsTheRunProgress` replays the stream
  on a model terminal (`itest.PhaseLines`) to read each state the phase line
  went through: the walk working first, phase 3 working after the count (two
  sparse 512 MiB PNGs keep it hashing past a tick), every phase checked last.
- The interrupt scenarios send a real SIGINT at a proven moment, never after a
  sleep. Both runners, `RunOnTTYInterrupted` on a terminal and
  `RunInterrupted` on a pipe, signal once `/proc/<pid>/fd` shows a regular
  fixture file open. The walk opens no file, so that proves a later phase
  runs; the first frame does not, since it is drawn while the walk runs, and
  a signal sent on it could cut the walk. Two sparse 4 GiB files keep the count (`.txt`,
  `-t 0 -m 0`, about half a second at memory speed) or phase 3 (`.png`, two
  sha256 sums of 4 GiB) busy far longer than the signal takes to land. A
  second SIGINT has no scenario: it races the end of the run.
- The store scenarios need settled witnesses, so they read trees
  `itest.Main` wrote (`outline`, and `outline-store-inside`, whose store lies
  under its root). A scenario only reads a tree, with its own store; one that
  writes into its tree marks it `Written`, and `Main` then writes one copy
  per `-count` run, each `Settled` call taking the next.
- A scenario that compares two or more views disables the store with `-r 0`.
  A slow run can make a fresh witness older than the 2 s settle window, so
  the first run stores facts and the next run adds `cache reused`.
- A PTY test must disable `OPOST` on the slave and drain the master
  concurrently with `Wait`, or the capture either gains `\r` bytes or
  deadlocks on a full buffer.
- `t.Parallel` is used throughout. A test that changes the process
  environment, the working directory, or a package variable must not run in
  parallel; duls injects every seam, so no test needs to.
- The integration package's working directory is its own package directory.
  `itest.repoRoot` walks up from its source file, not from the process working
  directory.

## Related

- [view.md](./view.md): the layout the scenarios pin.
- [tui.md](./tui.md): the seams and the terminal gate.
- [frame.md](./frame.md): the animation the PTY scenario proves.
