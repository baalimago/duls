# AGENTS.md — duls

Kind of like `ls`, kind of like `du`. Not like one, not like the other.

## Architecture docs

`architecture/` holds one doc per concern: the overview, the CLI, the scan,
measurement, the planner, the rendered view, the frame, the cache, the
terminal presentation, errors, and testing. Start at
[architecture/README.md](architecture/README.md). It indexes every doc with a
one-line summary and suggests a reading order per task. Open the doc for your
concern before scanning the code; it lists the files and symbols to read.

Keep them true. The docs are only useful if an agent can trust them without
re-checking the code:

- A change that alters behavior, a flow, a file's role, a public name, a
  flag, an error message, an exit code, an invariant, or a rule described in
  an architecture doc updates that doc in the same commit.
- A new subsystem gets a new `architecture/<concern>.md` in the same shape
  (intro with "Read this when", Key files, Flow, Behavior, Gotchas, Related)
  and a line in `architecture/README.md`. A removed or renamed file or symbol
  is removed or renamed in every doc that cites it.
- Code comments cite a doc by path (`architecture/plan.md`), never by
  section number or line number.
- Cite files and symbols, never line numbers. Describe only what the code
  does; plans go in worklogs or issues.
- If a doc disagrees with the code, the code wins: fix the doc in your
  change, or say so if you cannot.

## Architecture

duls prints the size view of a directory: the view slivingdoc prints when an
initial pull materializes a notebook into an empty directory, plus a line that
splits the lines by role. It walks one
directory without reading content, counts the lines of the files the view
can show, builds an outline of the largest entries, and answers a colour
terminal with the visual view and a pipe with a JSON document. The document
also carries phase 3: measured facts read from file content (kinds, per-kind
facts, exact duplicates, notes) inside the same deadline. It has no
server, no network, and no configuration file of its own; it reads the
pattern files `-X` names. The only state beyond the directory it reads is a
cache of proven facts: line counts and phase 3's per-file facts.

The contract is split by concern under [`architecture/`](architecture/README.md).
Two forms share one set of facts. **Visual** is what a person at a colour
terminal reads: a coloured strip, a blank line, the dimmed header, and a boxed
row per entry. **Agent** is what a script reads: one JSON document of the
plan's facts, exact integers, null for a quantity the run did not prove, and
no escape byte. A pipe, a file, `/dev/null`, or a non-empty `NO_COLOR` gets the
document, and `-json` always does.

```text
                       duls [flags] [path]
                              |
                              v
+--------------------------------------------------------------+
|  main.go -> internal/cli                                     |
|  router: parse | help | version | one error line             |
+----------------------+---------------------------------------+
                       |
                       v
+--------------------------------------------------------------+
|  cmd/duls: Command, Parse, Run, Help; scan.NewExclude        |
+----------------------+---------------------------------------+
                       |
                       v
+--------------------------------------------------------------+
|  internal/app: resolve|walk|count|plan|inspect|answer|store  |
+------+----------------+-----------+----------+----------------+
       |                |           |          |
       v                v           v          v
+--------------+ +------------+ +----------+ +----------------+
| internal/scan| | internal/  | | internal/| | internal/view  |
| walk, hidden | | measure    | | plan     | | strip, columns,|
| rule, kids,  | | policy,    | | order,   | | marks, footer  |
| witness, dev | | proof,     | | promote, | |                |
|              | | accounting | | fold     | |                |
+--------------+ +-----+------+ +----------+ +----------------+
                       |
                       v
                 +------------+  +--------------+  +------------+  +--------------+
                 | internal/  |  | internal/    |  | internal/  |  | internal/    |
                 | cache      |  | frame        |  | tui        |  | agent        |
                 | shards,    |  | trigger,     |  | form gate, |  | document,    |
                 | witness,   |  | repaint,     |  | palette,   |  | keys, null,  |
                 | windows    |  | erase        |  | width      |  | accounting   |
                 +------------+  +--------------+  +------------+  +--------------+

                 +------------+  +--------------+
                 | internal/  |  | internal/    |  phase 3: orchestrator and
                 | role       |  | inspect      |  workers; kind, per-kind
                 | path rules |  | kinds, dups, |  facts, duplicates, notes;
                 +------------+  | notes        |  read by internal/agent
                                 +--------------+
                                 +--------------+
                                 | internal/    |  phase 3's second producer:
                                 | activity     |  git log, read-only, beside
                                 | git, ranking |  inspect; ranks at the join
                                 +--------------+

role.Of, a file's role from its path, is called by internal/scan,
internal/measure and internal/inspect.
```

Runtime layout:

```text
argv                 the process command line
stdout               the answer (visual view or JSON document), help, or the
                     version line
stderr               exactly one "error: <message>" line on failure
working directory    the default root; a relative path resolves against it
directory            regular files only; entries never a symlink; hidden
                     skipped unless --all; entries an exclude pattern
                     matches left out and counted; a root named through a
                     symlink is resolved
pattern files        -X FILE, read once during Parse; never written
```

### Package Map

```text
duls/
|-- main.go                  entry point: cli.Run over os.Args; SIGINT ends ctx
|-- cmd/duls/                the command: Command, Parse, Run, helpText
|-- internal/
|   |-- activity/            Read, Rank, Log, Result, Status, Source: phase 3's
|   |                        read-only git log and what is hot
|   |-- app/                 process body: Options, Run, Request, countSink,
|   |                        openStore, resolveRoot, content, writeAgent,
|   |                        Version
|   |-- agent/               Encode, Document, Totals, Accounting, entries,
|   |                        Inspect
|   |-- cache/               Open, Store, LinesIn, FactsIn, StoreFact, StoreFile,
|   |                        Finish, Close: the global fact store and its writer
|   |-- cli/                 the router: Run, withProcessEnv, the command view
|   |-- frame/               New, Rasterizer, Request, Start, Erase
|   |-- inspect/             Inspector, Inspect, Plan, Options, Result, Sink:
|   |                        phase 3, the content pass
|   |-- measure/             Counter, Count, Plan, Options, Result, Fact
|   |-- plan/                Planner, Plan, View, Entry, Totals, Measured
|   |-- role/                Of, Role, Count, Tally: a file's role from its path
|   |-- scan/                Walker, Walk, Snapshot, Dir, Sink, Preset, Exclude,
|   |                        OpenRegular
|   |-- tui/                 Form, DetectForm, Style, DepthOf, IsTerminal, Width,
|   |                        Height
|   |-- view/                Renderer, Lines, PhaseLine, Sections, Options
|   `-- integrationtest/
|       |-- itest/           the black-box toolkit: build once, run, PTY,
|       |                    interrupt runners, the stand-in for git,
|       |                    the settled trees
|       `-- cli/             the behavioral scenarios
|-- architecture/            one doc per concern; index in README.md
|-- img/                     the demo recording: tape, setup, fixture notebook, gif
`-- Makefile                 test / lint / fmt / build / qa / cover / clean
```

Interfaces belong to the package that consumes them. `internal/cli` owns its
`command` view (three calls). `internal/app` owns the `Options` stream,
environment, form, style, and width seams. `cmd/duls` compiles `scan.Exclude`
for the request. `internal/measure` consumes `scan.Dir` and `scan.Exclude` and
offers facts to `measure.Measured`, which `internal/cache` implements. `internal/scan`
and `internal/measure` both call `role.Of`. No package exists only to forward a function.

### Event Flow

```text
Public surface:  duls [flags] [path]
                 -a|--all  --all-types  -bytes  --exclude p  -X|--exclude-from f
                 -json  -m|--mode n  -r|--refresh d  -t|--timeout d
                 -h|--help  -v|--version

cli.Run
  withProcessEnv      nil Env becomes os.Environ()
  router.run
    command.Parse       flag runs interleaved with positionals; "--" ends flags
                        at most one positional, the path; reads the -X files
                        and compiles every exclude pattern (scan.NewExclude)
    command.Run         --version -> "duls <version>\n"
                        else app.Run

app.Run                 ctx ends on the deadline or the first SIGINT; either
                        cuts the running phase, and the answer states it
  resolveRoot          empty -> ".", relative -> cwd join, absolute -> clean,
                        EvalSymlinks so a linked root is walked as its target
  os.Stat              a missing path or a non-directory is an error
  scan.Preset          mode -> workers, read buffer, nice
  frame.New            enabled only for the visual form; its ticker repaints
                        the phase line every 100 ms until the erase
  cache.Open           disabled when the store cannot or must not exist
  scan.Walk            phase 1: readdir and lstat only; hidden skipped unless
                        --all; excluded entries left out and counted; regular
                        files only; another device left open; kids, totals,
                        frontier, the type and role census
  scan.FilesystemOf    the root's device: total, used and available bytes,
                        absent when the platform cannot report it
  measure.Count        phase 2: fixed order, policy, witness, proof, lines
                        per role
  plan.Plan            rows: byte order, promote, fold, peek, totals
  content              phase 3 when phases 1 and 2 finished, in both forms,
                        its producers joined; inspect.Inspect -> kinds,
                        facts, duplicates, notes (its sink feeds the frame);
                        activity.Read -> git log, read only; activity.Rank
                        at the join
  agent form           agent.Encode -> one JSON document
  visual form          the phase line, view.Lines (width clamp [40,150]) and
                        view.Sections, then frame.Erase before the first byte
                        of the answer
  io.WriteString       stdout; a write failure is an error
  store.Finish(1s)     after the answer: the writer's tail, and a failure is a
                        miss
```

## Startup Wiring (`main.go`)

`main.go` derives the run's context from SIGINT (`signal.NotifyContext`), and
after the first interrupt restores the default handling
(`context.AfterFunc(ctx, stop)`), so a second one kills the process at once.
SIGTERM is not handled. Then it makes one call: `os.Exit(cli.Run(ctx,
os.Args, app.Options{Stdout: os.Stdout, Stderr: os.Stderr}))`. The router owns
the command line:

1. **Fill the environment.** A nil `Options.Env` becomes `os.Environ()`, so
   the process and the form gate read the same variables. Tests pass their
   own.
2. **Parse.** `cmd/duls` parses flags and positionals in one pass that
   tolerates flags after the path and honours `--`. `-h` and `--help` become
   `flag.ErrHelp`; the router prints the help text on stdout and exits 0.
   `Parse` then reads each `-X` file and compiles every exclude pattern, so a
   pattern no path can match fails before the walk starts.
3. **Run.** `--version` prints `duls <version>` and exits 0. Otherwise
   `app.Run` resolves, inspects, scans, builds, and writes the answer.
4. **Report a failure.** Exactly one line on stderr, `error: <message>`, and
   exit 1. No stack trace, no log record, no second line.

`app.Version` is the one package-level variable; the others are read-only
lookup tables (`role`'s rule tables, `measure.deniedExtensions`, `view.units`,
`inspect`'s kind and unit names and `byExtension` and `officeExtensions`,
`scan`'s stop names, `activity`'s status, source and anchor names and its
`safety` flags).
The linker injects `app.Version` through
`-X github.com/baalimago/duls/internal/app.Version`; a development build
keeps `0.1.0-dev`. Every other dependency is injected.

## Integration Tests

Any new feature or behavior change starts by wrapping it in black-box
integration scenarios in `internal/integrationtest/`. The scenarios ARE the
feature's behavioral contract. Write them before or alongside the
implementation, never after.

The suite is a toolkit plus one concern package. `internal/integrationtest/itest`
is a real (non-test) package and the only shared surface: it builds the
binary once, runs it as a real process, sanitizes the environment, strips
ANSI escapes, and provides the pseudo-terminal runner on Linux. The scenario
package `cli` holds `_test.go` files only, one file per use case named
`<topic>_integrationtest_test.go`, plus its own `main_test.go` calling
`itest.Main`. A helper that more than one package needs goes into `itest`,
never into a scenario file that another package would have to import.

- **Black-box means events in → events out.** A scenario runs the real
  binary; it does not call an internal function.
- **Scenarios carry the spec so prose does not have to.** Where prose and a
  passing scenario disagree, the scenario is the spec.
- **Unit tests cover what scenarios cannot reach cheaply** — pure functions,
  defensive branches, the layout at an exact width and style. Do not
  duplicate full event chains at both levels.
- **When a feature breaks existing integration tests, update the tests to
  match the feature.** Scenarios encode current intended behavior, not frozen
  history. Before you rewrite an assertion, understand what it protected. If
  the breakage is a side effect rather than the feature's purpose, it is a
  regression finding, not a test to silence.

## Conventions

**Error wrapping.** `fmt.Errorf("package: what failed: %w", err)`. The package
name leads, and the operation follows. Wrap the cause with `%w`, not `%v`, so
callers can use `errors.Is`.

**Nothing is versioned before the first release.** The store stays
`duls/v1`, and a format change during development bumps no number. A stale
store is a miss, or is deleted by hand.

**Invariants that a change must not break.** These come from the accepted
architecture, and a change that touches one updates the matching doc under
`architecture/` in the same commit:

- The answer is a pure function of the facts and the completeness it declares:
  the same facts produce the same output on every platform. A run that reused
  stored facts says so, and a cut run is a declared partial view. The one
  exception is the visual form's phase line, which states each phase's
  elapsed time.
- A file's lines follow the LF rule: one per LF, plus the final run when the
  content does not end in LF; empty content has zero lines; a CR is part of
  its line.
- Phase 1 opens no file. A walk failure returns an error and no partial view,
  except for an I/O error (`EIO`, a failing disk) below the root: in every
  phase that entry is skipped and counted in one counter (`ioErrors`, `io
  errors N`), apart from permission refusals, and while it is above zero no
  total claims to be exact. The root failing stays an error. A
  permission-refused directory below the root is not a walk failure: it is a
  declared open subtree; a vanished entry, and a directory below the root that
  vanished or was swapped for a file or a symlink, is skipped. After the walk,
  the count and phase 3 list each directory again only while it is the one
  the walk listed (`scan.Relist`); one that is gone, refused, swapped or
  changed is a counted fact (`changedDirs`, `skippedDirs`), never an error.
- Size is bytes. Rows are ordered and shared by `st_size`, and a row's share is
  never a different quantity from its size column.
- No unknown cell and no false zero: a value the run cannot prove renders `?`
  or `~` in the visual form, is `null` or absent in the document, and is never
  a zero. A policy-skipped file leaves the line denominator and is counted in
  the output. A refused directory leaves its subtree open, so every total above
  it is a lower bound and the footer counts it.
- The footer and `accounting` are facts about this run: the phase that
  stopped and its cause (a deadline, with the limit it obeyed, or an
  interrupt), the counts, the exclusion patterns it obeyed,
  and the cache token. Never elapsed time, never an age: elapsed time appears
  only in the visual form's phase line. A run whose totals are lower bounds
  also states the root's device, the figure `df` prints, because the device
  allocates what the walk could not reach; an exact run states none.
- The agent document carries no escape sequence and every number in it is the
  plan's exact value; `-bytes` changes the visual form only. A non-terminal
  stream, a non-empty `NO_COLOR`, and `-json` all select it, and such a stream
  never gets a frame.
- The visual form adds presentation over the same facts: colour, the strip,
  its blank line, the boxes, and SI units. Its phase line adds the one fact the
  document does not carry: each phase's state and elapsed time.
- The walk never follows a symlink below the root and never opens a special
  file. A root named through a symlink is resolved. Hidden entries are
  skipped unless `--all` is set. Entries an exclude pattern matches are left
  out of both phases and counted; an exclusion is the user's choice, so it
  never lowers a total to a bound. A directory on another device than the
  root's is not entered, and the footer counts it.
- The bounds are constants: at most 8 entries, at most 6 largest children per
  entry. No flag changes them.
- The visual layout is, top to bottom: the phase line; the view slivingdoc
  prints for an initial pull plus the role line, which slivingdoc does not
  print; then, after a blank line, phase 3's sections (its accounting, at most
  8 kind bars in one neutral accent, never a row colour, the hot line, and
  after another blank line at most 8 notes). A scenario pins it at 150 columns
  with the phase line's times masked; the document carries the same facts.
- A file's role is a function of its path below the root alone, never of its
  content (architecture/role.md).
- The cache is derived state: deleting it changes only speed and the footer's
  cache token. A cache failure is a miss, never an error line or an exit code.
  A run never shows its store: a store inside the scanned root is left out of
  the walk, and a root inside the store disables the store. Every proven fact
  (line counts, phase 3's per-file facts) goes to a background writer as it
  is proven; offering never blocks the scan, and the writer yields to it.
  After the answer the run gives the writer at most 1 s, on every end, and
  what is not written is not cached. A reused fact matches its file's witness
  and is at most `--refresh` old, 7 days by default: the witness proves the
  file unchanged, the window only bounds how long. The store never exceeds
  256 MiB plus one 64 KiB batch per shard (architecture/cache.md).
- Any end of the run's context, a spent deadline or the first SIGINT, cuts the
  running phase through one code path (`scan.StopOf`): the run renders what is
  held, names the phase and the cause (`deadline` with its limit, or
  `interrupt`), and exits 0 with no error line. A second SIGINT kills the
  process. The frame is erased before the first byte of the answer, and the
  answer prints whole where the frame was; while the frame is live the
  terminal does not echo typed keys, so no key can move the screen under it; the frame's ticker goroutine has
  exited before `app.Run` returns, on every path. A frame taller than the
  terminal shrinks to the phase line, the strip and the totals.
- Every goroutine the walk, the count or phase 3 starts has exited before it
  returns, on success, on error, on deadline, and on interrupt.
- Phase 3 is measured only: it parses headers, counts, and hashes, with no
  model and no network. It reads content inside the root only: it lists
  through an `os.Root`, opens files with `scan.OpenRegular`, and stops a link
  check at the first symlink. It lists the walk's directories with the walk's
  filters, and only while a directory's witness still matches the walk's, so
  it never reads a file the walk did not count. It starts only when the walk
  and the count finished. A pass that never started adds nothing; a cut pass
  states the facts it folded whole. A failure in it is a counted fact, never
  an error, and its document is bounded (architecture/inspect.md).
- A function that returns an error never panics, and a failure is returned,
  never logged.
- duls runs one external program, `git`, read-only, and never lets a
  repository's configuration run a program: `rev-parse` and `log` with
  `--no-pager`, `--no-ext-diff`, `--no-textconv`, `--no-mailmap`,
  `core.fsmonitor=false`, `log.showSignature=false`, `GIT_OPTIONAL_LOCKS=0`,
  `GIT_TERMINAL_PROMPT=0`, and `GIT_ALLOW_PROTOCOL=none`, which refuses every
  transport, and so every lazy fetch, on every git since 2.6.1. The global
  `--no-lazy-fetch` and `GIT_NO_LAZY_FETCH=1` stop the fetch itself on git
  2.45 and later; an older git rejects the flag, which is `failed` and the
  fallback. git runs under its own cap, `Cap` (60 s), whatever the run's
  deadline. A git that is absent, refused, shallow, failed or cut is a stated
  fact and a fallback, never an error (architecture/activity.md).
- The MCP, storage, network, and configuration surfaces do not exist here.
  duls reads one directory, and the pattern files `-X` names, runs `git`
  read-only on it, and writes one view; a feature that needs more belongs in
  another tool.

**Exit codes.** The categories are stable API: 0 for a printed view, a declared
partial view (a deadline or an interrupt), help, and version; 1 for every
failure. Error text can change.
The exit code and the one-line stderr contract must not.

## Duplication policy

Duplication is not always a defect. `dupl -t 80` is a signal, not a verdict.
Use these principles to decide whether a reported clone needs fixing.

### Acceptable duplication (do not refactor)

- **Interface + fake mirroring.** A fake that mirrors an interface's method set
  is the proof that the contract is satisfiable.
- **Thin wrappers over a shared helper.** Several small functions that differ
  only in a key kind or namespace and all delegate to one implementation are
  the abstraction, not a clone.
- **Cross-package contract assertions.** The unit tests and the black-box
  scenarios assert the same view from opposite sides; merging them makes the
  black-box suite depend on a test helper of the package it observes from
  outside.
- **Test-setup boilerplate.** The per-test harness preamble (temp roots,
  fixtures, cleanup) is structural, not logical, duplication.
- **Table-driven test loops.** `for _, tt := range tests { t.Run(tt.name, …`
  is the idiom, not a clone.

### Actionable duplication (fix these)

- **Two or more functions or tests whose bodies differ only in parameterised
  values** (paths, error sentinels, input payloads, expected strings). Merge
  them into a table-driven test or extract a parameterised helper.
- **Production code where the same sequence of operations appears verbatim**
  with different call-site constants. Extract a function.
- **Identical setup + teardown across >3 tests in the same file.** Extract a
  test helper (`newTestXxx`) local to that file.

## Code style

- Encode any failure in expectation as an error. If `findData(path)` returns
  `(data, error)` and does not find data, that is an error. Encode why in the
  error. Same goes for any absence.
- Return types are self-describing. A bare `bool` or a naked `int` beside a
  value forces the meaning into a comment or into the call site's variable
  name — return a named type instead: an enum for a classification, a count
  for a quantity. If a return value needs a comment to explain it, it needs a
  type.
- Never "log error and return", always return the error. This leaves a much
  more testable solution.
- If in an async routine, create an error channel passed to the parent, who
  then is responsible to manage the error.
- Do not leave bloated redundant comments. Private functions rarely need any
  comments at all. Public functions should only describe non-intuitive
  functionality.
- Make all public functions intuitive via typed return values (including
  typed errors).
- No reusable component should ever log. Return data should be
  self-descriptive via errors and types, described above.
- If some piece of code is written twice, it should be abstracted.
- Never panic in a function which returns an error.
- Return an error on every failure except in utmost circumstances.
- Avoid package-level state, always inject dependencies.

## QA validation

Run `make qa`. It runs `lint` and `test`. Before signing off on ANY change,
every gate below must pass. Tool versions are pinned to the implementation
baseline; do not substitute `@latest`.

There is **one** Go test command. No target, build tag, environment variable,
or flag runs a subset of the suite.

In-process async tests run in a `testing/synctest` bubble with fake time and
no real sleep; a test that runs a real process waits on an observable event
(an open fd, a byte), and any poll is at most 100 ms
(architecture/testing.md).

| Tool        | Command                                                        |
| ----------- | -------------------------------------------------------------- |
| Format      | `go run mvdan.cc/gofumpt@v0.11.0 -w -l .`                      |
| Staticcheck | `go run honnef.co/go/tools/cmd/staticcheck@v0.7.0 ./...`       |
| Lint        | `go vet ./...`                                                 |
| Fix         | `go fix -diff ./...` (must print nothing)                      |
| Test        | `make test` (race, 3 counts, 30 s, coverage with a 70 % floor) |
| Dupl        | `go run github.com/mibk/dupl@v1.0.0 -t 80 .`                   |

The dupl check is a signal, not a verdict — see the Duplication policy above.

`make test` **MUST** pass unedited. The strictness is intentional: it produces
a highly testable, efficient system that follows strict inversion of control.
Do not modify the timeout, count, or race. Do not add test skips,
false-positive tests, or any other cheat. Instead, start testing early and
ensure that the test passes for each new modification.

A `testing.Short()` guard or a second "full gate" command is the same cheat
wearing a different hat: it advertises a fast path that hides coverage. The
only legitimate skip is a genuine platform capability the host cannot
provide, and it must name that capability. Two skips exist, and no other is
allowed: the pseudo-terminal scenarios skip with `a pseudo-terminal is
required: <cause>` when `/dev/ptmx` is absent, and
`TestScenarioActivityReadsARealRepository`, the one test that needs the real
git, skips with `git is required: <cause>` when `exec.LookPath("git")` fails.
The stand-in git scenarios never skip.

**Testing coverage** must stay above 70 %. 90 % is preferred; the tree is at
90 % today. `make cover` opens the profile from the last run.

[`architecture/testing.md`](architecture/testing.md) records the test layers,
the concurrency and timeout rationale, and the coverage measurement details.

**General programming guidelines:**

- Leave minimal comments, prefer pointing at documentation/architecture via
  fully descriptive links:
  `// Call does X (architecture/plan.md).`
