# Inspect

Phase 3: how duls reads file content after the count and states measured
facts only: each file's kind, the facts its kind's format holds, the words and
links of notes, the Go packages without a test, and exact duplicates. No
model, no network, no stored state, and no path outside the root.

Read this when: changing what phase 3 reads, a kind, a per-kind fact, the
duplicate rule, a note, a bound, the pass's concurrency, or the `inspect` key
of the document.

## Key files

| File | Purpose |
|------|---------|
| `internal/inspect/inspect.go` | `Inspector`, `New`, `Plan`, `Options`, `Sink`, `Progress`, `Result`, the bounds (`KindExtensions`, `NoteLocations`, `DuplicateGroups`, `GroupPaths`, `DuplicatePlaces`), `KindFacts`, `Extension`, `Pixels`, `Dimensions`, `Zip`, `Words`, `Markdown`, `Go`, `Duplicates`, `Group`, `Place`, `Note`, `Location`, `Unit`; the orchestrator: `loop`, `tick`. |
| `internal/inspect/list.go` | `lister`, `batch`, `paired`: lists the walk's directories again with `scan.Relist`, with the walk's filters and its directory witnesses, one `batch` per directory. |
| `internal/inspect/work.go` | `worker`, `job`, `outcome`, `status`: one open per job between two witnesses; the sniff, the image and zip headers, the text read, the hash. |
| `internal/scan/open.go`, `open_unix.go`, `open_other.go` | `OpenRegular`, `ErrNotRegular`: the default opener of the pass and the count. |
| `internal/inspect/kind.go` | `Kind`, `Kinds`, `All`, `sniff`, `textual`, `archiveMagic`, `byExtension`, `officeExtensions`. |
| `internal/inspect/sniff.go` | `contentOf`, `content`, `signatures`, `sniffLen`: the WHATWG MIME sniffing signatures, ported from `net/http`, reduced to the classes the kind reads. |
| `internal/inspect/text.go` | `reader`, `prose`, `resolver`, `target`: words, and a note's links, broken and unchecked links, open tasks and link targets. |
| `internal/inspect/state.go` | `state`, `list`, `fold`, `hashJobs`, `derive`: the folded facts and the one function from them to a bounded `Result`. |
| `internal/cache/cache.go` | The `Store` that implements `Remembered`: the facts of earlier runs ([cache.md](./cache.md)). |
| `internal/app/run.go` | `content`, `contentFacts`: runs phase 3 after the count, joins its producers, ranks the activity, hands the facts to `writeAgent`. |
| `internal/agent/inspect.go` | `Inspect` and its parts: the `inspect` key of the document. |

## Flow

```text
app.Run
  walk, count, plan.Plan          phases 1 and 2, then the rows
  content(ctx, snapshot, view)     both forms, only when the walk and the
                                   count finished; a context that ended
                                   since still runs it, and it states the cut
    wg.Go: inspect.Inspect         each producer in its own goroutine: the
    wg.Go: activity.Read           content pass (its sink feeds the visual
    wg.Wait                        frame) and the git log, both joined
    activity.Rank                  at the join, over Result.Files
  form == agent ? writeAgent       the document with "inspect"
  else            report.answer    the view, then the sections (view.md)

Inspect(ctx, Plan{Root, Dirs}, Options) Result
  os.OpenRoot(Root)                every listing and link check goes
                                   through it, so no path leaves the root
  lister goroutine                 one batch per directory, DirSeq order:
                                   skipped, or its regular files, largest
                                   first, ties by path
  Workers goroutines               one job each from an unbuffered channel,
                                   one reusable head, chunk and bufio buffer
  orchestrator (the caller)        owns the state; one select loop, which
                                   checks ctx first:
    batch     -> fold it: skipped, unsized, one size per inode; queue jobs
    closed    -> queue one hash job per inode of a colliding size
    free slot -> send the next job      (at most Workers in flight)
    outcome   -> fold it whole, tick the sink
    ctx done  -> stop: no dispatch, no fold
  cancel, close(jobs), wg.Wait     every goroutine has exited, on success,
                                   error, deadline and interrupt
  derive(state)                    the bounded Result
```

**One orchestrator.** The goroutine that calls `Inspect` owns every fact: it
receives the lister's batches, dispatches jobs, and folds outcomes. Workers
and the lister never touch the state. A job goes to a worker over an
unbuffered channel only when fewer than `Workers` jobs are in flight, so there
is no read-ahead queue, and the outcome channel holds one slot per worker, so
a worker never blocks on its last send after the orchestrator stops.
`Options.Workers` is the mode's worker count, so `-m` scales this pass like
the walk and the count.

**One continuous stream.** The job order is fixed: directories in DirSeq
order, inside one directory the largest file first, ties by path, then, once
the listing has ended and every size is known, the hash jobs, largest size
first, ties by path. The orchestrator takes the next batch whenever fewer than
4096 jobs wait, so the listing runs ahead of the workers and no directory
boundary leaves a worker idle.

**Atomic folds, one derivation.** A batch or an outcome carries every fact
it proved and is folded whole, under the state's lock, or not at all. `derive`
reads the folded state and never writes it: the finished pass, a cut pass and
every live `Progress.Facts` observation come from the same call, so each is a
correct partial view whose totals equal the sums of its parts.

**Nothing fails.** `Inspect` returns no error. Every failure is a counted
fact that makes the claims needing the file inexact, so one bad file never
costs the run its answer (see Failures below).

## Behavior

**Facts of earlier runs.** With `Options.Store`, the lister asks the store
once per directory (`FactsIn`) for what it holds of each file with the
listing's witness. The orchestrator folds a job whose stored facts prove all
it needs as if a worker had just read it (`reuse`), and dispatches the rest:
the kind is mapped again through this run's role for text and code, a note's
links are resolved again against this root (`relinked`), and prose this run
reads and the store lacks sends the file to a worker. A hash job reuses a
stored sum. Every outcome a worker folds whole is offered to the store
(`remember`): what reading proved, or the sum. A resumed pass states the same
facts as a fresh one.

**The listing repeats the walk's filters.** `lister.list` reads each
directory of `Plan.Dirs` again and keeps a regular file only after the hidden
rule (`Options.All`), the directory and symlink checks, and the exclude
patterns (`Options.Exclude`), in that order, as `internal/measure` does. The
store's directory, a refused directory and another filesystem's directory are
not in `Plan.Dirs`, so they are never listed.

**Only the directories the walk listed.** The pass opens the root once with
`os.OpenRoot` and lists each directory again with `scan.Relist`, the count's
listing too: it opens the directory as `path/.` inside an `os.Root`, so a FIFO
swapped in for a directory is never waited on, and compares the directory's
witness (device, inode, size, mtime, ctime) with the walk's `Dir.Witness`
([scan.md](./scan.md)). A directory that is gone, refused, swapped for a symlink,
a FIFO or a file, or whose entries changed since the walk, is skipped whole
and counted in `SkippedDirs`, so the pass never reads a file the walk did not
count. Each entry is stat'ed through the directory itself, once, as the
directory is read; a regular file whose stat fails is counted unreadable
(unsized).

**The kind comes from the content.** `sniff` classifies the first 512 bytes
with `contentOf`, a port of the WHATWG MIME sniffing algorithm as
`net/http.DetectContentType` implements it: the same signatures in the same
order (HTML and XML after whitespace, PDF and PostScript, the UTF BOMs, the
image, audio, video, font and archive heads, WebAssembly), and the same text
rule: a head no signature names is text unless it holds a binary data byte, a
C0 control other than TAB, LF, FF, CR and ESC. It returns a class, not a MIME
type, and the tool links no `net/http`, so no network code is in the binary.
A few archive heads the signatures do not name (bzip2, xz, zstd, 7z, lz4, tar)
are matched first. The extension decides only where the
content does not: an empty file, an unrecognised binary, an ogg stream
(`.ogv` is video), a zip that is an office or OpenDocument file (document),
and SVG, which is text that draws an image. Text is `code` when its role
(`role.Of`) is source, test, generated or vendored, and `text` otherwise. The
kinds are `image`, `video`, `audio`, `document`, `archive`, `code`, `text` and
`other`; `role.Of` stays path-only.

**The facts per kind.**

- image: PNG, JPEG and GIF dimensions from `image/*.DecodeConfig`, a header
  read; the smallest and largest by pixel count, ties by width then height.
  Other formats count as images with no dimensions.
- archive: a zip's entries and declared uncompressed bytes from its central
  directory (`archive/zip.NewReader`). A head that is not a valid zip decodes
  nothing and is not an error.
- text: words, runs of bytes between ASCII whitespace, over the whole file.
  A markdown note (`.md`, `.markdown`) also gives its links, its broken links,
  its open tasks, and the notes it links to.
- code: the `go.mod` files of any kind; the packages, each directory holding
  an inspected Go source file (`.go` with role source); the packages whose
  directory holds no `*_test.go`; the Go source files; and the source files a
  test file of their directory names (`paired`): `x_test.go`,
  `x_internal_test.go` and every `x_*_test.go` name `x.go`, and a test file
  names the source with the longest stem it starts with.
- video, audio, document, other: files and bytes only.

**Links.** A link is a `[text](dest)` or `![alt](dest)` destination, or a
`[ref]: dest` definition, outside fenced code and inline code spans. It counts
when it is relative (no scheme, no host, not absolute, not only a fragment),
after its fragment and query are cut and it is unescaped, and only when it
resolves inside the root. `resolver` checks it one component at a time with
`Root.Lstat`: it is broken when a component is missing or a component before
the last is not a directory, and unchecked when a component is a symlink or
cannot be read, where the check stops. An unchecked link is neither broken nor
fine, and the check never reads past the root. A task is a list item that
starts with `- [ ]`, `* [ ]` or `+ [ ]`.

**Unlinked notes.** A note nothing links to is a markdown note of kind text
that no other read note links to; a `README` or `index` note is exempt,
because a reader reaches it by opening its directory. The count can only
shrink as more notes are read, so it is stated only when the pass finished,
skipped no directory, stat'ed every file, and read every markdown file whole;
otherwise `Markdown.Unlinked` is -1.

**Reads.** A header read is all an image or a zip needs. A text file is read
whole for its words and links, and a file of a colliding size is read whole to
hash it, each only below `Options.Large` when it is above zero: the composition
passes the count's 64 MiB cap when the run has a deadline, and `-t 0` lifts
it. A text file above the cap keeps its kind and bytes, but its words and
links are not counted.

**Duplicates.** The links of one inode are one file: the listing keeps the
first link it lists of each inode (device and inode from the witness; a
platform without inodes keeps every link). Files of at least one byte are
grouped by size. Only a size that two or more inodes share is hashed, with
sha256 over the whole content. A group is the inodes with equal size and sum;
its paths are sorted, and the first is the original. `Files` counts the copies
beyond the first, `Bytes` the bytes they waste, `Where` both by the copies'
directories. `Unhashed` counts the colliding files not summed: above the cap,
refused, unreadable, vanished or changed. `Exact` is false when the pass was
cut, skipped a directory, could not stat a file, or left a file unhashed.

**Notes.** One list built from the facts: the duplicates (bytes, tagged with
the copies' one kind or `all`), broken links, open tasks, notes with no
inbound link, and Go packages without a test (counts). A note's `Where` lists
its largest directories, `.` for the root, with their part of the quantity.
Byte notes come first by bytes, then count notes by count, ties by what they
state. A zero is never a note.

**The bounds.** A result is a bounded summary at any tree size; the totals
stay exact, and every bounded list counts what it left out:

| List | Bound | Order | Count of the rest |
|------|-------|-------|-------------------|
| a kind's `Extensions` | `KindExtensions` = 6 | files, then extension | `ExtensionsMore` |
| a note's `Where` | `NoteLocations` = 6 | count, then path | `More` |
| `Duplicates.Groups` | `DuplicateGroups` = 8 | wasted bytes, size, first path | `GroupsMore` |
| a group's `Paths` | `GroupPaths` = 6 | path, the original first | `More` |
| `Duplicates.Where` | `DuplicatePlaces` = 6 | bytes, files, path | `WhereMore` |

A list whose count of the rest is zero sums to its total: a note's counts to
its quantity, the groups and places to `Files` and `Bytes`.

**Opening safely.** A worker opens each file with `scan.OpenRegular`:
`O_RDONLY|O_NOFOLLOW|O_NONBLOCK` on unix, then `fstat`, and anything but a
regular file is refused with `scan.ErrNotRegular`. A file swapped for a
symlink (`ELOOP`), a FIFO, a socket (`ENXIO`) or a directory is never
followed, never read and never waited on, so no swap can block the pass
beyond its deadline. The worker then compares the listing's witness with
`fstat` before and after it reads: a file that changed is vanished.

**The deadline.** The pass runs inside the run's deadline, after the count.
It starts only when the walk and the count finished; a pass that never
started adds nothing, so the document then equals the view of phases 1 and 2.
A context that ended after the count still runs it: the pass returns at once,
states `Stopped`, and inspected nothing. When the context ends, the
orchestrator stops dispatching at once and folds nothing more, and it checks
the context before anything else on every turn of its loop; workers notice it
between chunks and exit, and their outcomes are dropped. A spent deadline and
an interrupt both return `derive` of the folded state with `Stopped` set to
`scan.StopOf(ctx)`.

**Failures are facts.** Nothing in the pass fails the run:

- a directory that is gone, refused, swapped or changed: skipped, counted in
  `SkippedDirs`;
- a file that is gone, swapped for a non-regular file, or changed while read:
  `Vanished`;
- a file whose stat, open, read or close fails with `EIO` (a failing disk):
  `IOErrors`, which the run adds to its one I/O-error counter
  (`accounting.ioErrors`, `io errors N`) and not to `Unreadable`;
- a file whose stat, open, read or close fails for any other cause
  (`EACCES`, …): `Unreadable`;
- an image or zip header that does not parse: decodes nothing.

Such a file adds to no kind, and the claims that need every file degrade:
`Duplicates.Exact` turns false and `Markdown.Unlinked` stays -1.

**Progress.** `Options.Sink` receives a `Progress` after a fold at most once
per 100 ms and once when the pass finishes: cumulative `Files`, `Bytes` and
`Hashed` counters that never fall, and `Facts`, which derives the facts held
at that moment declared cut. In the visual form the composition passes the
live report's sink, so the frame draws the kind bars and notes as they grow
([frame.md](./frame.md)); the agent form passes none.

**The listing is shared.** `Result.Files` is every listed file by path, with
its size, mtime, role and, for a Go test file, the source it names. It is
filled once, when the pass returns, and never enters the document: activity
ranks over it at the join, so the walk-seen filter is this listing
([activity.md](./activity.md)).

**Both forms run it.** The agent form states it under `inspect`; the visual
form draws it below the view ([view.md](./view.md)) and, while it works, in the
frame.

## Gotchas

- The pass reads files the count skips: images, archives and binary
  documents are on the count's deny-list, but phase 3 opens them for their
  head and, on a size collision, hashes them.
- `notInspected` in the document is the walk's file count minus the inspected
  files. It includes the files of skipped directories and the unreadable and
  vanished ones. It is null, never negative, when the pass inspected more files
  than the walk counted: the directory witnesses rule that out on a filesystem
  whose timestamps change with its entries, but a coarse timestamp can miss an
  entry created in the same tick.
- A directory's ctime changes on any entry change and on chmod, so a chmod
  between the walk and the pass skips the directory too, and so does an
  editor that saves by renaming a temporary file.
- Only the duplicates treat the links of one inode as one file. The kinds,
  `Inspected` and `Bytes` count every link, as the walk's totals do.
- A `.md` file whose role is test or vendored is `code`, so its links and
  tasks are not counted.
- A line longer than the 64 KiB read buffer arrives in pieces: only its first
  piece can open a fence or a task, and a link split across two pieces is not
  counted.
- The pass holds one listed file per inode of at least one byte by size until
  the listing ends, so its memory grows with the file count.
- `paired` is computed per directory from the listing; the visible package
  rule needs only whether the directory holds a `*_test.go`.

## Related

- [measure.md](./measure.md): phase 2, whose listing discipline this pass
  repeats.
- [scan.md](./scan.md): the walk's filters and `Snapshot.Dirs`.
- [role.md](./role.md): the role that splits text into code and text.
- [agent.md](./agent.md): the `inspect` key and the accounting.
- [overview.md](./overview.md): where phase 3 sits in a run.
