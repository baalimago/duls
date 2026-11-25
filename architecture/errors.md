# Errors

How duls reports a failure: the wrapping rule, the one line on stderr, the
exit code, and the failures that are not errors at all.

Read this when: adding an error, changing an error message, or changing an
exit code.

## Key files

| File | Purpose |
|------|---------|
| `internal/cli/cli.go` | `router.fail`: one `error: <message>` line on stderr. |
| `cmd/duls/duls.go` | `Parse`, `validate` and `compileExcludes`: the flag, path and exclude errors. |
| `internal/scan/exclude.go` | `PatternError`: a pattern no cleaned path can match, or syntax duls does not support. |
| `internal/app/run.go` | `resolveRoot` and `openStore`: the path, inspect, and not-a-directory failures, and the store fallback. |
| `internal/scan/walk.go` | The walk failures, each wrapped with the path. |
| `internal/measure/measure.go` | The read and close failures of the count; a directory changed since the walk is counted, not failed. |
| `internal/scan/relist.go` | `Relist`, `ErrChanged`: a walked directory that is gone, refused, swapped or changed, which the count and phase 3 state as a fact. |
| `internal/inspect/work.go`, `internal/inspect/list.go` | Phase 3's open, read, close and listing failures, all counted as facts. |
| `internal/scan/open.go` | `OpenRegular`, `ErrNotRegular`: the opener that refuses a swapped file instead of blocking on it. |
| `internal/cache/cache.go` | The one subsystem whose failures never reach stderr. |

## Behavior

**Wrap with `%w`.** The convention is
`fmt.Errorf("package: what failed: %w", err)`, with the package name first
and the operation after. A caller can use `errors.Is` and `errors.As` on the
cause; the router does exactly that for `flag.ErrHelp`.

**One line, always.** `router.fail` replaces every newline in the message with
a space and writes `error: <message>\n` to stderr. stdout stays empty on a
failure. A script can read the whole refusal with one read.

**Exit codes.** 0 for a printed view, a declared partial view, help, and
version. 1 for every error.

**What a message may name.** A local CLI tool may name the path it could not
inspect or read; that is the operator's next step. It never prints a
credential, because it reads none. It never prints a stack trace and never
panics in a function that returns an error.

## What is not an error

Any end of the run's context is not a failure. A spent deadline
(`context.DeadlineExceeded`) and an interrupt (`context.Canceled`, from the
first SIGINT) stop the walk, the count or phase 3 the same way, and the run
prints a declared partial view that names the phase and the cause, with exit
0 and no error line. `scan.StopOf` names the cause: `StopDeadline` or
`StopInterrupt`.

**An I/O error below the root is not a failure.** A failing disk answers
`EIO`. Wherever a phase meets `errors.Is(err, syscall.EIO)` on an entry below
the root (the walk's `lstat` or listing, the count's open, stat, read or close,
phase 3's listing, open, read or close), it skips that entry and adds 1 to one
counter: `io errors N` in the footer, `accounting.ioErrors` in the document,
kept apart from the permission counts so the user notices the disk. While the
counter is above zero no total claims to be exact: the file, byte and line
totals print `~`, and a directory the walk could not finish is open in the
frontier, so its row is a lower bound too. The root failing with `EIO` is
still an error.

Nothing in phase 3 is a failure. A directory that is gone, refused, swapped
or changed since the walk is skipped and counted (`skippedDirs`); a file that
is gone, swapped or changed is `vanished`; a file whose stat, open, read or
close fails with `EIO` counts in the run's `ioErrors`; one that fails for any
other cause (`EACCES`, `ENOTDIR`, `ELOOP`, `ENXIO`, …) is `unreadable`; a
header that does not parse decodes nothing. Each is a counted
fact, the file adds to no kind, and the claims that need every file degrade:
the duplicates are not exact and the unlinked notes are null
([inspect.md](./inspect.md)).

No git outcome is a failure either: a git that is absent, refuses the
repository, finds no work tree, finds a shallow clone, exits non-zero, writes
what the parser does not read, or is cut, is a stated `activity.git` status
and a fallback ranking ([activity.md](./activity.md)).

A file swapped for a symlink, a FIFO, a socket or a directory after the walk
is never followed and never waited on: `scan.OpenRegular` opens with
`O_NOFOLLOW|O_NONBLOCK` and refuses anything but a regular file with
`scan.ErrNotRegular`. The count marks such a file, and one that vanished,
`Unknown`; phase 3 marks it vanished.

A refused file is not a failure. A regular file whose open is refused for
permission keeps its file and byte facts, shows `?` for its lines, and is
counted in the footer; the run exits 0.

A refused directory below the root is not a failure either. The walk leaves
it open, the totals it feeds become lower bounds, the footer counts it, and the
run exits 0. A refused **root** is a failure: the run cannot state a file or
byte total for the directory it was asked about, prints no view, and exits 1.

An entry that vanished between the listing and the `lstat` is not a failure:
no fact remains to prove, so the walk skips it. Neither is a directory below
the root that vanished or was swapped for a file or a symlink before the walk
listed it: the walk abandons it. After the walk, a directory may vanish, be
swapped, be refused or change while the count lists it again; the count
states it (`changed dirs N`, its files `unknown`) and the run exits 0, as
phase 3 does with `skippedDirs`. Only the root is different: a root the walk
cannot stat or list is a failure.

A cache failure is not a failure. A store that cannot be opened is replaced
by a disabled store; a store write that fails is dropped. Neither reaches
stderr, the view, or the exit code.

## Gotchas

- A flag-package failure and an exclude failure carry the `run 'duls -h' for
  its flags` hint; a `validate` range error and a path-count failure do not.
- An exclude failure reads `flag: scan: exclude pattern "<p>" <reason>`, or
  `flag: FILE:LINE: scan: ...` for a pattern from an `-X` file. An unreadable
  `-X` file reads `flag: read the exclude file FILE: <cause>` and wraps the cause,
  so `errors.Is(err, fs.ErrNotExist)` holds. `scan.PatternError.Index` maps a
  refusal back to its flag or line.
- `errors.Is(err, flag.ErrHelp)` is the help path, not a failure path.
- Wrapping twice with the same package name reads as `duls: duls: ...`. Wrap
  at the layer that owns the operation.
- Only a permission error takes the refused-file branch. A read failure, a
  close failure, or a failed witness is a different outcome; an `EIO` takes
  the I/O-error branch.
- `io errors N` counts the errors the run met, not distinct files: a file
  the walk and the count both fail on counts twice.
- The walk classifies one permission case per kind: a refused file keeps its
  facts and is counted, a refused directory is declared an open subtree. A
  `lstat` that reports the entry is gone is a skip, not a policy.

## Related

- [cli.md](./cli.md): the command surface and exit codes.
- [overview.md](./overview.md): the invariants.
- [measure.md](./measure.md): the policy outcomes that are not errors.
