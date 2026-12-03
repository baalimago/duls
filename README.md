# `duls` - The filetree inspector

Test coverage: 93.8% 😍👌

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
