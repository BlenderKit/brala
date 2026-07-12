# brala

`brala` CLI validates and benchmarks [Remote Asset Libraries][ral]
for [Blender][blender] served over HTTP(S) from a terminal and/or CI.

`brala` is useful to developers and administrators of
[Remote Asset Libraries][ral] as it can:

- **validate** library metadata (`brala check`)
- **benchmark** download speed of manifests, assets, and thumbnails (`brala bench`)
  - nice colored graphs break down the download time into:
    - redirect time
    - time to first byte
    - actual download time
- provide nice info about **redirects** (if present) including time and URLs -
  super useful for dynamic library implementations using object storage
- validate real file **checksums** against library manifest
- provide color-coded output optimized for fast **human reading**
  - output can also be easily redirected - colors are disabled
    automatically without hindering readability
  - progress is logged to `stderr` so you can pipe and script easily
- optionally **dump** a self-contained JSON file with the full run data
  (`brala bench -O <dir>`) and **re-view** it later without re-fetching
  (`brala bench-view <file.json>`)
- suitable for **CI** use to gate releases or monitor performance over time
  - exits non-zero on any validation, network, or hash error
  - archive `brala bench -O` JSON dumps as artifacts for trending; use
    `--seed` to keep samples comparable across runs

**tl;dr**: If you're developing and/or operating [Remote Asset Libraries][ral],
`brala` can probably help you to do it faster, pinpoint performance
bottlenecks, and ensure it stays working.

Contributions are welcome, just open an Issue or PR :)

[blender]: https://www.blender.org/
[ral]: https://projects.blender.org/blender/blender/issues/134495


## Build

Requires Go 1.22+.

```sh
go build -o brala .
```

Or install into `$GOBIN`:

```sh
go install github.com/BlenderKit/brala@latest
```

## Usage

```
brala check <url>                    validate metadata and page structure
brala list-files <url>               print asset file paths from the manifests
brala list-files <url> -f url        print absolute URLs instead of paths
brala list-files <url> -f bk_asset_uuid  print BlenderKit asset UUIDs (de-duplicated)
brala bench <url>                    benchmark download performance
brala bench <url> -t assets,thumbs   benchmark assets and thumbnails
brala bench <url> -O <dir>           also dump full run data as JSON into <dir>
brala bench-view <file.json>         re-print the summary of a dumped run
```

### Examples

```sh
# Validate the chain (meta -> asset-index -> all pages), verifying hashes.
brala check https://example.com/library/

# List every asset file path declared in the manifests, one per line.
brala list-files https://example.com/library/ > files.txt

# Print absolute URLs instead of relative paths.
brala list-files https://example.com/library/ -f url

# Print de-duplicated BlenderKit asset UUIDs, comma-separated on one line
# (handy as a CI job matrix input). BlenderKit libraries only.
brala list-files https://example.com/library/ -f bk_asset_uuid --oneline

# Benchmark 20 random thumbnails, verifying SHA-256 against the manifest.
brala bench https://example.com/library/ -t thumbs --count=20

# Benchmark 5 asset files without hash verification (faster CPU-wise).
brala bench https://example.com/library/ -t assets --count=5 --checksum=false

# Benchmark a library that doesn't (yet) pass `brala check`.
brala bench https://example.com/library/ --check=false

# Benchmark everything, with a deterministic sample.
brala bench https://example.com/library/ --seed=42

# Benchmark thumbs and assets only (skip manifests).
brala bench https://example.com/library/ -t thumbs -t assets

# Bench and also dump a self-contained JSON record into ./runs/ for later analysis.
brala bench https://example.com/library/ -O ./runs

# Replay the summary from a previously dumped run, without re-fetching anything.
brala bench-view ./runs/brala_bench_example.com_library_2026-05-27_143052.json
```

### Common flags

| Flag                  | Default      | Notes                                              |
|-----------------------|--------------|----------------------------------------------------|
| `-t, --target T`      | `all`        | Bench targets: `manifests`, `thumbs`, `assets`, `all`. Repeatable or comma-separated. |
| `-n, --count N\|all`  | `20`         | Sample size for thumb / asset targets. `0` to skip. |
| `--concurrency N`     | `1`          | Parallel workers. Sequential gives the cleanest timings. |
| `--seed N`            | random       | Make `--count` sampling reproducible.              |
| `--checksum`          | `true`       | Verify SHA-256 of fetched items. `--checksum=false` to disable. |
| `--check`             | `true`       | Bench only. Validate library structure like `brala check` (bench is a check superset). `--check=false` to disable. |
| `-O, --result-dir D`  | _unset_      | Bench only. Write a self-contained JSON dump of the run into `D` (created if missing). Filename includes host, path slug, and timestamp. Existing files are never overwritten. |
| `-f, --format F`      | `path`       | `list-files` only. What to print per file: `path`, `url`, or `bk_asset_uuid` (BlenderKit asset UUID parsed from the path, de-duplicated). |
| `--oneline`           | `false`      | `list-files` only. Join all entries with commas onto a single line. |
| `--timeout DUR`       | `60s`        | Per-request timeout (e.g. `30s`, `2m`).            |
| `--insecure`          | `false`      | Skip TLS verification.                             |
| `--user-agent STR`    | `brala/<ver>` | Override the `User-Agent` header.                 |
| `-v, --verbose`       | _off_        | Increase log verbosity. Repeatable: `-v` adds a per-item response-header block, `-vv` enables debug tracing. |
| `-q, --quiet`         | _off_        | Decrease log verbosity. Repeatable: `-q` hides the gray detail lines, `-qq` shows only warnings/errors. |

Per-request timings reported: `DNS`, `Connect`, `TLS`, `Redirect`, `TTFB`,
`Download`, `Total`, plus connection-reused flag and the full redirect chain.

## Exit codes

- `0` — all checks/benchmarks passed
- `1` — validation, network, or hash-mismatch error

