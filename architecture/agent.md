# Agent

How a plan becomes the JSON document a program reads: the shape, the meaning of
each key, and the values a run that cannot prove a quantity leaves out.

Read this when: changing the document, adding a key, or changing which stream
or flag selects it.

## Key files

| File | Purpose |
|------|---------|
| `internal/agent/agent.go` | `Request`, `Document`, `Totals`, `Type`, `Role`, `DirEntry`, `FileEntry`, `FoldedEntry`, `Child`, `Accounting`, `Encode`, `row`, `child`, `roles`, `accounting`, `lines`, `foldedName`. |
| `internal/agent/activity.go` | `Activity`, `ActiveFile`, `active`: the `inspect.activity` key ([activity.md](./activity.md)). |
| `internal/agent/inspect.go` | `Inspect`, `KindShare`, `Extension`, `KindFacts`, `Pixels`, `Dimensions`, `Zip`, `Words`, `Markdown`, `Go`, `Duplicates`, `Group`, `Place`, `Note`, `Location`, `inspected`, `kindFacts`, `duplicates`: the `inspect` key. |
| `internal/app/run.go` | `writeAgent`, `content` and the `form == tui.Agent` branch of `Run`. |
| `internal/inspect/inspect.go` | `Result` and its parts: phase 3's facts the encoder reads ([inspect.md](./inspect.md)). |
| `internal/app/options.go` | `Request.JSON`, `Options.Form`, `Options.formOf`. |
| `internal/tui/style.go` | `Form`, `Agent`, `DetectForm`. |
| `internal/plan/plan.go` | `View`, `Entry`, `Item`, `Totals`: the facts the encoder reads. |

## Flow

```text
app.Run
  form = opts.formOf(out, req.JSON)      -json, else DetectForm
  walk, count, plan.Plan                 the same facts the visual form draws
  form == tui.Agent ?
    content(ctx, snapshot, planned)      phase 3, when phases 1 and 2 finished
    writeAgent(out, store, root, req.Timeout, planned, facts)
      agent.Encode(Request{Root, Limit, View, Inspect, Activity})
      out.Write(document + "\n")
      store.Finish(storeTail)
    return
  renderer.Lines, frame.Erase, write     the visual form
```

The encoder reads one `plan.View`, and phase 3's `inspect.Result` when the pass
ran, and writes one JSON object. It adds no ordering and no unit: the plan
and the pass already chose the order, and the document states them. The one
rounding it applies is `plan.Share`, the plan's own rule, to each kind's
share. No frame is drawn, so a program's stream never holds a
cursor move or an escape byte.

## The document

```json
{"root":"/notes/people",
 "totals":{"files":3,"bytes":152,"lines":11,"bytesExact":true,"linesExact":true,"typesMore":0},
 "types":[{"ext":".md","files":3,"share":100}],
 "roles":[{"role":"docs","files":3,"lines":11,"share":100}],
 "entries":[{"name":"cleo.md","path":"cleo.md","kind":"file","depth":0,"bytes":67,"exact":true,"lines":4}],
 "inspect":{"unreadable":0,"vanished":0,"skippedDirs":0,
  "kinds":[{"kind":"text","files":3,"bytes":152,"share":100,"extensions":[{"ext":".md","files":3}],"extensionsMore":0,
   "facts":{"words":{"files":3,"words":24},"markdown":{"files":3,"links":2,"brokenLinks":1,"uncheckedLinks":0,"openTasks":1,"unlinked":1}}}],
  "duplicates":{"files":0,"bytes":0,"exact":true,"unhashed":0,"groups":[],"groupsMore":0,"where":[],"whereMore":0},
  "notes":[{"kind":"text","quantity":1,"unit":"links","what":"broken links","where":[{"path":".","count":1}],"more":0}]},
 "accounting":{"stopped":"none","measured":3,"notScanned":0,"skipped":0,"unknown":0,"unreadable":0,"unreadableDirs":0,"ioErrors":0,"changedDirs":0,"otherFilesystems":0,"excluded":0,"reused":0,"inspected":3,"notInspected":0}}
```

`Encode` writes the object on one line, and `writeAgent` ends it with one LF, so
a reader gets one record per run. The sample above shows one of the three rows
of that view. The keys are:

- `root`: the resolved directory the run inspected.
- `totals`: the file count, the byte total, the line total, two exactness
  flags, and `typesMore`, the number of file types the census left out.
- `types`: at most six file types, largest by file count first. `ext` is the
  final extension with its dot, or `""` for a name without one.
- `roles`: every role the run saw, ordered by proven lines. `files` is the
  role's file count, `lines` its proven lines and `share` their rounded
  percentage of `totals.lines`; `lines` and `share` are null when the count
  proved no file of the role ([role.md](./role.md)).
- `entries`: the planned rows in the planner's order. `kind` is `dir`, `file`
  or `folded`.
- `inspect`: phase 3's facts, absent when the pass never started.
- `accounting`: what the run proved and what it did not.

A directory row states its subtree's `files`, `bytes` and `share`, its
`children` (at most six) and `more`, the children that did not fit. A file row
states its own `bytes` and `lines`. A folded row states the summed `files`,
`bytes` and `share` of the top-level entries that got no row, their `names` in
byte order, `more`, the root's own files the walk kept no name for (beyond
its six largest children), which its `files` and `bytes` include, and a
`name` of the form `+N smaller`, N being the names plus `more`. The top-level
entries therefore sum to `totals.files` and `totals.bytes`, a file entry
standing for one file. Every row carries `exact`,
which is false when its `bytes` is a lower bound.

A child states `name` and `kind`. A directory child states `files`, a null
`lines`, and `exact`, which is false when `files` is the lower bound the walk
holds for a subtree it has not finished. A file child states `lines`, a null
`files`, and no `exact` key.

**`filesystem` states the device.** The object is `total`, `used` and `avail`
bytes of the filesystem that holds the root, the quantity `df` prints. It is
present only when the run's totals are lower bounds, because then the device
holds what the run could not reach; an exact run states no device, and so does
a platform that cannot report one. The run's own `bytes` are a part of this
number, never a second quantity beside it.

**`inspect` states phase 3** ([inspect.md](./inspect.md)) as a bounded
summary: the document stays a few kilobytes at any tree size. Every total is
exact; a bounded list holds the largest items, and a `more` key counts the
items it left out.

- `unreadable`, `vanished`, `skippedDirs`: the files phase 3 could not stat,
  open or read; the files gone, swapped or changed since the listing; and the
  directories it skipped because they are no longer the ones the walk listed.
  None is a failure.
- `kinds`: each kind with an inspected file, by bytes, then files, then kind
  order. `files` and `bytes` are the inspected files of the kind, `share` is
  `plan.Share` of `totals.bytes`, `extensions` lists the 6 largest final
  extensions by file count and `extensionsMore` the rest, and `facts` holds
  the kind's one section, absent for video, audio, document and other:
  - image `pixels`: `decoded`, and `min` and `max` `{width, height}` by pixel
    count, null while `decoded` is 0;
  - archive `zip`: `archives` decoded, and their `entries` and
    `unpackedBytes`, null while `archives` is 0;
  - text `words`: `files` read whole and their `words`, null while `files` is
    0; and `markdown` when a note was read: `files`, `links` (relative links
    inside the root), `brokenLinks` and `uncheckedLinks` (a symlink on the
    way; both are part of `links`), `openTasks`, and `unlinked`, null unless
    the pass finished, skipped nothing and read every note;
  - code `go`: `modules`, `packages` (directories holding a Go source file),
    `untested` (packages without a `*_test.go`), `files` (Go source files) and
    `paired` (source files a test file names).
- `duplicates`: `files` (copies beyond the first; the links of one inode are
  one file), `bytes` (the bytes they waste), `exact`, `unhashed` (colliding
  files not summed), the 8 groups that waste the most as
  `{bytes, sha256, paths, more}` with at most 6 paths, the original first,
  and `groupsMore`; and `where`, the 6 directories holding the most copied
  bytes with their `files` and `bytes`, and `whereMore`.
- `activity`: what is hot ([activity.md](./activity.md)). `source` is `git`,
  `mtime` or `size`; `git` is what became of the log: `absent`, `not-a-repo`,
  `shallow`, `failed`, `cut` or `ok`. `commits`, `skippedBots` and
  `skippedMass` count the log's kept and skipped commits, null unless `git` is
  `ok`. `files` lists the 8 top ranked files as
  `{path, bytes, churn, commits, tests}`, where `churn` and `commits` cover the
  file and the test files that travel with it and are null unless the log
  ranked; `churn` alone is null when a binary change left its lines unproven,
  and such files follow every file with a proven churn, by `commits`. `tests`
  counts those test files for a Go source file and is
  null for any other file, where pairing does not apply; `filesMore` counts
  the rest. `anchors` lists at most 8 project-level anchors (the root's README
  and manifests, a top-level docs index, `cmd/*/main.go`), `anchorsMore` the
  rest.
- `notes`: every finding as `{kind, quantity, unit, what, where, more}`.
  `kind` is a kind or `all`, `unit` is `bytes`, `links`, `tasks`, `notes` or
  `packages`, and `where` lists the 6 directories with the largest `count`,
  `.` for the root; `more` counts the rest. With `more` at 0 the counts sum to
  `quantity`.

## Behavior

**Numbers are exact integers.** A byte count, a line count, a file count and a
share are the planner's own value. `-bytes` changes the visual form only, so it
never changes this document.

**An absent value is not a zero.** `lines` is `null` when the count did not
prove a value for that file, and a directory child has no `lines` value at all,
because a line count does not belong to its kind. A row's `exact` is false when
its `bytes` is a lower bound; a child's `exact` is false when its `files` is one,
and a file child carries no such key because it states its own bytes. A reader
that sees no value must report that it has none.

**`accounting` states the completeness.** `stopped` is `none` when every phase
finished, else the first phase that stopped: `walk`, `count` or `inspect`.
`cause` says why, `deadline` or `interrupt`, and is absent when no phase
stopped. `limit` names the deadline that phase obeyed and is absent when no
phase stopped, the run had no deadline, or the cause is an interrupt.
`inspected` counts the files phase 3 read the kind of, and `notInspected` is
`files - inspected`, or null when the pass inspected more files than the walk
counted, so no difference is proven; both are absent when the pass never
started. `stopped` names `inspect` too when only the git log was cut. `measured`, `skipped`, `unknown`, `unreadable`, `unreadableDirs`, `ioErrors`,
`changedDirs`, `otherFilesystems`, `excluded` and `reused` are the same counts
the visual footer prints. `ioErrors` counts the entries every phase skipped
for an I/O error (`EIO`, a failing disk), apart from the permission refusals;
while it is above zero `bytesExact` and `linesExact` are false. `changedDirs` counts the directories the count found
gone, refused, swapped or changed since the walk; the files the walk counted
in them are in `unknown` ([measure.md](./measure.md)). `excluded` is always present, 0 when nothing was left out.
`exclude` lists the patterns the run obeyed in command-line order, with each
`-X` file's lines in place, and is absent when none was given. An exclusion
never lowers `files`, `bytes` or `lines` to a bound.
`notScanned` is `files - measured - skipped - unknown`, which is the file count
the count phase never dispatched. A run whose `unreadableDirs` or
`otherFilesystems` is above zero states lower-bound `files`, `bytes` and
`lines` without naming a stopped phase.

**One document per run.** `types` and `entries` are always arrays, empty when
the run found nothing, never `null`, and so are `inspect`'s `kinds`, `notes`,
`extensions`, `groups`, `where` and `paths`. A command that wants a compact answer
pipes the document through `jq`.

**A failure is an error.** An entry of an unknown kind fails the encode with
`agent: encode: entry "<name>" has no kind: <n>`; a marshal failure fails with
`agent: encode: …`. `writeAgent` reports either on stderr as one `error:` line
and exits 1. It never falls back to the visual form, so a program never reads a
layout it did not ask for.

## Gotchas

- The folded row has no name in the plan: `plan.Entry.Name` is empty and
  `Folded` holds the names and `More` the unnamed files. The encoder
  composes `+N smaller` from both.
- `share` is the planner's rounded percentage of `totals.bytes`, so the shares
  of the rows need not add up to 100.
- A run that reused stored line counts states `reused` and still reports
  `linesExact`: the count is proven, only older than the trust window.
- The document goes to stdout with the same write-failure rule as the visual
  form: a failed write is an error, exit 1.
- A kind's `bytes` are inspected bytes, so the kinds' shares need not reach
  100 even on a finished pass: a missed file has no kind.
- A cut walk or count means phase 3 never started, so `stopped` names
  `inspect` only when the walk and the count finished.

## Related

- [plan.md](./plan.md): the rows, shares and marks the document states.
- [cli.md](./cli.md): `-json`, `NO_COLOR`, and the streams.
- [tui.md](./tui.md): how the form is detected.
- [view.md](./view.md): the visual form of the same facts.
- [inspect.md](./inspect.md): phase 3, which fills `inspect`.
