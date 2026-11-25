# Activity

Phase 3's second producer: what is hot in the tree. It reads the root's recent
history with a read-only `git log`, beside the content pass, and ranks the
files the pass listed by the lines recent commits changed. When git cannot
say, it ranks by mtime, or by size when the mtimes do not spread. Why git was
or was not used is a stated fact.

Read this when: changing the git invocation, what counts as activity, the
fallback, the anchors, the pool for phase 4 (judge), or the `inspect.activity` key.

## Key files

| File | Purpose |
|------|---------|
| `internal/activity/git.go` | `Read`, `Log`, `Options`, `Window`, `MassFiles`, `Cap`, `safety`, `run`, `cutOf`, `environ`: rev-parse, then the log streamed through the parser, under the run's context and git's own cap. |
| `internal/activity/parse.go` | `parse`, `mark`, `numstat`, `history`, `touch`, `keep`: the `-z` numstat parser, the commit mark, the bot and mass-commit rules. |
| `internal/activity/activity.go` | `Rank`, `Result`, `Ranked`, `Status`, `Source`, `TopFiles`, `TopAnchors`, `PoolFiles`, `SharedMtime`, `anchor`, `rootAnchors`, `docsDirs`: the ranking at the join. |
| `internal/inspect/inspect.go` | `File`, `Result.Files`: the listed files the ranking reads, with each Go test's source. |
| `internal/app/run.go` | `content`: starts `inspect.Inspect` and `activity.Read` with `wg.Go`, joins both, then calls `activity.Rank`. |
| `internal/agent/activity.go` | `Activity`, `ActiveFile`, `active`: the `inspect.activity` key. |

## Flow

```text
app.content(ctx, snapshot, view, inspect options, activity options)
  wg.Go: inspect.Inspect          the content pass; lists every file
  wg.Go: activity.Read            git, read-only, under ctx and Cap (60 s):
    exec.LookPath(git)              missing -> absent
    git rev-parse --is-inside-work-tree --is-shallow-repository --show-prefix
                                    "not a git repository" -> not-a-repo,
                                    shallow -> shallow, other failure -> failed
    git log --numstat -z ... -n 1000 -- .
      stdout -> parse                one NUL token at a time; one commit held
      ctx done -> kill, drop          cut, with the cause
      Cap spent -> kill, drop         cut, with no cause
      non-zero exit, bad output       failed
  wg.Wait                         both producers joined
  activity.Rank(log, inspect.Files)
    git ok and something changed  rank by churn
    else                          mtime, or size when mtimes do not spread
```

## The invocation

Every git call is

```text
git -C <root> --no-pager --no-lazy-fetch -c core.quotepath=off
    -c core.fsmonitor=false -c log.showSignature=false -c diff.relative=false
    -c color.ui=false <subcommand>
```

and the log is

```text
log --numstat -z --no-merges --no-renames --no-ext-diff --no-textconv
    --no-mailmap --no-color --diff-algorithm=myers --format=%x01%H%x00%an
    -n 1000 -- .
```

It runs with the run's environment minus the variables that point git at
another repository, change its language or pager, or loosen what this list
sets (`GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE`, `GIT_OBJECT_DIRECTORY`,
`GIT_ALTERNATE_OBJECT_DIRECTORIES`, `GIT_COMMON_DIR`, `GIT_NAMESPACE`,
`GIT_EXTERNAL_DIFF`, `GIT_PAGER`, `PAGER`, `LC_ALL`, `LANG`, `LANGUAGE`,
`GIT_ALLOW_PROTOCOL`, `GIT_NO_LAZY_FETCH`, `GIT_OPTIONAL_LOCKS`,
`GIT_TERMINAL_PROMPT`), plus `GIT_OPTIONAL_LOCKS=0`, `GIT_TERMINAL_PROMPT=0`,
`GIT_NO_LAZY_FETCH=1`, `GIT_ALLOW_PROTOCOL=none` and `LC_ALL=C`.

**No program a repository configures runs.** A tree may be untrusted, and its
`.git/config` can name programs. Each known vector is closed:

| Vector | Closed by |
|--------|-----------|
| `core.pager`, `pager.log` | `--no-pager` |
| `diff.external`, `GIT_EXTERNAL_DIFF` | `--no-ext-diff`, and the variable dropped |
| `diff.<driver>.textconv` | `--no-textconv` |
| `core.fsmonitor` (a hook program) | `-c core.fsmonitor=false` |
| `gpg.program` via `log.showSignature` | `-c log.showSignature=false`; the format asks for no signature |
| a promisor remote's lazy fetch, and with it any transport program (`ext::`, `core.sshCommand`, `remote.<name>.uploadpack`) and credential helper | `GIT_ALLOW_PROTOCOL=none` on every git since 2.6.1: no protocol is allowed, whatever `protocol.*.allow` the repository sets. On git 2.45 and later also `--no-lazy-fetch` and `GIT_NO_LAZY_FETCH=1`, so no fetch is tried. A git older than 2.45 rejects the unknown global `--no-lazy-fetch`, `rev-parse` fails, and the status is `failed`: the ranking falls back, closed by default. |
| a credential prompt | `GIT_TERMINAL_PROMPT=0` |
| a FIFO in the work tree that git opens (`.mailmap`, `.gitattributes`) and blocks on | `--no-mailmap` for `.mailmap`; `Cap` kills a git blocked on any other, whatever the run's deadline |

`rev-parse` and `log` run no hook, no filter (`clean`/`smudge` apply to the
work tree, which neither reads), and no merge or credential helper.

**Read-only and deterministic.** `GIT_OPTIONAL_LOCKS=0` keeps git from
refreshing the index. `--no-renames`, `--diff-algorithm=myers`,
`diff.relative=false` and `color.ui=false` override user settings that change
the numbers, the paths or the bytes. `LC_ALL=C` keeps the message `Read`
recognises in English. A repository git refuses (dubious ownership,
`safe.directory`) is `failed`, never overridden.

## Behavior

**Concurrency.** `Read` runs in its own goroutine beside the content pass,
under the same context, and both are joined before the ranking.
`exec.CommandContext` kills git when the context ends; `WaitDelay` (100 ms)
bounds how long a killed process may hold its pipes. The log's stdout is
streamed through an `io.Pipe` into the parser, which holds one commit at a
time, never the whole output. A cut git's partial output is dropped: the
status is `cut` and the cause is `Log.Stopped`.

**Git's own cap.** Both calls share one budget, `Cap` (60 s), under the run's
context and independent of its deadline: a run with `-t 0` must still end
when a FIFO named `.gitattributes` blocks git's open forever. A git the cap
kills is `cut` with no cause (`Log.Stopped` is `none`), because the run itself
was not cut; the ranking falls back as for any other cut.

**The parser.** `rev-parse`'s answer is read as exactly three fields, with
only the final newline trimmed, so a prefix that holds a newline is kept
whole. In the log, a commit opens only at a mark: `\x01` and a full SHA-1 or
SHA-256 hash, 40 or 64 lower-case hex digits. The token after a mark is the
author, whatever it holds, so an author named `\x01...` cannot open a commit
of its own or charge its files to another.

**The window and the filters.** The log reads the last `Window` (1000)
commits that touch the root, without merges. A commit whose author name ends
in `[bot]` is counted in `SkippedBots`, and a commit that touches more than
`MassFiles` (100) files below the root in `SkippedMass`; neither adds churn.
The mass count covers only paths under the root: a commit that touched 500
files elsewhere and 3 below the root is kept. Paths are the work tree's, so
`rev-parse --show-prefix` is cut from each, and a path outside the root is
dropped. Author names are the commits' own: `--no-mailmap` reads no
`.mailmap`. A file's churn is the lines added plus deleted in the kept
commits. A binary change (`-\t-`) proves no line count, so the churn of a
file it touched, and of the source its tests travel with, is unknown (-1,
null in the document), never 0; its commits still count.

**The ranking.** `Rank` is a pure function of the log and the files the
content pass listed (`inspect.Result.Files`), so the walk-seen filter is the
pass's listing: a path git knows but the pass did not list (deleted, hidden,
excluded, in a skipped directory) never ranks. Generated and vendored files
never rank. A Go test file that names a source (the pass's pairing:
`x_test.go`, `x_internal_test.go`, `x_*_test.go`) travels with that source:
its churn and commits count for the source, `Tests` counts it, and it is not
ranked on its own. A test file that names no source ranks on its own.
Pairing applies to Go source files alone: `Tests` is a count, 0 for one
without a test, for a `.go` file whose role is source, and -1 for every other
file (null in the document), never a false 0.

- **git**, when the status is `ok` and some listed file changed: files with
  proven churn first, by churn descending, then distinct commits; then files
  whose churn a binary change left unknown, by distinct commits; the path
  breaks every tie. A file no kept commit touched is not hot and is left out.
  The visual hot line writes an unknown churn as `?`.
- **mtime**, otherwise: newest first, then path, when the mtimes spread.
- **size**: largest first, then path, when more than `SharedMtime` (50)
  percent of the files share one mtime second, as a fresh clone, copy or unzip
  leaves them, and when there are no files.

The status stays what became of git: `ok` with a `mtime` source means git
read the log and no listed file changed in it.

**Anchors.** Project-level context a newcomer opens first, and nothing
deeper:

1. a README of the root: any root file whose name starts with `README`;
2. the root's own `AGENTS.md`, `CLAUDE.md`, `go.mod`, `package.json`,
   `Cargo.toml`, `pyproject.toml` and `main.go`, in that order;
3. the `README.md`, `README` or `index.md` of a top-level docs directory:
   `architecture/`, `docs/` or `doc/`;
4. a `cmd/<name>/main.go` entry point.

They are listed in that rank, then by path. A README in a subdirectory, a
fixture's README and a nested `go.mod` are not anchors.

**Bounds.** A result lists `TopFiles` (8) ranked files and `TopAnchors` (8)
anchors, with `TopMore` and `AnchorsMore` for the rest. The pool for phase 4,
the first `PoolFiles` (200) ranked files plus every anchor, stays in
`Result.Pool` and never enters the document.

**Failures are facts.** No git outcome is an error line or an exit code:
`absent`, `not-a-repo`, `shallow`, `failed` and `cut` each fall back and say
so. A cut git with a finished content pass still makes `accounting.stopped`
name `inspect`, with its cause.

## Gotchas

- The walk-seen filter is the content pass's listing. A pass cut before its
  listing ended ranks only what it listed.
- `Commits` counts the kept commits in the window, not the repository's.
- In a young repository churn is close to file size: one commit adds every
  line.
- `exec.LookPath` reads the process `PATH`; `Options.Env` is what git
  inherits, and the composition passes the run's environment.
- `GIT_ALLOW_PROTOCOL=none` also refuses `file://`, so a partial clone whose
  promisor is a local path cannot lazily fetch either: its log fails on the
  first missing object, and the ranking falls back.
- A stand-in git in a test must be written before any parallel test forks:
  executing a file another goroutine still holds open for writing fails with
  `ETXTBSY` (`itest.FakeGit`, the activity package's `TestMain`).

## Related

- [inspect.md](./inspect.md): the content pass whose listing the ranking reads.
- [agent.md](./agent.md): the `inspect.activity` key.
- [overview.md](./overview.md): where phase 3 sits in a run.
- [testing.md](./testing.md): the stand-in git and the real repository
  scenario.
