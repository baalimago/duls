# `duls` - The filetree inspector

Test coverage: 92.0% 😍👌

<div align="center">
  <img src="img/duls-demo.gif" alt="Hyper-optimized filetree inspector. Focusing on whats important, within when you want it.">
  <p>Hyper-optimized filetree inspector. Focusing on whats important, within when you want it.</p>
</div>

A bit of `du`, a bit of `ls`. An adaptive and _very fast_ way to analyze a filetree, starting at `cwd`.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/baalimago/duls/master/setup.sh | sh
```

Or build from source:

```sh
go install github.com/baalimago/duls@latest
```

## Use

Very simple:

`duls ->`

```
$ duls
  ✓ walk <0.1s   ✓ count <0.1s   ✓ inspect <0.1s
████████████████████████████████████████████████████████████████████████████████████████████████████████████████████████

  135 files · 1.1 MB · 24.1k lines
  types  62% .go · 30% .md · 3% .sh · 1% (none) · 1% .gif · 1% .mod · +2 more
  lines  40% source · 37% test · 22% docs · <1% other · <1% config · <1% generated
  entry                        files     size  share largest inside, without a row of its own
  ■ internal                        81 565.2 kB    50% integrationtest 18 · inspect 9 · scan 16 · view 4 · app 7 · meas…
  ■   integrationtest               18  96.9 kB     9% cli 14 · itest 4
  ■ img                             19 230.4 kB    20% duls-demo.gif ? · duls-demo 17 · duls-demo.tape 82
  ■ architecture                    16 138.9 kB    12% inspect.md 273 · scan.md 245 · overview.md 227 · agent.md 212 · …
  ■ worklogs                         9 136.2 kB    12% 2026-10-24-scan-redesign 9
  ■   2026-10-24-scan-redesign       9 136.2 kB    12% README.md 511 · phase-7-run.md 244 · phase-1-walk.md 263 · phase…
  ■ AGENTS.md                        -  25.8 kB      - 464 lines
  ■ cmd                              2  16.8 kB     1% duls 2
  skipped 1 · cache reused

  inspected 135 of 135
  code      ██████████▍           52%     89  .go .sh .sum · 1 Go module · 16 packages
  text      █████▌                28%     45  .md (none) .mod +1 · 47.3k words · 141 links
  image     ████                  20%      1  .gif · 1400×500
  hot  internal/scan/walk.go 1.7k · internal/measure/measure.go 1.3k · internal/plan/plan.go 1.1k (git, 8 commits)

  text            21  notes with no inbound link  worklogs/2026-10-24-scan-redesign 8 · img/duls-demo/notes/decisions 3…
  code             2  Go packages without a test  . 1 · internal/integrationtest/itest 1
```

The first line times each phase while it runs. The size view follows it, and
below it phase 3: what the content holds, by kind, what is hot, and what
stands out. The report draws live while the run works and prints whole at the
end; a terminal too short for it shows the phase line, the strip and the
totals until then.

## What it counts

duls stays on the filesystem of the directory it inspects. A mount below it,
such as `/proc`, `/sys`, `/run`, a tmpfs `/tmp` or a second disk, is not
entered: its entries belong to that filesystem, so every total above it is a
lower bound and the footer counts it as `other filesystems N`. That keeps a
virtual file's apparent size out of the view: `/proc/kcore` reports 128 TiB
and stores nothing.

Sizes are apparent bytes, the size the filesystem reports for a file, so they
compare with `du --apparent-size -x`. `--exclude` takes ncdu's patterns: a glob
tested against the absolute path and every suffix after a `/`, so
`--exclude node_modules` leaves out every directory of that name. The footer
counts what it left out, and the totals stay exact. Hidden entries are left out unless
`--all` is set and `du` counts them, so pass `-a` to compare like for like; on
a developer machine `.git`, `.cache` and `.local` are most of the tree. A line
count comes from a second pass over the files the view can show, bounded by
`-t`.

The `lines` line splits the counted lines by the role each file plays:
`lines  40% source · 30% test · 15% docs · 8% config · 4% generated · 3% vendored`.
A role comes from the path alone, never the content: `vendor/` and
`node_modules/` are vendored, lockfiles and `*.pb.go` are generated, `*_test.go`,
`*.test.ts`, `test_*.py` and anything under `tests/` or `__tests__/` are tests,
and so on. A role the run could not count prints `? <role>`. The JSON document
carries each role's file count and proven lines under `roles`; they are exact
when `totals.linesExact` is true. [architecture/role.md](architecture/role.md)
lists every rule.

After the count, inside the same `-t` deadline, duls reads file content and
states measured facts only. The JSON document carries them under `inspect`.
Each file gets a kind from its content (image, video, audio, document,
archive, code, text, other), with image dimensions, zip entries, words,
markdown links, broken links and open tasks, Go packages without a test, and
exact duplicates by sha256 (hard links count once), plus a `notes` list of
what stands out, and `activity`: the files recent commits changed most, from
a read-only `git log` that never runs a program the repository configures, or
the newest or largest files when git cannot say, and why. It is a bounded
summary, a few kilobytes at any tree size:
each list holds its largest items and counts the rest. A file it cannot read
is counted, never a failure. `accounting.stopped` names `inspect` when the
deadline cut it.
[architecture/inspect.md](architecture/inspect.md) has the rules.

Ctrl-C stops a run the way a spent deadline does: duls prints what it holds,
the footer says `partial: <phase> interrupt` (`"cause":"interrupt"` in the
JSON), and it exits 0. A second Ctrl-C quits at once.

`df` answers a different question: it counts the blocks the whole device
allocates, including what no walk can reach. That is directories this user may
not read, mounts the walk leaves, the filesystem's own tables, and space no
name holds any more. When a run cannot reach the whole tree it states the
device beside its own totals, so the difference is visible instead of missing:
`filesystem 281.0 GB used of 501.8 GB`. duls prints SI bytes, so this figure is
about 7 % larger than `df -h`'s GiB column.

## Flags

The flags that change what duls shows or how long it takes. Run `duls -h`
for the complete list.

| Flag              | Default | Effect                                                              |
| ----------------- | ------- | ------------------------------------------------------------------- |
| `-a`, `--all`     | off     | Include hidden entries.                                             |
| `--exclude p`     | none    | Leave out what the glob `p` matches, as ncdu does; repeatable.      |
| `-X`, `--exclude-from f` | none | Read exclude patterns from file `f`, one per line; repeatable. |
| `-json`           | off     | Print the JSON document, whatever the stream.                       |
| `-t`, `--timeout` | `2s`    | Run deadline; `0` removes it and the large-file count cap.          |
| `--all-types`     | off     | Disable the extension deny-list when counting lines.                |
| `-bytes`          | off     | Exact byte counts instead of SI units; visual view only.            |
| `-r`, `--refresh` | `168h`  | How long a stored fact stays trusted (7 days); `0` disables the cache. |

The cache lives in `$XDG_CACHE_HOME/duls/v1` (or `~/.cache/duls/v1`): 256
shards of at most 1 MiB, so at most 256 MiB, enough for about 3.8 million
files; a shard over its cap evicts its least recently used directories down
to 7/8. A writer appends what each run proves while it works, and after the
answer the run waits at most 1 s for it to finish. Its files are
`log-NNN.log`, so it shares `duls/v1` with release v0.1.1's `shard-NNN.bin`
files without touching them. The cache's directory moves only at a
release; during development a stale record is a miss. A relative
`XDG_CACHE_HOME` is ignored, as the XDG spec says.

## Development

[`AGENTS.md`](AGENTS.md) is the developer guide and
[`architecture/`](architecture/README.md) holds the contract, one concern
per file. One solid rule:

```sh
make qa # lint plus the full Go test suite
```

must pass with exit code 0.

## License

MIT, see [LICENSE](LICENSE). The view, the palette, and the presentation are
extracted from slivingdoc by the same author.
