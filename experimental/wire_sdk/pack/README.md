# How much W&B source can share a grammar?

The template archive reconstructs all 766 input files byte for byte in
**1,258,573 bytes**, 9.16% smaller than compressing the whole source tree
as one zlib stream. Most of the savings against plain text already come from
zlib. The incremental gain from the grammar is 126,949 bytes.

## Reproduce

Run from the repository root with Python 3.12 and Git. No dependencies, network
or credentials are needed. The default command packs and decodes both formats
in memory, checks every path and file body, and prints JSON.

```sh
python3 -B -S -m experimental.wire_sdk.pack
python3 -B -S -m unittest experimental.wire_sdk.pack.test_pack
```

To keep both archives, pass `--out DIRECTORY` to the first command. It creates
`exact.wpk` and `templates.wpk` without overwriting existing files. The archives
contain all selected source, including local edits to tracked files.

```python
from pathlib import Path
from experimental.wire_sdk.pack import decode

files = decode(Path("DIRECTORY/templates.wpk").read_bytes())
print(files["wandb/sdk/wandb_run.py"][:100])
```

Decoding needs only the standard library and the decoder. It returns a mapping
of relative paths to bytes. It never executes or writes recovered source.
Use trusted archives, as the in-memory decoder has no allocation limit.

## Rebuild and run on loopback

The [executable check](verify.py) requires a trusted checkout with unchanged
tracked files in `core/`, `wandb/` and `tests/`, a local Go toolchain matching
`core/go.mod` and cached Python test dependencies. It never accepts an external
archive. To run with a populated uv cache, use

```sh
uv run --offline --no-project --python 3.12 --with wandb==0.31.3 --with numpy \
  --with pytest --with pillow --with fastapi --with uvicorn \
  python -B -m experimental.wire_sdk.pack.verify
```

The verifier packs the checkout in memory, checks the decoded bytes and
writes those 766 reconstructed files to a temporary tree. It copies remaining
dependencies, including generated bindings, vendor code, monitor sources and
tests, from the checkout. It builds `wandb-core` there with vendored modules,
CGO disabled and Go module downloads disabled. An isolated child process checks
the imported Python package and core binary paths before invoking the existing
[capture harness](../capture.py) against a localhost receiver with fake credentials.
The wheel supplies dependencies. The temporary tree is removed on exit.

The rebuilt client ran 17 training cases, 12 held-out cases and 8 probes.
Their original assertions passed. For training cases and probes the verifier
also matched all 316 labeled calls, 64 states, 20 templates, 3 GraphQL documents
and 8 argument bindings to [the saved traces](../traces.json). Generated IDs
and batch timing can vary. This checks selected behavior after restoring the
source. It does not run the full suite, exercise LEET interactively or execute
the compressed representation directly.

### Execution coverage

Append `--coverage` to the verifier command to trace Python line events and build
Go with `-cover`. The child process starts `sys.monitoring` before importing W&B.
The Go service writes counters inside the temporary directory. The verifier
runs the toolchain's `cmd/covdata textfmt` from local source, then counts only
paths in the reconstructed corpus. No coverage artifacts are uploaded or kept.

One macOS arm64 run with Python 3.12.12 and Go 1.27.5 produced these counts
across the 29 test cases and 8 probes together.

| Language | Restored files reached | Execution observed |
| --- | ---: | --- |
| Python | 281 / 442 (63.6%) | 16,275 distinct file and line pairs |
| Go | 151 / 324 (46.6%) | 3,162 / 24,171 profiled statements (13.1%) |

Python includes import and class-definition lines. A single line event counts
as a file hit. Go counts statements in blocks with nonzero counters and only
credits a file if at least one statement ran. The profile included 308 of the
324 Go files. Build tags, platform-specific files and packages outside the
binary affect that denominator. The results can vary with dependencies and
timing. They do not measure branch coverage or parity across the rest of the SDK.

## Measurement

Measured on the production files at `e9b0f901811c` with Python 3.12.12 and
zlib 1.2.12. The encoder reads the working tree in `git ls-files` order.
The 442 Python and 324 Go files occupy 5,707,288 bytes. All three rows include
the path and byte-length manifest. Each uses one zlib level 9 stream so the
baseline also benefits from repetition across files.

| Representation | Before zlib, bytes | Stored bytes | Reduction vs compressed source |
| --- | ---: | ---: | ---: |
| Source with manifest | 5,742,226 | 1,385,522 | — |
| Exact line dictionary | 5,022,685 | 1,362,986 | 1.63% |
| Line dictionary with parameterized templates | 3,548,379 | 1,258,573 | 9.16% |

The archive counts include dictionaries, references, arguments, framing and a
four-byte version tag. The table excludes encoder and decoder implementations.
The comparison measures representation size. It establishes neither behavioral
equivalence between different functions nor how much code can safely be deleted.

## What is shared?

1. Intern each physical line, preserving whitespace, comments and line endings.
   Of 182,181 occurrences, 98,420 are distinct. Even a blank line can repeat.
2. For each distinct line, turn identifier-like words and simple literals into
   positional arguments. Keep keywords, punctuation, spacing and the remaining
   bytes in the template. For instance, `return self.fetch(uid)` and
   `return self.load(key)` can both use `return self.□(□)`.
3. Intern the templates and arguments separately. There are 43,861 distinct
   shapes including lines without slots. Of these, 5,863 templates span
   60,422 distinct lines. The 235,011 argument occurrences use 29,477 distinct
   byte strings. Each original argument must still be stored or referenced.

This is lexical matching. The patterns skip ordinary comments and multiline
strings, but can misclassify syntax such as escaped quotes or Unicode names.
A match has no implications for binding, control flow or side effects. Exact
reconstruction depends on the bytes in the slots, independent of token meaning.

## Scope and format

[The selector](./__main__.py) includes tracked `.py` and `.go` files under
`wandb/`, `core/cmd/wandb-core/`, `core/internal/` and `core/pkg/`. It skips
vendor, generated protobuf and GraphQL trees, generators, tests, fixtures,
mock packages, LEET test helpers and the dedicated system monitoring code
(`monitor/`, `systemmetrics/`, `filestream/updatestats.go`). Common transport
and initialization files remain intact, even when they contain monitoring
branches. The LEET UI is included because the same `cmd/wandb-core` binary
ships its subcommand. The Rust monitor and other language clients fall outside
these roots.

The [codec](./__init__.py) writes `WPK1`, then a zlib stream starting with
one JSON line containing the manifest and section lengths. Exact archives
store line references and a NUL-separated line table. Template archives store
line references, template references, template table, argument references and
argument table. In each reference stream, unsigned LEB128 zero consumes a new
entry and a positive integer indexes a previously consumed entry from one.
Byte 1 marks a slot in a template. Source files containing NUL or byte 1 are
rejected. The archive preserves file bodies and paths only.
