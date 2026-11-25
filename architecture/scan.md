# Scan

How duls enumerates a directory tree without reading file content: the
parallel breadth-first walk, the fact set it returns, the frontier that
declares a cut, and the progress it publishes.

Read this when: changing what the walk counts, how a walk is cut, what the
view's peek column can show, or how progress reaches the frame.

## Key files

| File | Purpose |
|------|---------|
| `internal/scan/walk.go` | `Mode`, `Preset`, `WalkOptions`, `Walk`, `Snapshot`, `Dir`, `Child`, `Witness`, `Stop`, `StopOf`, `Sink`, `Progress`, `Phase`. |
| `internal/scan/witness_linux.go` | `WitnessOf`: `dev`, `ino`, `size`, `mtime` and `ctime` from a `Stat_t`. |
| `internal/scan/witness_other.go` | The portable fallback witness. |
| `internal/scan/filesystem.go` | `Filesystem`: the device's total, used and available bytes. |
| `internal/scan/filesystem_linux.go` | `FilesystemOf`: `statfs` on the root. |
| `internal/scan/filesystem_other.go` | The fallback that reports no device usage. |
| `internal/scan/exclude.go` | `Exclude`, `NewExclude`, `Verdict`, `PatternError`: the exclude patterns, compiled once under glibc `fnmatch(pattern, path, 0)`. |
| `internal/scan/open.go`, `open_unix.go`, `open_other.go` | `OpenRegular`, `ErrNotRegular`: the safe opener the count and phase 3 share; `readDir`, `vanished`: the walk's no-follow listing and its test for a path that is gone or swapped. |
| `internal/scan/relist.go` | `Relist`, `Relisted`, `ErrChanged`: a walked directory listed again through the root, only while its witness matches; the count and phase 3 share it. |
| `internal/role/role.go` | `Ext`: the extension `Snapshot.Types` counts; `Of`: the role each counted file adds to `Snapshot.Roles` (architecture/role.md). |
| `internal/app/run.go` | The walk's one caller: `Preset`, `Walk`, `FilesystemOf`, and the sink it passes. `cmd/duls` calls `NewExclude`, and `internal/measure` and `internal/inspect` apply the same `Exclude`. |

## Flow

```text
Walk(ctx, root, opts, sink)
  resolveRoot              a root named through a symlink is resolved
  os.Stat                  the root must be a directory
  fan-out pool             opts.Workers goroutines, one listing each
    readdir                entries in name order
    lstat / Entry.Info     bytes and witness per regular file
    fold                   totals into the directory and its ancestors
    publish                every 4096 files per worker, through the sink
  |
  Snapshot{Root, Dirs, Frontier, Types, Files, Bytes, Unreadable, UnreadableDirs, OtherFilesystems, Excluded, Exclude, Filesystem, Stopped}
```

## The fact set

`Snapshot.Dirs` holds every directory the walk read, in DirSeq order: a
depth-first flatten, root first (`Path == ""`), siblings by subtree bytes
descending then name. The order is total, so two walks of one tree return
equal snapshots at any worker count.

`Dir.Files` and `Dir.Bytes` are subtree totals. A total is a lower bound when
its subtree intersects `Snapshot.Frontier`. `(*walk).record` folds each counted
batch into its directory and every ancestor as the walk runs, so a node's
`Files` and `Bytes` are the subtree total the walk holds right now, including
the directories it has not finished. A cut therefore keeps what it counted, and
`Snapshot.Files` and `Snapshot.Bytes` never fall below the work the walk
reported through its sink.

`Dir.Kids` holds at most the six largest children by bytes, ties by name. It
is the only per-child value that survives the walk, because it is what the
view's peek column and the count's dispatch need.

`Snapshot.Unreadable` counts regular files whose size the walk could not read.
They count in `Files` and in the type census and hold no byte fact, so they
never enter `Kids`: a child states its own bytes. `Snapshot.UnreadableDirs`
counts the directories whose listing was refused.

A refused directory is not read, so it holds no fact and never appears in
`Dirs` or `Kids`; its path is a frontier path, so every ancestor's totals are
lower bounds. A directory that vanished before its listing, or was swapped for
a file, a FIFO or a symlink since its parent was listed, and an entry whose
`lstat` reports that it is gone, is abandoned without a fact and without a
count: the tree no longer holds it.

A directory on another device than the root is not read either: a filesystem
is mounted there, so its entries belong to that filesystem and not to the tree
the root reports. It stays open in `Frontier`, is counted in
`Snapshot.OtherFilesystems`, and contributes no fact, so its ancestors' totals
are lower bounds. The rule is relative to the root: `duls /proc` walks procfs
because that is the root's own device, while `duls /` leaves the mounted `/proc`
unentered. A platform whose witness reports no device has no device to compare
and crosses.

`Snapshot.Filesystem` is the usage of the device that holds the root: total,
used and available bytes from `FilesystemOf`. The walk leaves it nil; the
composition fills it after the walk. It counts every file on the device,
including the subtrees the walk could not reach, so it is the quantity `df`
reports and the run's totals are a part of it. `FilesystemOf` asks the kernel
about the path itself, so it needs no read permission on the directory and
reports a device whose tree is refused. A platform that cannot report it leaves
the fact out: a run never fails because the device is unknown.

`Snapshot.Types` counts the proved files by their final extension
(`role.Ext`): the last dot of the base name and the characters after it,
lowercased with the dot, and `""` for a name without one. A leading dot alone
is not an extension, and a trailing dot names none. Directories and hidden entries never enter the census, so the
counts sum to `Snapshot.Files`. The walk keeps one census for the whole run
(`walk.census`), fed by the same batch as the totals, so the counts are the
files the walk counted and never name a file it did not reach, whether the walk
finished or a deadline cut it.

`Snapshot.Roles` counts the same files by `role.Of` of their root-relative
path, in the same batch (`gathered.census`, `walk.roles`), so it sums to
`Snapshot.Files` too. A file whose size was refused enters both censuses. The
role reads only the path, so the walk still opens no file
([role.md](./role.md)).

`Snapshot.Excluded` counts the directories and regular files an exclude
pattern left out, each once: an excluded directory counts as one entry, and
nothing below it is listed or counted. `Snapshot.Exclude` holds the patterns in
the order given. An exclusion holds no fact and opens no subtree: the entry is
absent from `Dirs`, `Kids`, `Frontier`, both censuses and every total, and the
totals stay exact. The count is an atomic counter on `walk`, read by
`snapshot()`, so live frames and the final snapshot carry it; it does not go
through `gathered`, because `record` returns early on a batch with no files or
directories.

## Bounds and ordering

The walk is breadth-first by depth. Unfinished work at any instant is one
depth band plus the directories its workers hold. A directory is open from the
moment its listing starts until `finish` closes it. `Frontier` names an unlisted
directory, and a listed directory that has no child directory outstanding and is
still reading its own entries; once a listed directory holds an unfinished child
directory, that child's own path stands for it. A path is a lower bound when
`Frontier` holds it or a path below it, so an ancestor of an open subtree is a
lower bound without being named.

The queue holds directory paths only. A worker holds one listing and one
buffer, and a file's facts fold into its directory as it is read.

## The stops

Only an end of the run's context ends the walk before it finishes, and it has
two causes with one code path. A spent deadline returns the facts held with
`Stopped: StopDeadline`; an interrupt, which ends the context with
`context.Canceled`, returns them with `Stopped: StopInterrupt`. Both return a
nil error, and `StopOf(ctx)` names the cause; the count and phase 3 use it
too. `Snapshot.Frontier` then names every open subtree, and the view declares
a partial view. The files the walk counted inside an open subtree are held
too: they fold into their ancestors as lower bounds, so the answer states the
work the run did and not less.

A refusal does not stop the walk: the refused subtree is abandoned, the walk
continues, and `Stopped` stays `StopNone` while its path stays in `Frontier`.
A run can therefore declare a lower bound without naming a stopped phase.

Every goroutine the walk started has exited before it returns, on success, on
error, on deadline, and on interrupt. A syscall blocked in the kernel is outside
the tool's control.

## Policies

Only `readdir` and `lstat` are used. The walk never opens a regular file, so
phase 1 costs metadata only. It lists a directory through `readDir`, which
opens it with `O_NOFOLLOW|O_NONBLOCK` and checks it is a directory, so a
directory swapped for a symlink between its `lstat` and its listing is not
followed and one swapped for a FIFO is not waited on.

`OpenRegular` is the package's opener for the phases that read content: on
unix it opens with `O_RDONLY|O_NOFOLLOW|O_NONBLOCK`, so a final symlink fails
with `ELOOP`, a socket with `ENXIO`, and a FIFO opens without waiting for a
writer; then it `fstat`s and refuses anything but a regular file. Each refusal
wraps `ErrNotRegular`. On other platforms it opens and then checks the mode.
`Dir.Witness` is the directory's `lstat` before its listing. `Relist` lists a
walked directory again for the count and phase 3. It opens the directory in
one call as `path/.` (`os.OpenInRoot`), which the kernel resolves only through
a directory, so a FIFO swapped in for it is never waited on, and returns
`ErrChanged` unless its `fstat` is still a directory with the walk's witness:
device and inode first, so a path swapped for a symlink cannot pass it off as
another directory. Then it reads the entries sorted by name; because the
directory was opened inside an `os.Root`, reading it stats each entry through
the directory itself (`fstatat`), once, and each entry's `Info` is that stat,
so no entry stat leaves the directory. A path from the root through
`os.Root` would open every directory on the way, about 4x slower per entry on
a deep tree. A directory that is gone, refused, swapped or changed is
`ErrChanged`, which its callers state as a fact.

Hidden entries are skipped unless `WalkOptions.All` is set. A symlink below
the root is never followed. A directory on another device than the root's is
not entered, so a mounted filesystem never leaks its entries, its apparent
sizes or its network latency into the view. A special file is never counted.
Only regular files count.

A root that is not a directory, a root that cannot be read, and any other
failure to stat or list a directory or an entry returns a wrapped error and no
snapshot. The first failure cancels the remaining work. Three cases are not
failures (`(*walk).lost`): a directory below the root whose `lstat` or listing
is refused for permission is abandoned and counted in `UnreadableDirs`; a
directory below the root that vanished, or was swapped for a file or a
symlink (`ENOENT`, `ENOTDIR`, `ELOOP`, or not a directory), is abandoned; and an
entry that is gone by the time the walk stats it is skipped. A running build
creates and deletes directories all the time, so none of this may end a run.
An entry below the root whose `lstat` or listing fails with `EIO` (a failing
disk) is skipped too: `Snapshot.IOErrors` counts it, and its directory is put
in `Frontier`, so that row and every total above it are lower bounds.
`WalkOptions.Lstat` is the stat the walk uses, `os.Lstat` unless a test
injects an `EIO`.

`WalkOptions.Exclude` holds the compiled exclude patterns. `(*walk).list`
checks each entry in this order: the hidden rule, `Skip`, the type readdir
reports (no `lstat`), then the patterns. Only a directory or a regular file is
tested; a symlink or a special file is never tested or counted, and its
`lstat`, as before, only proves it is not a regular file. A matching directory
is not queued, and a
matching file is never stat'ed. `Exclude.Match` tests the entry's absolute path
in slash form, built as the root's slash prefix plus the relative path, and
every suffix of it that begins after a `/` (architecture/cli.md has the
grammar). `NewExclude` picks the cheapest equivalent test per pattern: a
literal compares the path and its `/`-suffix, `*` plus a literal compares the
tail, a pattern that starts with `*` or `/` tests the whole path only, and any
other pattern tests the suffix offsets, computed once per entry, that start
with its literal head.

`WalkOptions.Skip` holds absolute paths the walk leaves out. A skipped
directory is not listed and its subtree never counts; a skipped file counts for
nothing. The composition names the store's directory when it lies inside the
root, so a run never reports the files it writes (I10).

## Progress

`Sink.Publish` receives one `Progress` per 4096 files per worker and after each
listing, and never blocks: a sink that cannot keep up drops the update. Counters
are cumulative within a phase. `PhaseWalk` progress carries files, bytes and
completed directories, a zero line count, and `Tree`: a function that returns
the fact set the walk holds at that moment, declared `StopDeadline` because a
walk in progress proves nothing final. `Tree` takes the aggregate lock and
builds the snapshot, so only a sink that renders an observation pays for it.
`PhaseCount` progress comes from `internal/measure` and carries no tree, because
its facts are the walk's snapshot.

## Gotchas

- A snapshot is built under the aggregate lock and copies the census, so a
  sink renders the facts of one instant and never a map it shares with the walk.
- `Dir.Kids` is capped at six. A directory with more than six children cannot
  be fully named by the view, and the smallest children are the ones dropped.
  The count measures them all; only the peek is bounded.
- A witness is a fact about an inode. The walk records it, but the count takes
  its own witness at dispatch, because a file can change between the phases.
- The `Nice` value of a mode is carried, not applied: Go has no per-goroutine
  priority, so no call sets the process nice level. The field is the preset's
  declaration, and `-m` changes the worker count and the read buffer only.
- A frontier path of `""` means the root itself is unfinished.
- A frontier path does not imply a deadline: a refused directory is open while
  `Stopped` is `StopNone`.
- A refused directory is absent from `Dirs`, so the count never lists it again
  and its files never enter the line count.
- A directory on another filesystem is absent from `Dirs` too. Its name reaches
  no row and no peek column; only `Snapshot.OtherFilesystems` and the path in
  `Frontier` name it. That is what keeps a mount's apparent size out of the
  totals: procfs reports a file of 128 TiB that stores nothing.
- The device usage is allocated bytes, the quantity `df` prints, and the run's
  bytes are apparent size, so the two never add up exactly: block rounding,
  inode tables, journals and unlinked files that are still open all count for
  the device and for no row.
- A `Skip` path is never tested against a pattern and never counted in
  `Excluded`, so a pattern that matches the store's directory never shows the
  store.
- `Excluded` counts entries, not files: `--exclude node_modules` over a tree
  with two such directories counts 2, whatever they hold.
- `Skip` holds absolute paths and is matched against the cleaned absolute
  path of each entry. A skipped directory is absent from `Dirs`, from `Kids`,
  and from every total, so the skipped subtree reads as if it did not exist.

## Related

- [measure.md](./measure.md): phase 2, which reads content.
- [inspect.md](./inspect.md): phase 3, which lists `Dirs` again with the same
  filters and checks each `Dir.Witness` before it lists.
- [plan.md](./plan.md): how the fact set becomes rows.
- [frame.md](./frame.md): the sink a visual run passes.
