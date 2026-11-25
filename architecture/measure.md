# Measure

How duls counts lines: the fixed dispatch order, the policy that decides what
is measured, the witness that proves a count, the accounting that closes, and
the facts offered to the store.

Read this when: changing what is measured, how a count is proven, what the
footer counts, or how a deadline cuts the count.

## Key files

| File | Purpose |
|------|---------|
| `internal/measure/measure.go` | `Counter`, `Count`, `Plan`, `Options`, `Result`, `Fact`, `Measured`, `denied`, `tick`. |
| `internal/scan/walk.go` | `Dir`, `Child` and `Snapshot`: the dispatch input. |
| `internal/scan/open.go` | `OpenRegular`, `ErrNotRegular`: the default `Options.Open`. |
| `internal/scan/relist.go` | `Relist`, `ErrChanged`: each directory listed again through the root, only while it is the one the walk listed. |
| `internal/cache/cache.go` | The `Store` that implements `Measured`. |
| `internal/role/role.go` | `Of` and `Tally`: the role each proven file adds its lines to. |

## Flow

```text
Count(ctx, Plan{Root, Dirs}, Options)
  os.OpenRoot(Root)                   every listing stays inside the root
  for each dir in Dirs                DirSeq order from the walk
    scan.Relist                        changed since the walk -> ChangedDirs,
                                       its walk-counted files Unknown; next dir
    lstat each entry                   hidden policy, exclude patterns,
                                       deny-list, size, witness; gone -> Unknown
    sort admitted files                size descending, then name
    dispatch one file per free worker  no read-ahead queue
      open, chunked read, witness      dev/ino/size/mtime/ctime before and after
      bytes.Count per chunk            LF rule, carry the last byte across chunks
      prove                            witness matches, EOF reached, count <= size
    fold the outcomes                  measured, skipped, unknown, unreadable
    publish                            at most once per 100 ms, forced per directory
  |
  Result{Lines, Measured, Skipped, Unknown, Unreadable, Reused, Named, Roles, Stopped}
```

## The order

The order is a function of phase-1 facts and each file's own size, so no
measured count can change what is measured next. Directories come in the
walk's DirSeq order; inside one directory the admitted files go largest
first, ties by name. Top-level files are measured early, because they are the
only rows that print a count.

One file is dispatched per free worker over an unbuffered channel. There is
no read-ahead queue, one reusable chunk per worker, and no file is read whole.
The chunk is `clamp(mode buffer, 16 KiB, 64 MiB / workers)`. Worker i reads
through `buffers[i]`, allocated once on first use and kept for the whole
count: a buffer per file was the count's largest allocation and made the GC
its main cost (about 2.4x slower on a 56k-file tree).

## Policy

**A directory that changed since the walk is a fact.** `counter.list` lists
each directory again with `scan.Relist`, through an `os.Root` opened on the
root, and only while the directory is the one the walk listed. A directory
that is gone, refused, swapped for a file, a FIFO or a symlink, or whose
witness changed (an entry added or removed) is not listed: it counts in
`Result.ChangedDirs`, the files the walk counted directly in it (its subtree's
files less its subdirectories') are `Unknown`, and the count goes on with the
next directory. Its subdirectories are listed on their own. An entry that
vanished between the listing and its `lstat` is `Unknown` when the directory
said it was a regular file, and `Unreadable` too when the `lstat` was refused.
None of these is an error: a build that creates and deletes directories while
duls runs (rustc's `rmeta*` directories) never ends a run. The footer says
`changed dirs N` and the document `accounting.changedDirs`.

An admitted file is a regular file the deny-list does not name, hidden entries
following `--all`. `counter.list` lists each directory again, so it applies
`Options.Exclude` itself: after the hidden rule and the directory and symlink
checks, before the deny-list. A file the patterns match is left out as the walk
left it out, never dispatched and never `Skipped`, so `measured + skipped +
unknown` still equals the walk's file count. The deny-list names
final-extension categories: images, archives, media, object files,
executables, and binary documents (`.pdf`, office and OpenDocument formats,
`.epub`), whose bytes are not text lines. `--all-types` disables it.

A denied file is `Skipped` and is never opened. A file at or above 64 MiB is
also `Skipped` when the run has a deadline; `-t 0` lifts the cap.

The default opener is `scan.OpenRegular`: it never follows a final symlink,
never blocks on a FIFO, and refuses anything but a regular file. A refused
open for permission is `Unknown` and `Unreadable`, and it is not an error. A
file that vanished, or that was swapped for a symlink, a FIFO, a socket or a
directory since the listing (`scan.ErrNotRegular`), is `Unknown`, as a failed
witness is, and is never read or waited on. An open, stat, read or close
that fails with `EIO` (a failing disk) makes the file `Unknown` and counts in
`Result.IOErrors` (`outcome.fail`), which the footer prints with the walk's
as `io errors N`. Any other open, read or close failure returns a wrapped
error and no result.

A skipped file leaves the line denominator, so the line total stays exact. An
unknown file stays in the denominator and forces a `~` lower bound.

## Proof

A count is stored only when the witness taken before the read still matches on
the descriptor and on the path after close, the read reached EOF, and the
count does not exceed the file's byte size. A count that fails any test is
discarded, not stored, and not an error.

The settle window is the store's rule: a witness younger than 2 s is not
stored, because the file may still be written.

## Accounting

Each file the walk saw is measured, skipped by a declared policy, or unknown,
exactly once. The footer counts the last two, and measured plus skipped plus
unknown equals the file count the rows report.

`Named` holds the line count of every measured file that is one of its own
directory's six largest children. That is exactly the set the peek column can
print, so a proven count is never shown as `?`.

`Roles` holds one `role.Tally` per role, keyed by `role.Of` of the
root-relative path: the proven files, read or reused, their lines, and the
files the policy skipped. The tallies sum to `Measured`, `Lines` and
`Skipped`. An unknown file adds to no tally, so a role whose files were all
skipped or unknown has no proven lines rather than zero ([role.md](./role.md)).

`Reused` counts the facts a store returned, and the footer prints
`cache reused` when it is nonzero.

## The deadline

Any end of the context returns the facts held with a nil error and `Stopped`
set to `scan.StopOf(ctx)`: `StopDeadline` for a spent deadline,
`StopInterrupt` for an interrupt. The first non-context failure cancels the
remaining workers and is returned.

Every goroutine the count started has exited before it returns.

## Gotchas

- The count takes its own witness at dispatch. The walk records a witness, but
  a file can change between the phases, so the walk's value proves nothing.
- A hand-written byte loop over a chunk is the wrong way to find LF:
  `bytes.Count` hands a one-byte needle to the runtime's vector count, which
  reads an order of magnitude faster on a warm page cache. The count is CPU
  bound on a fast device, so this loop is what the run waits on.
- `Unknown` includes `Unreadable`; the footer prints both counts.
- A directory that cannot be read is a failure, not an unknown: the count
  cannot state a file total without it.
- The store is only reached from the coordinator, once per directory
  (`LinesIn`) and once per proven file (`StoreFact`). No worker touches it, and
  an offer never blocks: a store that cannot keep up drops the persistence of
  a fact, never the fact ([cache.md](./cache.md)).

## Related

- [scan.md](./scan.md): phase 1, which enumerates and stats.
- [inspect.md](./inspect.md): phase 3, which repeats this listing discipline
  without the per-directory barrier.
- [cache.md](./cache.md): where a proven fact goes.
- [view.md](./view.md): how the footer states the accounting.
