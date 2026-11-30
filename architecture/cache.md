# Cache

How duls keeps proven facts between runs, so repeated runs converge on a
complete view: what is stored, the record per directory, the continuous
writer and its one-second tail, the cap and its eviction, crash safety, and
the rule that a cache failure is a miss.

Read this when: changing what is stored, how a fact is keyed or written, how
the store is opened, capped or compacted, or why a run does or does not reuse
facts.

## Key files

| File | Purpose |
|------|---------|
| `internal/cache/cache.go` | `Open`, `Config`, `Store` (`LinesIn`, `FactsIn`, `StoreFact`, `StoreFile`, `Finish`, `Close`), `held`, the layout constants, `Inside`, `settled`. |
| `internal/cache/record.go` | The frame and record format: `encodeRecords`, `decodeRecord`, `readHeader`, `entry` and `merge`. |
| `internal/cache/shard.go` | `shard`: `load` (index the log), `held` (read one directory), `appendFrames`, `compact`, `encodeDir`, `shardOf`. |
| `internal/cache/writer.go` | `queue` and the writer goroutine: `writer`, `drain`, `pause`, `compactOver`, `compactIdle`, `cut`. |
| `internal/cache/priority_linux.go`, `priority_other.go` | `lowerPriority`: the writer's thread gets the idle I/O class and nice 19 on Linux. |
| `internal/measure/measure.go` | `Measured`, `HeldLines`, `Fact`: the count's seam. |
| `internal/inspect/inspect.go` | `Remembered`, `HeldFacts`, `FileFact`, `FileFacts`: phase 3's seam; `orchestrator.reuse` and `remember`. |
| `internal/app/options.go` | `Options.cacheDir`: `$XDG_CACHE_HOME`, or `$HOME/.cache`, then `duls/v1`. |
| `internal/app/run.go` | `openStore`, which turns a store failure into a disabled store; `storeSkip`; `storeTail`, the one-second tail after the answer. |

## What is stored

The store is global and path-keyed: a fact proven by a run at `a/b` is reused
by a later run at `a` or at `a/b/c`. Every entry is one file, by its
directory's absolute path and its name, with its witness (`dev`, `ino`, `size`,
`mtime`, `ctime`) and, each optional:

- its line count, from the count (`StoreFact`);
- what reading it proved, from phase 3 (`StoreFile`): the sniffed kind; an
  image's dimensions; a zip's entries and unpacked bytes; for text read
  whole, its words, open tasks and the relative link destinations as written;
- its sha256, when phase 3 summed it because its size collides.

A fact is reused only for the same witness and only while
`now - written < --refresh`, 7 days (168h) by default. The witness is what
proves the file unchanged; the window is only an outer bound on how long a
proof is trusted. `-r 0` disables the store, reading and writing nothing. A fact whose witness is younger than the settle
window (2 s) is not stored: the file may still be written.

Reuse goes through the same rules as a fresh read. A stored kind of text or
code is mapped again through the role of the path in this run, since a role is
a function of the path below the root. A note's links are resolved again
against this run's root and the tree as it is now (`relinked`), so broken
links and inbound links are never stale. Prose this run must read and the
store lacks, for example a text file a deadline run left above the large-file
cap, is read again. Structure is never stored: every run walks and relists
every directory it reports.

## Layout

```text
$XDG_CACHE_HOME/duls/v1/log-000.log … log-255.log
```

A directory's records live in shard `crc32c(directory path) mod 256`, so the
load spreads evenly and eviction stays local to one shard. Each shard is a log
of framed records:

```text
frame   u32 body length | u32 CRC-32C of the body | body
body    version | written (varint ns) | directory | entry count | entries
entry   name | dev | ino | size | mtime | ctime - mtime | flags | facts
```

A record holds one directory's entries, written at one time: the time of the
oldest fact in it, so a fact may expire sooner, never later. A record with no
entry is a touch: the directory was reused at that time. A directory's
recency is the newest of its writes and touches. No record
exceeds 64 KiB (`recordCap`, 16 blocks): a directory of 20 000 files is split
into several records, so no directory can blow a shard's budget, and the
writer never frames more, which the reader would take for a torn tail: a
note whose relative links alone pass the cap keeps its line count and sum and
loses what reading it proved, a miss, and an entry still too large is not
stored. A later
record of the same directory adds to it: per file, the same witness keeps
every fact either record holds, newer winning, and another witness replaces
the entry, since only the newer facts are true of the file as it is.

| Constant | Value | Meaning |
|----------|-------|---------|
| `shardCount` | 256 | shards, by hash(directory) mod 256 |
| `shardCap` | 1 MiB | one shard's cap, 256 blocks of 4 KiB; the store's cap is 256 MiB |
| `shardLow` | 896 KiB | 7/8 of the cap: where eviction stops, freeing 128 KiB (32 blocks) at once; 224 MiB for the store |
| `recordCap` | 64 KiB | the largest record, 16 blocks |
| `batchCap` | 64 KiB | the largest append |
| `queueCap` | 64 MiB | the facts waiting in memory, in encoded bytes |
| `writeEvery` / `wakeAt` | 1 s / 1 MiB | how often the writer drains, or how much queued wakes it sooner |
| `settleWindow` | 2 s | a younger witness is not stored |

At about 70 bytes per file, the store holds about 3.8 million files. A file's
cost is its name, its witness (about 19 bytes), its line count, a few bytes of
kind and facts, and its directory's record header shared with its siblings;
a summed file adds its 32-byte sha256. Measured: 31 B per file for line counts
alone (119 001 files, `-t 1s` runs), 67 B per file with phase 3's facts and a
sum for every file (250 000 files), and 96 B per file on a Go module cache of
55 825 files where 90 % of files are summed and directories hold 3.7 files on
average, so the long directory paths weigh more.

## Flow

```text
Open(Config{Dir, Root, Refresh, Now, After})
  Dir == "" or Refresh <= 0          -> a disabled store
  Root inside Dir                    -> a disabled store
  MkdirAll(Dir)                      -> error, which the caller turns into off
  start the writer goroutine
count, per directory:  LinesIn(dir).Lines(name, witness)      reuse or read
                       StoreFact(Fact{Path, Lines, W})        queue, never block
phase 3, per directory: FactsIn(dir).File(name, witness)      reuse or read
                        StoreFile(FileFact{Path, W, Facts})   queue, never block
the first fact reused in a directory  queue one touch of it, unless this run
                                      touched it already or gives it facts,
                                      or its last write or touch is < 1 h old
writer, while the run works:
  every writeEvery, or when wakeAt bytes are queued: take the queue,
  encode one record set per directory and one touch per touched directory,
  append per shard in <= 64 KiB batches
  a batch that would take its shard past 1 MiB: compact the shard first
  a slow append (>= 20 ms): back off, 20 ms doubling to 500 ms
  when idle, with or without anything written: compact every shard that is
  over its cap, holds an expired record, or holds more than 2 records per
  directory, each once per run
answer printed
Finish(storeTail = 1 s)              drain what is queued, then stop; return
                                     by the end of the budget whatever the disk does
```

## The writer and the tail

Every fact goes to the queue the moment it is proven. Offering a fact never
blocks: the queue holds at most `queueCap` encoded bytes, and past that a
fact is not persisted, but the run keeps it and its view is unchanged. A
background goroutine owned by the store drains the queue while the run works.

**Scanning has priority.** The writer runs on its own OS thread with the
idle I/O class and nice 19 on Linux, so the kernel serves the scan's reads
first, and it backs off after an append slower than 20 ms, letting the queue
wait in memory instead of competing for a congested disk. Measured on a
disk-backed module cache of 55 825 files with a cold store, where every fact
is written: 2.70 s to the answer with the store off, 2.93 s with the writer
at idle priority, 3.13 s without it (medians of three). With a warm store the
same run answers in 1.5 s, because the count and phase 3 reuse every fact.

**The tail.** The answer prints first. Then `Finish` gives the writer at most
one second (`storeTail`) to append what is still queued, and the process
exits. A batch that would take its shard past 1 MiB is skipped in the tail,
since the tail never compacts: those facts are not cached. A budget spent
before the writer drained returns at once, even when the writer is stuck in
an append: the tail never waits on its one-shot budget timer twice. This
holds for every end: a finished run, a spent deadline, and an
interrupt; a second Ctrl-C still kills the process at once
([cli.md](./cli.md)). What is not written in the tail is not cached. The tail
never compacts.

## Cap, eviction and compaction

**A hard cap.** No append takes a shard past 1 MiB: a batch that would is
preceded by a compaction of its shard, and in the tail, which never
compacts, it is skipped. So no shard exceeds its cap by more than one 64 KiB
batch, and the store never exceeds 256 MiB plus one batch per shard
(256 MiB + 16 MiB).

**Compaction** merges a shard's records into one set per directory. It
drops, in this order:

1. every fact older than the trust window, since an expired record is dead
   weight however recently its directory was used; a directory left with no
   fact is dropped whole;
2. then the least recently used directories, until the shard is under
   896 KiB. A directory's recency is the newest of its writes and its
   touches, so a subtree reused every day but never rewritten stays.

Compaction folds a directory's touches into one, kept beside its facts. It
runs on the writer, before an append that would overfill a shard, and when
the writer is idle, whether or not the run wrote anything, for every shard
that is over its cap, holds a record older than the window, or holds more
than two records per directory (the count, phase 3 and the sums each write
their own), each shard once per run. That is how a store left over its cap by
an older binary or a crash heals. A compaction writes a temporary file and
renames it over the shard, so a crash leaves the old log or the new one.

**Touches.** Reusing a directory's facts would otherwise leave no trace on
disk, and after the process exits the directory would look as old as its
last write. So the first fact reused in a directory queues a touch, a
record of the directory and the time with no entry, a few dozen bytes. A
directory gets at most one touch a run, none when the run gives it facts,
since that write is newer, and none when it was written or touched less than
an hour ago (`touchEvery`): recency finer than that buys eviction nothing,
and every touch costs a record. Touches go through the same queue and
writer.

## Crash safety and failure

Every record carries its own CRC-32C. Loading a shard reads records from the
start and stops at the first frame that runs past the file or fails its
checksum: a torn tail, from a crash in the middle of an append, is ignored,
and the next append first cuts it, so its records are reachable. A record
read back for a lookup is checked again.

No cache call returns an error to the run. `Open` may fail, and the caller
then opens a disabled store. An append or a compaction that fails leaves the
log as it was and the facts uncached. A cache problem never changes the view,
the exit code, or stderr. Two runs writing the same store at once append
safely (`O_APPEND`); a compaction by one may drop the other's latest records,
which costs a re-read.

## Overlap

A store inside the scanned root stays open, and the composition passes its
directory to `scan.WalkOptions.Skip`, so the walk neither lists it nor counts
the files it writes while the run works. A root inside the store's
directory, or equal to it, disables the store.

## Gotchas

- The witness a fact carries is the listing's, the same one the count and
  phase 3 check before and after they read; a file that changed is never
  stored.
- `cache reused` in the footer counts the count's reused line counts; phase
  3's reuse shows only as speed.
- `io errors`, unknown and vanished files store nothing.
- Nothing is versioned before the first release: the store's directory
  moves only at a release, and `recordVersion` stays 1 while the format
  changes in development. A stale record is a miss, or the store is deleted
  by hand.
- The store shares `duls/v1` with release v0.1.1, whose store writes
  `shard-NNN.bin` and `tmp-*` files and, past 32 MiB, prunes every `shard-*`
  file. This store's files are `log-NNN.log`, and its compaction's temporary
  files `log-tmp-*`: neither version names, opens or removes the other's.
- Compaction judges expiry by this run's `--refresh`: a run with a short
  window drops the older facts of the shards it compacts.
- Deleting the store changes speed and the footer's `cache reused` token,
  never a file count, a byte total, or a row.

## Related

- [measure.md](./measure.md): the count that proves a line count.
- [inspect.md](./inspect.md): phase 3, which proves per-file facts and reuses them.
- [cli.md](./cli.md): `-r` and `XDG_CACHE_HOME`.
- [scan.md](./scan.md): `WalkOptions.Skip`, which leaves the store's directory out.
- [errors.md](./errors.md): why no cache failure reaches stderr.
