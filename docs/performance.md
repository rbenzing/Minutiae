# Records and parser performance (sub-projects 5 and 4, plans 5D and 4H)

Numbers recorded by `BenchmarkIngest`, `BenchmarkOpenArtifact`, `BenchmarkReadRunLines` and the manual
scale test (`go test -tags scale -run TestScale ./internal/records/`, see `docs/testing.md`). The JSON
block below is the record; `TestPerformanceRecordIsConsistent` recomputes every pass or miss from it and
requires each gated decision to follow the numbers. Nothing here is asserted by a timing test.

## Targets (spec section 11) and how each is measured
| Row | Target | Measured as |
|---|---|---|
| `ingest_rate` | >= 40,000 records/s | records divided by the time spent inside `Writer.Add` and `End` (generator CPU excluded) |
| `list_p95_ms` | <= 50 ms | p95 of a 100-row page over the cells of `matrix.list.clean.*` that hit a time-ordered index (none, one to three types, deleted, time window, type + time window, min confidence + type, a page at depth). The set includes `type2` and `type3`, whose plans end in `USE TEMP B-TREE FOR ORDER BY`: they do not get the time order from the index, so a "hit a time-ordered index" cell is not always one that avoids a sort |
| `search_word_p95_ms` | <= 300 ms | max p95 over word and prefix searches (first 100 hits) with a type or a time filter |
| `search_substring_p95_ms` | <= 1000 ms | max p95 over `--substring` searches (first 100 hits) |
| `stats_type_s` | <= 3 s | `Overview` + `Stats --by type` + `IndexStatus`, the work of `records stats --by type` |
| `verify_rate` | >= 3,700 records/s (amendment A10) | records checked by `case verify` (every check P1-P14, R-series, P11 included) divided by its wall time |
| `db_ratio` | <= 1.6 | `artifacts.db` bytes over the row data plus 64 bytes per row (exact definition below) |
| `open_artifact_ms` | <= 1 ms | plan threshold (not a spec target): `OpenArtifact` with 10,000 manifest lines |

Amendment A10 (2026-10-22, coordinator rule C1): `verify_rate` was >= 100,000 records/s. The phases that cannot be made cheaper without weakening a check (`records.integrity_check`, `records.stream`, the artifact re-hash and the audit chain) take 359.48 s at 2,000,000 records (phases-2m), so 1,797.4 s at 10,000,000. The target is 10,000,000 / (1.5 x 1,797.4 s) = 3,709, rounded down to two significant figures: >= 3,700 records/s.

### `db_ratio`, exactly as measured (ruling D45)
`db_ratio = size of artifacts.db in bytes / (rowBytes + 64 * n)`, where `n` is the number of records
and `rowBytes` is the sum over every record of the bytes of its summary, body, payload JSON, source path
and locator (`recordstest.RowBytes`). The size is the file as `os.Stat` reports it after the ingest has
ended: free pages, the full-text indexes, every secondary index and the audit-side tables of the case
database are all inside it.

This differs from the spec's wording ("the sum of row data"): the spec does not say whether the fixed
columns of a row (id, type, artifact, times, confidence, flags) count as data. Counted as data they
would make the target easier, counted as overhead they would make it harder with no way to tell the two
apart. The measurement therefore adds a flat 64 bytes per row for those columns to the denominator, a
stated and constant allowance, and every run is judged against it. The number is not the spec's ratio
under another reading; it is this definition, and a change of it is a change of this document.

### Verify spill and the OS temp directory (rulings D46, D50, D52)
Implemented in the scale harness (5D-5b). The harness samples the size of `<case>/tmp` every 500 ms
while `case verify` runs (`verify_tmp_bytes`, and `verify_scratch_bytes` for `<case>/tmp/verify-*`
alone). Both are lower bounds and a sample of 0 is "not measured", never "nothing spilled": SQLite
spill files need not be visible as directory entries (they are unlinked on Linux and removed at close
on Windows). Spill is therefore measured two ways and the record says which one produced each number:

1. OS temp directory unchanged (`ostemp_added_<phase>`): the directory the process uses as its temp
   directory is listed (every file, with its size) before and after the `ingest`, `reindex` and
   `verify` phases, and the two listings must be equal. The run refuses to start unless `TMP`, `TEMP`
   and `TMPDIR` point to a directory under the scale directory and outside both cases, so the listing
   covers this run only. A difference fails the run; it is a leak of evidence text and a defect, not a
   number. A recorded 0 means "no file appeared in or vanished from the directory between the two
   listings" (the run record names the measured directory as `os_temp_dir`); a file created and removed inside the phase is not seen (the unit-level watcher in
   `internal/records/tempspill_test.go` polls for those, and its limit is stated there).
2. Size of the scratch space inside the case: `verify_scratch_bytes`, the largest size of
   `<case>/tmp/verify-*` the 500 ms sampler read while verify ran. It is read through directory
   listing only: a reading at cleanup or through open handles is not implemented, so a spill whose
   files are not visible by name stays "not measured".

### Peak memory (ruling D50)
`peak_rss_<phase>_bytes` is the peak resident set of the whole test process when the phase ended
(Windows: peak working set; Linux: `VmHWM`; other platforms: not measured). It is a high-water mark
of the process, so a phase run alone (ingest in one run, reindex in another on the copy, verify in
another) reads as that phase's peak, and a phase that follows others in one run reads as "at most this".
`temp_store = MEMORY` keeps SQLite temporary data in memory: if the peak at 10 million records does not
fit the machine, the decision (ruling D50) is to move the scratch space to `<case>/tmp` through
`temp_store_directory` and to document its one-case-per-process assumption beside `docs/limitations.md`
(full-text temporary files).

## Machine
The Task 14m runs (`verify-2m`, `verify-10m`, `search-stats-10m`) and the Task 15d runs (`verify-2m-parallel`, `verify-10m-parallel`) ran on an idle machine: no builder or check ran beside them (the "Background load" paragraph below describes the baseline run only).

Baseline (commit 2724e52): Intel i7-1265U (10 cores, 12 threads), 15.4 GB RAM, NVMe SK hynix PC801 512 GB, Windows 11 Pro, go1.26.8. The spec's reference machine is 8 cores, NVMe, 16 GiB; this one is close in size.

Background load: this is the user's working laptop, not an idle machine. The user's applications and Docker Desktop (WSL) were running during every run, so every figure is what the tool does beside normal desktop load. During the verify run free RAM briefly fell to about 910 MB; the test process held about 70 MB and the rest was outside Minutiae.

## Recorded numbers
```json minutiae-perf-v1
{
  "schema": "minutiae-perf-v1",
  "targets": [
    {"id": "ingest_rate", "op": ">=", "value": 40000, "unit": "records/s"},
    {"id": "list_p95_ms", "op": "<=", "value": 50, "unit": "ms"},
    {"id": "search_word_p95_ms", "op": "<=", "value": 300, "unit": "ms"},
    {"id": "search_substring_p95_ms", "op": "<=", "value": 1000, "unit": "ms"},
    {"id": "stats_type_s", "op": "<=", "value": 3, "unit": "s"},
    {"id": "verify_rate", "op": ">=", "value": 3700, "unit": "records/s"},
    {"id": "db_ratio", "op": "<=", "value": 1.6, "unit": "x"},
    {"id": "open_artifact_ms", "op": "<=", "value": 1, "unit": "ms"}
  ],
  "runs": [
    {
      "commit": "2724e52",
      "label": "baseline",
      "machine": "Intel i7-1265U 10 cores/12 threads, 15.4 GB RAM, NVMe SK hynix PC801 512GB, Windows 11 Pro, go1.26.8",
      "records": 10000000,
      "values": {
        "bench.ingest.batch1000_rate": 1969,
        "bench.ingest.batch20000_rate": 2814,
        "bench.ingest.batch5000_rate": 2452,
        "bench.read_run_lines_s": 1.469758,
        "db_ratio": 3.9014258415427174,
        "get_p95_ms": 172.345,
        "ingest_rate": 1450.9638038965286,
        "ingest_s": 6891.970684,
        "list_p95_ms": 266198.959,
        "matrix.list.clean.artifact_big.p50_ms": 88206.094,
        "matrix.list.clean.artifact_big.p95_ms": 92160.103,
        "matrix.list.clean.artifact_big.samples": 2,
        "matrix.list.clean.artifact_tiny.p50_ms": 0,
        "matrix.list.clean.artifact_tiny.p95_ms": 4.682,
        "matrix.list.clean.artifact_tiny.samples": 200,
        "matrix.list.clean.artifacts3.p50_ms": 181720.124,
        "matrix.list.clean.artifacts3.p95_ms": 181720.124,
        "matrix.list.clean.artifacts3.samples": 1,
        "matrix.list.clean.deep.p95_ms": 4.303,
        "matrix.list.clean.deleted.p50_ms": 0,
        "matrix.list.clean.deleted.p95_ms": 5.538,
        "matrix.list.clean.deleted.samples": 200,
        "matrix.list.clean.minconf+type.p50_ms": 5.19,
        "matrix.list.clean.minconf+type.p95_ms": 13.052,
        "matrix.list.clean.minconf+type.samples": 200,
        "matrix.list.clean.none.p50_ms": 0.696,
        "matrix.list.clean.none.p95_ms": 3.027,
        "matrix.list.clean.none.samples": 200,
        "matrix.list.clean.parser.p50_ms": 330759.78,
        "matrix.list.clean.parser.p95_ms": 330759.78,
        "matrix.list.clean.parser.samples": 1,
        "matrix.list.clean.path+artifact.p50_ms": 88326.27,
        "matrix.list.clean.path+artifact.p95_ms": 88383.622,
        "matrix.list.clean.path+artifact.samples": 2,
        "matrix.list.clean.time+untimed.p50_ms": 436.928,
        "matrix.list.clean.time+untimed.p95_ms": 862.49,
        "matrix.list.clean.time+untimed.samples": 200,
        "matrix.list.clean.time.p50_ms": 344.631,
        "matrix.list.clean.time.p95_ms": 706.135,
        "matrix.list.clean.time.samples": 200,
        "matrix.list.clean.type+time.p50_ms": 40.399,
        "matrix.list.clean.type+time.p95_ms": 240.305,
        "matrix.list.clean.type+time.samples": 200,
        "matrix.list.clean.type1.p50_ms": 1.625,
        "matrix.list.clean.type1.p95_ms": 5.497,
        "matrix.list.clean.type1.samples": 200,
        "matrix.list.clean.type2.p50_ms": 37706.797,
        "matrix.list.clean.type2.p95_ms": 225434.146,
        "matrix.list.clean.type2.samples": 4,
        "matrix.list.clean.type3.p50_ms": 266198.959,
        "matrix.list.clean.type3.p95_ms": 266198.959,
        "matrix.list.clean.type3.samples": 1,
        "matrix.search.prefix.mid.type.p95_ms": 73.469,
        "matrix.search.prefix.mid.type.samples": 200,
        "matrix.search.prefix.mid.type.timeouts": 0,
        "matrix.search.substring.common.p95_ms": 20004.879,
        "matrix.search.substring.common.samples": 6,
        "matrix.search.substring.common.timeouts": 9,
        "matrix.search.substring.mid.p95_ms": 233.52,
        "matrix.search.substring.mid.samples": 200,
        "matrix.search.substring.mid.timeouts": 0,
        "matrix.search.substring.mid.type.p95_ms": 41.429,
        "matrix.search.substring.mid.type.samples": 200,
        "matrix.search.substring.mid.type.timeouts": 0,
        "matrix.search.word.common.time.p95_ms": 20006.149,
        "matrix.search.word.common.time.samples": 6,
        "matrix.search.word.common.time.timeouts": 9,
        "matrix.search.word.common.type.p95_ms": 643.21,
        "matrix.search.word.common.type.samples": 192,
        "matrix.search.word.common.type.timeouts": 0,
        "matrix.search.word.mid.time.p95_ms": 222.398,
        "matrix.search.word.mid.time.samples": 200,
        "matrix.search.word.mid.time.timeouts": 0,
        "matrix.search.word.mid.type.p95_ms": 24.897,
        "matrix.search.word.mid.type.samples": 200,
        "matrix.search.word.mid.type.timeouts": 0,
        "matrix.search.word.rare.type.p95_ms": 49.837,
        "matrix.search.word.rare.type.samples": 200,
        "matrix.search.word.rare.type.timeouts": 0,
        "open_artifact_ms": 31.736368,
        "ostemp_added_ingest": 0,
        "peak_rss_ingest_bytes": 261042176,
        "search_substring_p95_ms": 20004.879,
        "search_word_p95_ms": 20006.149,
        "start_s": 0.0940397,
        "stats.group_s": 5.5515808,
        "stats.index_s": 4.3313005,
        "stats.overview_s": 94.1453441,
        "stats_type_s": 104.0282254
      }
    },
    {
      "commit": "acc067a",
      "label": "after-pragmas",
      "machine": "Intel i7-1265U 10 cores/12 threads, 15.4 GB RAM, NVMe SK hynix PC801 512GB, Windows 11 Pro, go1.26.8",
      "records": 2000000,
      "values": {
        "db_ratio": 3.900564515150823,
        "ingest_rate": 2148.0704092413634
      }
    },
    {
      "commit": "7e8c2ff",
      "label": "final",
      "machine": "Intel i7-1265U 10 cores/12 threads, 15.4 GB RAM, NVMe SK hynix PC801 512GB, Windows 11 Pro, go1.26.8",
      "records": 10000000,
      "unfinished": ["verify_rate"],
      "values": {
        "db_ratio": 3.8978788141812015,
        "get_p95_ms": 274.366,
        "ingest_rate": 1630.549279610738,
        "ingest_s": 6132.9026513,
        "list_p95_ms": 19.623,
        "matrix.list.clean.artifact_big.p50_ms": 81038.294,
        "matrix.list.clean.artifact_big.p95_ms": 81085.605,
        "matrix.list.clean.artifact_big.samples": 2,
        "matrix.list.clean.artifact_tiny.p50_ms": 0.585,
        "matrix.list.clean.artifact_tiny.p95_ms": 3.731,
        "matrix.list.clean.artifact_tiny.samples": 200,
        "matrix.list.clean.artifacts3.p50_ms": 170433.633,
        "matrix.list.clean.artifacts3.p95_ms": 170433.633,
        "matrix.list.clean.artifacts3.samples": 1,
        "matrix.list.clean.deep.p95_ms": 4.246,
        "matrix.list.clean.deleted.p50_ms": 1.011,
        "matrix.list.clean.deleted.p95_ms": 2.766,
        "matrix.list.clean.deleted.samples": 200,
        "matrix.list.clean.minconf+type.p50_ms": 5.73,
        "matrix.list.clean.minconf+type.p95_ms": 8.396,
        "matrix.list.clean.minconf+type.samples": 200,
        "matrix.list.clean.none.p50_ms": 1.025,
        "matrix.list.clean.none.p95_ms": 2.868,
        "matrix.list.clean.none.samples": 200,
        "matrix.list.clean.parser.p50_ms": 307639.941,
        "matrix.list.clean.parser.p95_ms": 307639.941,
        "matrix.list.clean.parser.samples": 1,
        "matrix.list.clean.path+artifact.p50_ms": 80652.874,
        "matrix.list.clean.path+artifact.p95_ms": 83466.33,
        "matrix.list.clean.path+artifact.samples": 2,
        "matrix.list.clean.time+untimed.p50_ms": 409.788,
        "matrix.list.clean.time+untimed.p95_ms": 825.013,
        "matrix.list.clean.time+untimed.samples": 200,
        "matrix.list.clean.time.p50_ms": 11.831,
        "matrix.list.clean.time.p95_ms": 19.623,
        "matrix.list.clean.time.samples": 200,
        "matrix.list.clean.type+time.p50_ms": 9.358,
        "matrix.list.clean.type+time.p95_ms": 14.235,
        "matrix.list.clean.type+time.samples": 200,
        "matrix.list.clean.type1.p50_ms": 1.779,
        "matrix.list.clean.type1.p95_ms": 3.917,
        "matrix.list.clean.type1.samples": 200,
        "matrix.list.clean.type2.p50_ms": 3.176,
        "matrix.list.clean.type2.p95_ms": 9.273,
        "matrix.list.clean.type2.samples": 200,
        "matrix.list.clean.type3.p50_ms": 4.415,
        "matrix.list.clean.type3.p95_ms": 7.022,
        "matrix.list.clean.type3.samples": 200,
        "matrix.search.prefix.mid.type.p95_ms": 20997.526,
        "matrix.search.prefix.mid.type.samples": 6,
        "matrix.search.prefix.mid.type.timeouts": 9,
        "matrix.search.selective.common.artifact_tiny.p95_ms": 43778.837,
        "matrix.search.selective.common.artifact_tiny.samples": 4,
        "matrix.search.selective.common.artifact_tiny.timeouts": 7,
        "matrix.search.selective.common.deleted.p95_ms": 103.83,
        "matrix.search.selective.common.deleted.samples": 200,
        "matrix.search.selective.common.deleted.timeouts": 0,
        "matrix.search.selective.common.typepair.p95_ms": 63.743,
        "matrix.search.selective.common.typepair.samples": 200,
        "matrix.search.selective.common.typepair.timeouts": 0,
        "matrix.search.substring.common.p95_ms": 72.965,
        "matrix.search.substring.common.samples": 200,
        "matrix.search.substring.common.timeouts": 0,
        "matrix.search.substring.mid.p95_ms": 4225.281,
        "matrix.search.substring.mid.samples": 33,
        "matrix.search.substring.mid.timeouts": 0,
        "matrix.search.substring.mid.type.p95_ms": 8957.068,
        "matrix.search.substring.mid.type.samples": 25,
        "matrix.search.substring.mid.type.timeouts": 0,
        "matrix.search.word.common.time.p95_ms": 58.233,
        "matrix.search.word.common.time.samples": 200,
        "matrix.search.word.common.time.timeouts": 0,
        "matrix.search.word.common.type.p95_ms": 36.57,
        "matrix.search.word.common.type.samples": 200,
        "matrix.search.word.common.type.timeouts": 0,
        "matrix.search.word.mid.time.p95_ms": 3148.635,
        "matrix.search.word.mid.time.samples": 47,
        "matrix.search.word.mid.time.timeouts": 0,
        "matrix.search.word.mid.type.p95_ms": 2551.753,
        "matrix.search.word.mid.type.samples": 76,
        "matrix.search.word.mid.type.timeouts": 0,
        "matrix.search.word.rare.type.p95_ms": 21044.128,
        "matrix.search.word.rare.type.samples": 6,
        "matrix.search.word.rare.type.timeouts": 9,
        "ostemp_added_ingest": 0,
        "peak_rss_ingest_bytes": 747417600,
        "search_substring_p95_ms": 8957.068,
        "search_word_p95_ms": 21044.128,
        "start_s": 0.0636404,
        "stats.group_s": 7.4582118,
        "stats.index_s": 0.0031243,
        "stats.overview_s": 25.7279989,
        "stats_type_s": 33.189335
      }
    },
    {
      "commit": "65be2b0",
      "label": "phases-2m",
      "machine": "Intel i7-1265U 10 cores/12 threads, 15.4 GB RAM, NVMe SK hynix PC801 512GB, Windows 11 Pro, go1.26.8",
      "records": 2000000,
      "values": {
        "db_ratio": 3.9006946544454326,
        "ingest_rate": 2233.582647950401,
        "ingest_s": 895.422429,
        "ostemp_added_ingest": 0,
        "ostemp_added_verify": 0,
        "peak_rss_ingest_bytes": 533004288,
        "peak_rss_verify_bytes": 868171776,
        "start_s": 0.0589376,
        "verify_rate": 417.1744085268196,
        "verify_s": 4794.1579328,
        "verify_scratch_bytes": 991232
      }
    },
    {
      "commit": "d16cba3",
      "label": "verify-2m",
      "machine": "Intel i7-1265U 10 cores/12 threads, 15.4 GB RAM, NVMe SK hynix PC801 512GB, Windows 11 Pro, go1.26.8",
      "records": 2000000,
      "values": {
        "db_ratio": 3.8982436977302855,
        "ingest_rate": 2154.359719197471,
        "ingest_s": 928.3500718,
        "ostemp_added_ingest": 0,
        "ostemp_added_verify": 0,
        "ostemp_added_verify_super": 0,
        "peak_rss_ingest_bytes": 562814976,
        "peak_rss_verify_bytes": 107249664,
        "peak_rss_verify_super_bytes": 92258304,
        "start_s": 0.0786731,
        "tamper.localize_s": 76.5,
        "tamper.ostemp_added": 0,
        "tamper.peak_rss_bytes": 349990912,
        "tamper.verify_s": 663.0443208,
        "tamper64.batches": 64,
        "tamper64.digest_mismatch_lines": 50,
        "tamper64.localize_s": 4887,
        "tamper64.not_localized_lines": 0,
        "tamper64.ostemp_added": 0,
        "tamper64.peak_rss_bytes": 383840256,
        "tamper64.problems": 359,
        "tamper64.verify_s": 5507.2149064,
        "tamper70.batches": 70,
        "tamper70.digest_mismatch_lines": 50,
        "tamper70.localize_s": 4863.6,
        "tamper70.not_localized_lines": 2,
        "tamper70.ostemp_added": 0,
        "tamper70.peak_rss_bytes": 384684032,
        "tamper70.problems": 361,
        "tamper70.verify_s": 5493.1762162,
        "tamper_detected": 1,
        "verify_rate": 2935.1098717076143,
        "verify_s": 681.4054967,
        "verify_super_s": 632.2116076
      }
    },
    {
      "commit": "d16cba3",
      "label": "verify-10m",
      "machine": "Intel i7-1265U 10 cores/12 threads, 15.4 GB RAM, NVMe SK hynix PC801 512GB, Windows 11 Pro, go1.26.8",
      "records": 10000000,
      "values": {
        "ostemp_added_verify": 0,
        "peak_rss_verify_bytes": 171675648,
        "verify_rate": 2158.4750856362225,
        "verify_s": 4632.9003594
      }
    },
    {
      "commit": "542e7af",
      "label": "verify-2m-parallel",
      "machine": "Intel i7-1265U 10 cores/12 threads, 15.4 GB RAM, NVMe SK hynix PC801 512GB, Windows 11 Pro, go1.26.8",
      "records": 2000000,
      "values": {
        "db_ratio": 3.899720581543355,
        "ingest_rate": 2206.5084526349906,
        "ingest_s": 906.4093988,
        "ostemp_added_ingest": 0,
        "ostemp_added_verify": 0,
        "peak_rss_ingest_bytes": 551833600,
        "peak_rss_verify_bytes": 119291904,
        "verify_rate": 4765.8584011573585,
        "verify_s": 419.6515783
      }
    },
    {
      "commit": "542e7af",
      "label": "verify-10m-parallel",
      "machine": "Intel i7-1265U 10 cores/12 threads, 15.4 GB RAM, NVMe SK hynix PC801 512GB, Windows 11 Pro, go1.26.8",
      "records": 10000000,
      "values": {
        "ostemp_added_verify": 0,
        "peak_rss_verify_bytes": 202805248,
        "verify_rate": 3231.639268602733,
        "verify_s": 3094.40478
      }
    },
    {
      "commit": "d16cba3",
      "label": "search-stats-10m",
      "machine": "Intel i7-1265U 10 cores/12 threads, 15.4 GB RAM, NVMe SK hynix PC801 512GB, Windows 11 Pro, go1.26.8",
      "records": 10000000,
      "values": {
        "get_p95_ms": 270.786,
        "matrix.search.prefix.mid.type.p95_ms": 77.541,
        "matrix.search.prefix.mid.type.samples": 200,
        "matrix.search.prefix.mid.type.timeouts": 0,
        "matrix.search.selective.common.artifact_tiny.p95_ms": 13.209,
        "matrix.search.selective.common.artifact_tiny.samples": 200,
        "matrix.search.selective.common.artifact_tiny.timeouts": 0,
        "matrix.search.selective.common.deleted.p95_ms": 119.619,
        "matrix.search.selective.common.deleted.samples": 200,
        "matrix.search.selective.common.deleted.timeouts": 0,
        "matrix.search.selective.common.pathprefix.p95_ms": 1042.93,
        "matrix.search.selective.common.pathprefix.samples": 119,
        "matrix.search.selective.common.pathprefix.timeouts": 0,
        "matrix.search.selective.common.typepair.p95_ms": 97.141,
        "matrix.search.selective.common.typepair.samples": 200,
        "matrix.search.selective.common.typepair.timeouts": 0,
        "matrix.search.substring.common.p95_ms": 128.345,
        "matrix.search.substring.common.samples": 200,
        "matrix.search.substring.common.timeouts": 0,
        "matrix.search.substring.mid.p95_ms": 61.657,
        "matrix.search.substring.mid.samples": 200,
        "matrix.search.substring.mid.timeouts": 0,
        "matrix.search.substring.mid.type.p95_ms": 59.307,
        "matrix.search.substring.mid.type.samples": 200,
        "matrix.search.substring.mid.type.timeouts": 0,
        "matrix.search.word.common.time.p95_ms": 92.288,
        "matrix.search.word.common.time.samples": 200,
        "matrix.search.word.common.time.timeouts": 0,
        "matrix.search.word.common.type.p95_ms": 121.36,
        "matrix.search.word.common.type.samples": 200,
        "matrix.search.word.common.type.timeouts": 0,
        "matrix.search.word.mid.time.p95_ms": 37.502,
        "matrix.search.word.mid.time.samples": 200,
        "matrix.search.word.mid.time.timeouts": 0,
        "matrix.search.word.mid.type.p95_ms": 26.807,
        "matrix.search.word.mid.type.samples": 200,
        "matrix.search.word.mid.type.timeouts": 0,
        "matrix.search.word.rare.type.p95_ms": 52.451,
        "matrix.search.word.rare.type.samples": 200,
        "matrix.search.word.rare.type.timeouts": 0,
        "probe.common.deleted.filter_cold_ms": 0,
        "probe.common.deleted.filter_mean_ms": 0.14829,
        "probe.common.deleted.filter_tiny": 0,
        "probe.common.deleted.hits262145": 262145,
        "probe.common.deleted.hits4096": 4096,
        "probe.common.deleted.text262145_cold_ms": 15.3938,
        "probe.common.deleted.text262145_mean_ms": 15.077095,
        "probe.common.deleted.text4096_cold_ms": 0,
        "probe.common.deleted.text4096_mean_ms": 0.30491,
        "probe.common.hits262145": 262145,
        "probe.common.hits4096": 4096,
        "probe.common.text262145_cold_ms": 16.5986,
        "probe.common.text262145_mean_ms": 15.170295,
        "probe.common.text4096_cold_ms": 1.6139,
        "probe.common.text4096_mean_ms": 0.28572,
        "probe.common.type.filter_cold_ms": 0.6717,
        "probe.common.type.filter_mean_ms": 0.23489,
        "probe.common.type.filter_tiny": 0,
        "probe.common.type.hits262145": 262145,
        "probe.common.type.hits4096": 4096,
        "probe.common.type.text262145_cold_ms": 15.7459,
        "probe.common.type.text262145_mean_ms": 14.99334,
        "probe.common.type.text4096_cold_ms": 0.5231,
        "probe.common.type.text4096_mean_ms": 0.31452,
        "probe.mid.hits262145": 33064,
        "probe.mid.hits4096": 4096,
        "probe.mid.text262145_cold_ms": 1.8748,
        "probe.mid.text262145_mean_ms": 2.299735,
        "probe.mid.text4096_cold_ms": 1.27,
        "probe.mid.text4096_mean_ms": 0.304425,
        "probe.prefix.hits262145": 199887,
        "probe.prefix.hits4096": 4096,
        "probe.prefix.text262145_cold_ms": 22.4498,
        "probe.prefix.text262145_mean_ms": 23.068825,
        "probe.prefix.text4096_cold_ms": 12.23,
        "probe.prefix.text4096_mean_ms": 11.478965,
        "search_substring_p95_ms": 128.345,
        "search_word_p95_ms": 121.36,
        "stats.group_s": 6.2182176,
        "stats.index_s": 0,
        "stats.overview_s": 36.5856217,
        "stats_type_s": 42.8038393
      }
    }
  ],
  "decisions": {
    "stats_plan": "apply",
    "search_plan": "apply",
    "open_artifact_cache": "apply",
    "ingest_hot_path": "apply",
    "parallel_verify": "apply"
  }
}
```

## Verify phases
Baseline, 10,000,000 records: `case verify` did not finish. The scale test was given 240 minutes and `go test` timed out after 3 h 57 min (14,227 s, the `go test` package time of 14226.689 s on the FAIL line of the verify run) with the stack inside `verifyFTS` -> `compareVocab` (`verify_fts.go:570`), the comparison of the full-text vocabulary. There is no phase table, no `verify_rate` and no `verify_phases_s` for this run: none is computed or estimated from a run that did not end (ruling D68b).

Spill: the SQLite temporary files under `<case>/tmp/verify-*` peaked at about 25 GB against a 38 GB `artifacts.db` (read by the 500 ms directory sampler, so a lower bound). Free RAM briefly fell to about 910 MB while it ran.

Not measured at 10M (by decision of 2026-10-16, they wait for the verify fix): copy, supersede, superqueries and tamper. Tamper detection is proven at 301,000 records (Task 4 smoke).

### `final` run (code of 7e8c2ff, 10,000,000 records, label `final`)
`case verify` did not finish, twice. Both attempts ran on the clean `final` case, alone on an idle machine, through `heavy.sh`, and ended in the `go test` timeout panic (the harness sets the limit 3 minutes below the wrapper's):
1. Limit 120 minutes: `panic: test timed out after 1h57m0s` (package time 7028.652 s). The stack was in `verifyFTS` -> `streamRecords` (`verify_fts.go:407` and `:447`, the full-text rebuild of P11, called from `verify_fts.go:176`). The SQLite scratch space under `<case>/tmp/verify-*` had grown to 16 GB when last read by hand at 15:50 (free disk fell from 43 to 20 GB over the attempt, read by `df`), and was gone after the process ended.
2. Limit 240 minutes: `panic: test timed out after 3h57m0s` (14,227 s). The stack was in `verifyFTS` -> `compareVocab` (`verify_fts.go:466`, `:654`, `:694`, `:584`), the comparison of the rebuilt and the stored vocabulary, the same place as the baseline.

There is no phase table, no `verify_phases_s` and no `verify_rate` for the `final` run, and none is estimated (ruling D68b); the run record lists `verify_rate` under `unfinished`. All that the second attempt proves is a bound: 10,000,000 records were not verified in 14,227 s, so `verify_rate` is below about 703 records/s, against a target of >= 100,000 (a factor of at least 140). The first attempt's 1h57m is not a rate either. Time spent in each earlier phase of `case verify` was not recorded by either attempt. Peak memory and scratch-space size of verify were not recorded (the process was killed).

Not run in `final` (stopped by the coordinator after the second timeout, user decision 2026-10-22): `copy`, `supersede`, `superqueries` and `tamper` at 10M, and therefore no `matrix.list.super.*`, `stats.super_s` or tamper detection at 10M (tamper detection stays proven at 301,000 records by the Task 4 smoke). `parallel_verify` stayed pending at that time, to make P11 faster first; it is decided by the `verify-10m` run below.


### Verify phases (2M, `phases-2m`, code of 65be2b0)
`case verify` finished on a fresh 2,000,000-record case ingested for this run (895.4 s, 2,233.6 records/s; `heavy.sh`, `go test -v`, idle machine, ingest and verify as separate runs). `verify_s` is 4,794.2 s and `verify_rate` 417.2 records/s, against a target of >= 100,000. Peak resident memory of verify was 868 MB, its SQLite scratch space 0.99 MB, and the OS temp directory was unchanged. Seconds are the `verify_phases_s` of the run; the share is of `verify_s`. The top-level rows and `other` sum to 100%; the indented rows are nested inside `fts.compare`.

| Phase | Seconds | Share |
|---|---:|---:|
| `audit` | 0.05 | 0.00% |
| `artifacts` (re-hash of the artifacts) | 0.15 | 0.00% |
| `records.schema` | 0.00 | 0.00% |
| `records.integrity_check` (P10) | 328.33 | 6.85% |
| `records.stream` | 30.96 | 0.65% |
| `records.batches` | 0.04 | 0.00% |
| `records.lifecycle` | 0.00 | 0.00% |
| `fts.rebuild` | 641.48 | 13.38% |
| `fts.compare` | 3,792.90 | 79.12% |
| &nbsp;&nbsp;`records_fts/vocab` | 326.31 | 6.81% |
| &nbsp;&nbsp;`records_fts/docsize` | 3.25 | 0.07% |
| &nbsp;&nbsp;`records_fts/config` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts/totals` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts/reachability` | 81.61 | 1.70% |
| &nbsp;&nbsp;`records_fts/unreferenced` | 0.43 | 0.01% |
| &nbsp;&nbsp;`records_fts_sub/vocab` | 2,496.12 | 52.07% |
| &nbsp;&nbsp;`records_fts_sub/docsize` | 3.46 | 0.07% |
| &nbsp;&nbsp;`records_fts_sub/config` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts_sub/totals` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts_sub/reachability` | 836.81 | 17.45% |
| &nbsp;&nbsp;`records_fts_sub/unreferenced` | 44.89 | 0.94% |
| `other` | 0.26 | 0.01% |
| Total | 4,794.16 | 100% |

P11 (the full-text check, `fts.rebuild` + `fts.compare`) is 4,434.38 s, 92.50% of `verify_s`. The two vocabulary comparisons are 2,822.44 s (58.87%), and `records_fts_sub` alone is 3,381.29 s (70.53%).

#### Projection (linear, x5; not a measurement)
This is a linear projection of the 2M seconds above to 10,000,000 records (x5). No 10M verify has finished, and a real run may differ (the `final` run did not end in 14,227 s). It is an input to the target decision, not a result.

- `records.integrity_check` (P10): 328.33 s at 2M, 1,641.7 s projected at 10M, against the 100 s that a rate of 100,000 records/s allows for the whole of 10M (16.4 times the budget by itself).
- P11: 4,434.38 s at 2M, 22,171.9 s (6.2 h) projected at 10M.
- The floor inputs, the phases that cannot be made cheaper without weakening a check (2M, then x5): P10 328.33 s, 1,641.7 s; `records.stream` 30.96 s, 154.8 s; artifact re-hash 0.15 s, 0.7 s; audit chain 0.05 s, 0.2 s. Their sum is 359.48 s at 2M and 1,797.4 s projected.
- All the phases other than P11 together (the time no task of this plan changes) are 359.78 s at 2M and 1,798.9 s projected; the rest of the 10M total is P11.

### Verify phases after the P11 redesign (`verify-2m` and `verify-10m`, 5D Task 14m)
The code is that of d16cba3 (the P11 digest and `_idx` recomputation of Tasks 14g to 14k, no rebuild and no vocabulary comparison). The harness additions of this task (the `probes` and `tamper64` phases and the path-prefix cell, `internal/records/scale_test.go`) were in the working tree and are committed with these numbers; the run records therefore stamp `commit` d16cba3 although the harness that produced them was not yet committed (the code under test, the verify, is that of d16cba3). The raw logs and JSON of the runs were deleted with the scratch area; where a figure below says "measured", it names the output it was read from. Every run went alone through `heavy.sh` on an idle machine (no builder or check running), `go test -v`, the phases as separate runs. `verify-2m` is a fresh 2,000,000-record case ingested for this task; `verify-10m` is the 10,000,000-record clean case of the baseline run (ingested by earlier code and kept read-only, ruling C6; its `artifacts.db` is unchanged in size and modification time after the run and its audit log gained two entries, `case.open` and `verify.run`). Seconds are the `verify_phases_s` of the run; the share is of `verify_s`. The top-level rows and `other` sum to 100%; the indented rows are nested inside the row above them.

| Run | Records | `verify_s` | `verify_rate` | Peak RSS | `ostemp_added_verify` | Scratch |
|---|---:|---:|---:|---:|---:|---|
| `phases-2m` (before the redesign) | 2,000,000 | 4,794.16 s | 417.2 records/s | 868 MB | 0 | 0.99 MB |
| `verify-2m` | 2,000,000 | 681.41 s | 2,935.1 records/s | 107 MB | 0 | none created |
| `verify-10m` | 10,000,000 | 4,632.90 s | 2,158.5 records/s | 172 MB | 0 | none created |

Against the target of >= 3,700 records/s (A10), `verify-2m` misses (79.3%) and `verify-10m` misses (58.3%); the decision reads `verify-10m` (ruling C2). The 2M verify is 7.04 times faster than `phases-2m` (417.2 to 2,935.1 records/s); the 10M verify, which did not finish in 14,227 s before, finishes in 4,632.9 s (77.2 min).

A clean verify creates no scratch area: `verify_scratch_bytes` and `verify_tmp_bytes` stay "not measured" (the 500 ms sampler saw no file under `<case>/tmp`), and the stronger direct reading agrees. At 2M the case has no `tmp` directory after the run (measured: a directory listing of the case after the verify run showed `artifacts`, `artifacts.db`, `audit.jsonl`, `case.json`, `case.lock` and `manifest.jsonl` only). At 10M `<case>/tmp` existed before the run as an empty directory left by the earlier attempts (2026-10-16), was not touched (same modification time) and holds no `verify-*` entry afterwards. The OS temp directory was unchanged in every run.

#### 2M (`verify-2m`)
Ingest (as its own run, 928.4 s, 2,154.4 records/s, `db_ratio` 3.898, peak RSS 563 MB, `ostemp_added_ingest` 0), then verify:

| Phase | Seconds | Share |
|---|---:|---:|
| `audit` | 0.06 | 0.01% |
| `artifacts` (re-hash of the artifacts) | 0.19 | 0.03% |
| `records.schema` | 0.00 | 0.00% |
| `records.integrity_check` (P10) | 374.70 | 54.99% |
| `fts.selftest` | 0.32 | 0.05% |
| `records.stream` | 174.20 | 25.56% |
| &nbsp;&nbsp;`records.stream/fts.expected` | 142.80 | 20.96% |
| `records.batches` | 0.04 | 0.01% |
| `records.lifecycle` | 0.00 | 0.00% |
| `fts.index` | 131.85 | 19.35% |
| &nbsp;&nbsp;`records_fts/decode` | 10.32 | 1.51% |
| &nbsp;&nbsp;`records_fts/totals` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts/config` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts/unreferenced` | 0.39 | 0.06% |
| &nbsp;&nbsp;`records_fts_sub/decode` | 117.74 | 17.28% |
| &nbsp;&nbsp;`records_fts_sub/totals` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts_sub/config` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts_sub/unreferenced` | 3.39 | 0.50% |
| `other` | 0.05 | 0.01% |
| Total | 681.41 | 100% |
(top-level sum 681.41 s)

#### 10M (`verify-10m`)

| Phase | Seconds | Share |
|---|---:|---:|
| `audit` | 0.16 | 0.00% |
| `artifacts` (re-hash of the artifacts) | 1.19 | 0.03% |
| `records.schema` | 0.00 | 0.00% |
| `records.integrity_check` (P10) | 2,554.86 | 55.15% |
| `fts.selftest` | 0.31 | 0.01% |
| `records.stream` | 894.04 | 19.30% |
| &nbsp;&nbsp;`records.stream/fts.expected` | 722.73 | 15.60% |
| `records.batches` | 0.19 | 0.00% |
| `records.lifecycle` | 0.01 | 0.00% |
| `fts.index` | 1,182.02 | 25.51% |
| &nbsp;&nbsp;`records_fts/decode` | 72.63 | 1.57% |
| &nbsp;&nbsp;`records_fts/totals` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts/config` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts/unreferenced` | 1.97 | 0.04% |
| &nbsp;&nbsp;`records_fts_sub/decode` | 679.20 | 14.66% |
| &nbsp;&nbsp;`records_fts_sub/totals` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts_sub/config` | 0.00 | 0.00% |
| &nbsp;&nbsp;`records_fts_sub/unreferenced` | 428.21 | 9.24% |
| `other` | 0.12 | 0.00% |
| Total | 4,632.90 | 100% |
(top-level sum 4632.90 s)

What dominates at 10M: `records.integrity_check` (P10, SQLite's own `PRAGMA integrity_check` over the 40,547,237,888-byte database; measured: file size of `base/clean/SCALE/artifacts.db` read by `ls -l` after the runs, the file being unchanged since 2026-10-16) takes 2,554.86 s, 55.15% of `verify_s`; then `fts.index` (the index decode and recomputation) 1,182.02 s, 25.51%; then `records.stream` 894.04 s, 19.30%, of which the expected side (NFD, tokenizer replicas and the digest, `records.stream/fts.expected`) is 722.73 s. Inside `fts.index`, `records_fts_sub/decode` is 679.20 s and `records_fts_sub/unreferenced` 428.21 s. That last phase took 3.39 s at 2M: 126 times for 5 times the records, a growth this task did not investigate (the whole of `fts.index` grew 8.96 times, P10 6.82 times, `records.stream` 5.13 times).

The target of 3,700 records/s allows 2,702.7 s for 10M records. P10 alone is 2,554.86 s, 94.5% of that budget, so it does not exceed it, but P10 plus `records.stream` is 3,448.90 s, which does. The four phases the A10 floor named (P10, `records.stream`, the artifact re-hash and the audit chain) sum to 3,450.25 s at 10M, against the 1,797.4 s that the 2M `phases-2m` run projected (1.92 times): P10 grew 6.82 times from 2M instead of 5, and `records.stream` now carries the expected-side work of the digest. No check was weakened for any of these numbers.

#### Tamper detection at 2M and the cost of localization (`verify-2m`, D14, D167)
All on copies of the 2M case (the copy phase of the harness; measured: the `go test` package time printed by each of the three copy runs, 50.8 s, 38.9 s and 55.1 s, for the copies used by the 1-batch, 64-batch and 70-batch runs), one mutating run per copy.
- Clean verify of the copy (the harness calls it `verify_super`; no supersede was run, so it is a plain clean verify): 632.21 s, peak RSS 92 MB (measured: `verify_super_s` and `peak_rss_verify_super_bytes` in the JSON output of the tamper run).
- One record altered in place (id 1,000,000, the middle record: the harness takes `total/2`, `tamper()` in `scale_test.go`): verify detects it (`tamper_detected` = 1: a digest-mismatch problem names the id range holding the record). 663.04 s, of which `fts.localize` 76.5 s; peak RSS 350 MB.
- 64 failing batches (one record altered in each of 64 audited batches, ids 15,626 to 1,984,376 in steps of 31,250): 359 problems, 50 digest-mismatch lines (the names are capped at 50, D165), no not-localized line, because all 64 failing batches were localized (the bound is met exactly). Wall time 5,507.21 s (91.8 min), of which `fts.localize` 4,887.0 s; peak RSS 384 MB; the OS temp directory unchanged.
- 70 failing batches (the same, 70 batches, 28,571 records apart): 361 problems, 50 digest-mismatch lines and 2 not-localized lines, one per table, each naming the 6 batches left over (batches 369, 375, 380, 386, 392 and 398, ids 1,840,001..1,845,000 to 1,985,001..1,990,000; measured: read from the not-localized lines printed in the log of the 70-batch run) with the reason "at most 64 batches are rebuilt and listed". Wall time 5,493.18 s, `fts.localize` 4,863.6 s, peak RSS 385 MB.
- The cost: `fts.localize` takes 76.4 s per batch (4,887.0 s over 64 batches, 4,863.6 s over the 64 rebuilt of the 70), the same as the 76.5 s of the single batch, so each round held one batch and read the index again. The verify of 64 failing batches takes 8.1 times as long as a clean verify at 2M. At 10M this was not measured. If the per-batch cost grows as `fts.index` did (8.96 times from 2M to 10M), 64 batches would cost about 12 hours on top of the verify; that is a projection from a ratio, not a measurement, and the bound of 64 batches limits the number of rounds, not the time of a round.

In the `verify-2m` record the `tamper70.*` keys are the 70-batch run: the harness printed that run with its `tamper64.*` key names (the phase is named `tamper64` and its batch count comes from `MINUTIAE_SCALE_TAMPER_BATCHES`), and they were renamed to `tamper70.*` when the record was assembled. The `tamper64.*` keys are the 64-batch run; `tamper64.batches` and `tamper70.batches` hold the batch counts.

Not measured at 10M: copy, supersede, superqueries, tamper and the localization (decision of 2026-10-16 and ruling C6: the 10M case is read-only). Tamper detection and localization are proven at 2M above and at 301,000 records by the Task 4 smoke.

### Verify after the parallel redesign (`verify-2m-parallel` and `verify-10m-parallel`, 5D Task 15d)
The code is that of 542e7af, which holds Task 15a (`checkUnreferenced` linear), 15b (the per-row work of the record stream on up to 8 workers) and 15c (`records.integrity_check` on its own read-only pool beside the stream and the index pass, the two full-text tables decoded together). Same machine as Task 14m, idle (no builder or check ran beside the runs; `check.sh` passed before the first run and had finished), every run alone through `heavy.sh`, `go test -v`, phases as separate runs, `GOMAXPROCS` at its default. `verify-2m-parallel` is a fresh 2,000,000-record case ingested for this task; `verify-10m-parallel` is the 10,000,000-record clean case of the baseline run, opened read-only apart from audit lines. Seconds are the `verify_phases_s` of the run. Phases overlap now, so the phase times below do not add up to `verify_s`; the wall time is `verify_s`, and the harness sums only the top-level phases that do not overlap plus the `records.overlap` span (D183). The 14m figures are the "before" column: they were measured on d16cba3, before Tasks 15a to 15c, so the difference is the effect of all three; the three were not separated, and a serial run of the new code (`SetVerifyConcurrency(false)`, one worker) was not made because that seam is a test-only export of `internal/evidence` that the scale harness in `internal/records` cannot reach.

| Run | Records | `verify_s` | `verify_rate` | Peak RSS | `ostemp_added_verify` | Against 3,700 records/s |
|---|---:|---:|---:|---:|---:|---|
| `verify-2m` (14m, d16cba3) | 2,000,000 | 681.41 s | 2,935.1 records/s | 107 MB | 0 | miss (79.3%) |
| `verify-2m-parallel` | 2,000,000 | 419.65 s | 4,765.9 records/s | 119 MB | 0 | pass (128.8%) |
| `verify-10m` (14m, d16cba3) | 10,000,000 | 4,632.90 s | 2,158.5 records/s | 172 MB | 0 | miss (58.3%) |
| `verify-10m-parallel` | 10,000,000 | 3,094.40 s | 3,231.6 records/s | 203 MB | 0 | miss (87.3%) |

The speed-up on the same machine is 1.62 times at 2M (681.41 to 419.65 s) and 1.50 times at 10M (4,632.90 to 3,094.40 s). At 10M the target allows 2,702.7 s, so the verify is 391.7 s over the budget.

| Phase (seconds) | 2M before | 2M parallel | 10M before | 10M parallel |
|---|---:|---:|---:|---:|
| `audit` | 0.06 | 0.06 | 0.16 | 0.15 |
| `artifacts` (re-hash) | 0.19 | 0.14 | 1.19 | 1.23 |
| `fts.selftest` | 0.32 | 0.35 | 0.31 | 0.35 |
| `records.integrity_check` (P10) | 374.70 | 419.41 | 2,554.86 | 3,093.00 |
| `records.stream` | 174.20 | 117.41 | 894.04 | 568.65 |
| &nbsp;&nbsp;`records.stream/fts.expected` | 142.80 | 79.51 | 722.73 | 356.53 |
| `fts.index` | 131.85 | 83.87 | 1,182.02 | 821.34 |
| &nbsp;&nbsp;`records_fts/decode` | 10.32 | 12.47 | 72.63 | 85.53 |
| &nbsp;&nbsp;`records_fts_sub/decode` | 117.74 | 83.85 | 679.20 | 821.27 |
| &nbsp;&nbsp;`records_fts_sub/unreferenced` | 3.39 | 0.01 | 428.21 | 0.07 |
| `records.batches` + `records.lifecycle` + `records.schema` | 0.04 | 0.04 | 0.20 | 0.22 |
| `records.overlap` (span, wall time) | not recorded | 419.41 | not recorded | 3,093.00 |
| `other` | 0.05 | 0.04 | 0.12 | 0.01 |
| `verify_s` (wall) | 681.41 | 419.65 | 4,632.90 | 3,094.40 |

"Before" is serial, so its phase times add up to `verify_s`; in the parallel columns the sum of `records.stream` and `fts.index` is 201.28 s at 2M and 1,389.99 s at 10M, and both run beside P10. Measured at 10M: the `records.overlap` span (3,093.00 s) equals P10's own time to the printed digits, and `verify_s` is that span plus 1.40 s for `audit`, `artifacts`, `fts.selftest` and the rest. So the verify time is P10's time, and the parallel work (stream and index, 1,389.99 s in sequence) is fully hidden behind it. The index no longer carries a quadratic step: `records_fts_sub/unreferenced` is 0.07 s at 10M (428.21 s before) and 0.01 s at 2M (3.39 s).

What kept the target from being met at 10M: P10 took 3,093.00 s beside the other work against 2,554.86 s alone in the 14m run (538.1 s, 21.1% longer; at 2M 419.41 against 374.70 s, 11.9% longer). The cause of that slowdown was not isolated (a serial run of the new code was not made, and the 14m figure is of the older code; contention for the disk and the CPU, and the three extra connections' page caches, are candidates, not findings). Even with the other work free, the parallel P10 time alone is 3,093.00 s, 390.3 s over the budget; it would fit only if P10 ran at its 14m speed (2,554.86 s). The two decode phases of the full-text tables also ran longer beside P10 (`records_fts_sub/decode` 821.27 against 679.20 s), which does not matter for the wall time while P10 is the longest.

The conditions of a clean run held. 10M: `artifacts.db` is unchanged in size (40,547,237,888 bytes) and modification time (2026-10-16 01:31:25); the audit log went from 2,051 to 2,053 lines (`case.open`, `verify.run`); `<case>/tmp` pre-existed as an empty directory (modification time 2026-10-16 08:27, unchanged), so no scratch area was created; the case directory after the run holds `artifacts`, `artifacts.db`, `audit.jsonl`, `case.json`, `case.lock`, `manifest.jsonl` and `tmp` only, with no `-wal`, `-shm` or `-journal` file (a listing after the run; during the run the 500 ms sampler saw no file under `<case>/tmp`, `verify_tmp_bytes` and `verify_scratch_bytes` stay "not measured"). 2M: the case directory after the verify holds no `tmp` directory and no `-wal`, `-shm` or `-journal` file. `ostemp_added_verify` is 0 in both. The ingest of the fresh 2M case (the step before `verify-2m-parallel`) took 906.41 s, 2,206.5 records/s, `db_ratio` 3.8997, peak RSS 552 MB, `ostemp_added_ingest` 0.

Result against the target: `verify_rate` at 10,000,000 records is 3,231.6 records/s against >= 3,700 (A10): a miss, at 87.3% of the target. The 2M run passes (4,765.9 records/s), but the decision reads the 10M run. The target was not changed and no check was weakened.

### P11 spike (5D Task 14f)
Throwaway spike of the P11 redesign (rulings C1, C5, C6). The code is not committed (it lived in `internal/evidence/p11spike*_test.go` behind the `p11spike` build tag and was deleted); it ran on the tree of 815d057. The machine is the one in "Machine" above (Intel i7-1265U 10 cores/12 threads, 15.4 GB RAM, NVMe SK hynix PC801 512GB, Windows 11 Pro, go1.26.8), idle, through `heavy.sh`, on a fresh 2,000,000-record case ingested for this task (956.4 s). The spike is single-threaded.

What was measured, as wall seconds each:
- `t_expected`: `streamRecords` over every record, `NewFTSDoc`, both tokenizer replicas and the digest into per-audited-batch buckets (400 batches).
- `t_index`: one `ReadTx` per table over `_data` in id order, a strict decode of every leaf page, the same digest into the same buckets, and a structural decode of every doclist-index page.
- `t_compare`: the bucket sums of the two sides.
- The digest is a length-prefixed AES-128 CBC-MAC of each posting (decision V6) with a per-run random key, summed mod 2^128 per bucket beside a posting count. It alone was enough: AES-GMAC (ruling C5) was not needed for the verdict.
- The tokenizer replicas are generated by probing the pinned SQLite (modernc.org/sqlite v1.60.1, SQLite 3.53.4) over every code point.

| Quantity | Run 1 | Run 2 |
|---|---:|---:|
| `P11_old` (`fts.rebuild` + `fts.compare` of `phases-2m`) | 4,434.38 s | 4,434.38 s |
| `t_expected` | 157.65 s | 152.42 s |
| of which stream and row scan | 30.76 s | 28.74 s |
| of which NFD, tokenize, digest | 126.89 s | 123.69 s |
| `t_index` | 125.87 s | 126.59 s |
| `t_compare` | 0.000 s | 0.000 s |
| `t_expected + t_index + t_compare` | 283.52 s | 279.01 s |
| `P11_old` over that sum | 15.6 | 15.9 |

- Postings: `records_fts` 138,927,925 and `records_fts_sub` 1,014,631,579 on each side (equal on the two sides, 0 delete markers). Leaf pages 1,291,265, doclist-index pages 47,812.
- Allocation peak (`HeapSys`, sampled every 250 ms): 191 MiB on the expected side, 190 MiB on the index side.
- Buckets: 800 compared (2 tables x 400 audited batches), 800 equal, 0 unequal, on the clean case.
- Tokenizer differential (the spike's own test, not kept; its committed successor is `TestFTS5ReplicaMatchesSQLiteOnCorpora`; SQLite against the replicas, tokens with column and offset, and the `_docsize` blobs): every code point from U+0001 to U+10FFFF without surrogates (1,112,063) alone, at the start, in the middle and at the end of a token, in both tables; tokens of 40,000 bytes and of 3-byte characters crossing byte 32,768; a list of edge strings (uncomposed marks, Thai, CJK, U+FFFE, emoji); 20,000 documents of the test text; 60,000 random mixes of assorted scripts, marks, digits and separators. 0 differences.
- Digest throughput (50,000,000 postings, one goroutine): AES-CBC-MAC 12.6 million postings/s with the term hashed for every posting (the expected side) and 20.0 million/s with the chain after the term cached (the index side); AES-GMAC 9.6 and 11.4 million/s. Over the whole side (including stream, tokenize and decode): 7.3 to 7.6 million postings/s expected, 9.1 to 9.2 million postings/s index.
- What the spike does not include: the recomputation of `_idx`, doclist indexes and footers (14j), the strict hostile-input checks of 14h beyond the structural ones it needed, and any multi-core use.

Verdict (mechanical rule of the plan, go bar P11 at 2M of at most 443 s): **GO**. The slower run is 283.52 s, ratio 15.6 against the required 10; the differential has 0 differences; all 800 buckets are equal on the clean case.

## Decisions
One line per decision: the rule, the rows, the run, the outcome. All read the `baseline` run (10,000,000 records), except `parallel_verify`, which reads `verify-10m-parallel` since Task 15d (ruling C2, then the amendment of Addendum P; it read `verify-10m` in Task 14m).

- `stats_plan` = apply: `stats_type_s` 104.03 s against <= 3 s (overview 94.15 s, group 5.55 s, index status 4.33 s).
- `search_plan` = apply: `search_word_p95_ms` 20006 ms against <= 300 ms and `search_substring_p95_ms` 20005 ms against <= 1000 ms.
- `open_artifact_cache` = apply: `open_artifact_ms` 31.74 ms (median of 3, 10,000 manifest lines) against <= 1 ms.
- `ingest_hot_path` = apply: `ingest_rate` 1451 records/s against >= 40,000 (one miss is enough); the 2,000,000-record `after-pragmas` run (code of acc067a, 256 MiB batch page cache) ingested at 2148 records/s, also against >= 40,000, with `db_ratio` 3.90 at 2M as at 10M (no decision is keyed to `db_ratio`). The decision stays `apply` whatever the later runs say (ruling D17). `BenchmarkIngest` batch 1000/5000/20000: 1969/2452/2814 records/s. `db_ratio` is 3.90 against <= 1.6 (no decision is keyed to it).
- `parallel_verify` = apply (Task 14m, ruling C2: read from `verify-10m`, the verify after the P11 redesign; it was pending from the `final` run, which never finished): `verify_rate` 2,158.5 records/s (4,632.90 s for 10,000,000 records) against >= 3,700 (amendment A10), a miss at 58.3% of the target. `verify-2m` (2,935.1 records/s, 681.41 s) also misses, and is not part of the rule. The phase that dominates is `records.integrity_check` (P10, SQLite's own check): 2,554.86 s, 55.15% of `verify_s`, then `fts.index` 1,182.02 s (25.51%) and `records.stream` 894.04 s (19.30%). To meet the target the whole verify must fit 2,702.7 s; P10 alone takes 2,554.86 s of that, so the target can be met only if the other phases run in parallel with P10 and P10 itself does not get slower (P10 and `records.stream` in sequence are 3,448.90 s). Nothing was relaxed to reach a number.
- `parallel_verify` = apply, the final 5D verify result (Task 15d, read from `verify-10m-parallel`, code of 542e7af after Tasks 15a to 15c): `verify_rate` 3,231.6 records/s (3,094.40 s for 10,000,000 records) against >= 3,700 (A10), a miss at 87.3% of the target and 391.7 s over the 2,702.7 s budget. `verify-2m-parallel` passes (4,765.9 records/s, 419.65 s) and is not part of the rule. Per phase at 10M (wall seconds): `records.integrity_check` 3,093.00 (it was 2,554.86 alone in the 14m run), `records.stream` 568.65, `fts.index` 821.34 (its `records_fts_sub/unreferenced` 0.07, it was 428.21), `records.overlap` 3,093.00, rest 1.40; the stream and the index (1,389.99 s in sequence) are hidden behind P10, so the verify time is P10 time. The target is not changed and nothing was relaxed; the remaining miss is recorded in `docs/limitations.md`. The speed-up against the 14m serial run is 1.50 times at 10M and 1.62 times at 2M.

The Task 14m runs against the spec rows they measured (10,000,000 records; judged strictly as measured):
- `search_word_p95_ms`: pass, 121.4 ms against <= 300 (`final` 21,044). `search_substring_p95_ms`: pass, 128.3 ms against <= 1000 (`final` 8,957).
- `stats_type_s`: miss, 42.80 s against <= 3 (`final` 33.19 s; overview 36.59 s, group 6.22 s).
- `verify_rate`: miss, 2,158.5 records/s against >= 3,700 (`verify-10m`; `verify-2m` 2,935.1). Both new, measured rates.
- Outside the rows: `selective.common.pathprefix` 1,042.9 ms (S13, misses the 300 ms word bar it is not part of); the 64-batch localization at 2M takes 5,507 s.
- Not re-measured: `ingest_rate`, `db_ratio`, `list_p95_ms` and `open_artifact_ms` (Task 14m did not measure them; the last measured values stay those of `final` and the Task 12 benchmark).

The `final` run against the seven spec rows (baseline against final, 10,000,000 records; ruling D2: judged strictly as measured):
- `ingest_rate`: miss, 1630.5 records/s against >= 40,000 (baseline 1451.0; ingest 6132.9 s; peak RSS 747 MB against 261 MB; `ostemp_added_ingest` 0). `db_ratio` miss, 3.898 against <= 1.6 (baseline 3.901).
- `list_p95_ms`: pass, 19.6 ms against <= 50 (baseline 266,199 ms, a 1-sample cell). Outside the gated set, the plans that sort the match set still take minutes: `artifact_big` 81 s, `artifacts3` 170 s, `path+artifact` 83 s, `parser` 308 s (1 to 2 samples each) and `time+untimed` 825 ms.
- `search_word_p95_ms`: miss, 21,044 ms against <= 300 (baseline 20,006). `search_substring_p95_ms`: miss, 8957 ms against <= 1000 (baseline 20,005). The common-word cells now pass (`word.common.type` 36.6 ms, `word.common.time` 58.2 ms, `substring.common` 73.0 ms), while `word.mid.type` (2552 ms), `word.mid.time` (3149 ms), `substring.mid` (4225 ms), `substring.mid.type` (8957 ms) and the timeouts of `word.rare.type` (9) and `prefix.mid.type` (9) reproduce the `search-retune` figures on freshly ingested data, so the cold file cache named in the retune notes does not explain them. The D98 cells: `selective.common.deleted` 103.8 ms and `typepair` 63.7 ms; `artifact_tiny` 43,779 ms with 7 timeouts.
- `stats_type_s`: miss, 33.19 s against <= 3 (baseline 104.03 s; overview 25.73 s, group 7.46 s, index status 0.003 s).
- `verify_rate`: not measured (see above).
- `open_artifact_ms`: 0.209 ms, a benchmark (Task 12 notes), not part of the `final` run.
- Invariants of the harness that did run held: the ingest recorded the full count, `queries`, `search`, `stats` and `untouched` passed (queries left the case's tree hash and audit count unchanged), `ostemp_added_ingest` was 0.

What the plan did about each miss and what is left (Task 16 carries them to `docs/limitations.md` with these numbers): ingest (FTS5 maintenance and fsync dominate, the profile above; relaxed sync is available and off by default); search (index-first fixed the common words only; the selectivity of the other filters is not considered, D98); stats (index-only `Overview` cut 94.1 s to 25.7 s, and 25.7 s and `group_s` 7.5 s remain); `db_ratio` (no change made); verify (P11, above). Others of the list matrix that sort a large match set are the residual of Task 7.

Notes (ruling D69):
- `search_word_p95_ms` (20006 ms) and `search_substring_p95_ms` (20005 ms) sit AT the 20 s per-query timeout. The cells behind them (`matrix.search.word.common.time`, `matrix.search.substring.common`) have 6 samples and 9 timeouts each. They are LOWER BOUNDS, not measured p95s: the true p95 is at least this, and unknown.
- `list_p95_ms` (266199 ms) is the largest value in the gated set; it comes from `type3`, a cell with 1 sample, so it is one observation, not a p95. The worst cell overall is `parser`, 330760 ms, also 1 sample and outside the gated set. Treat both as lower-confidence figures of the same kind as the search lower bounds above: an order of magnitude, not a percentile. Several list cells have too few samples for a p95: `type2` 4, `type3` 1, `artifact_big` 2, `artifacts3` 1, `parser` 1, `path+artifact` 2 (the others have 200). With 1 to 4 samples a "p95" is just the slowest sample.
- The plans of those low-sample cells (`type2`, `type3`, `artifact_big`, `artifacts3`, `parser`, `path+artifact`) all end in `USE TEMP B-TREE FOR ORDER BY`: the filter index does not deliver the time order, so the whole matching set is sorted. `type2` and `type3` are in the gated set. Plans of the worst cells, each bullet naming the cells it covers:
  - `clean.type2` and `clean.type3` (type2 4 samples, p95 225 s; type3 1 sample, 266 s; the same plan): SEARCH r USING INDEX records_type_ts (type=?) / SEARCH p USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN / SEARCH b USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN / USE TEMP B-TREE FOR ORDER BY
  - `clean.artifacts3` (182 s, 1 sample; `artifact_big` and `path+artifact` use the same plan): SEARCH r USING INDEX records_artifact (artifact_id=?) / SEARCH p USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN / SEARCH b USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN / USE TEMP B-TREE FOR ORDER BY
  - `clean.parser` (331 s, 1 sample): SEARCH p USING INDEX sqlite_autoindex_parsers_1 (name=?) / SEARCH r USING INDEX records_parser (parser_id=?) / SEARCH b USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN / USE TEMP B-TREE FOR ORDER BY
- Cells that hit a time-ordered index are fast (`none` p95 3.0 ms, `type1` 5.5 ms, `deleted` 5.5 ms, `deep` 4.3 ms, `minconf+type` 13.1 ms), but `time` (706 ms), `time+untimed` (862 ms) and `type+time` (240 ms) miss 50 ms.
- Ingest `peak_rss_ingest_bytes` 261 MB; `ostemp_added_ingest` 0.

## Profiles
(Task 9: the top of the ingest CPU profile when the ingest decision is `apply`.)

### Ingest CPU profile (5D Task 9, step 1)
Taken at 400,000 records, not the plan's 1,000,000 (ruling D30 caps implementer runs at 400k), with `-cpuprofile` through `heavy.sh`, label `profile`, 245 s, 251 s of samples, code of 273e1d1 (the Task 8 cache of 256 MiB included). Top 15 by cumulative time (rows elided: the table is not the full top 15 and its sums are of the full profile, so they do not add up across the rows shown):

```
      flat  flat%   sum%        cum   cum%
     0.02s 0.008% 0.008%    234.31s 93.19%  records_test.(*scaleState).ingest
     0.02s 0.008% 0.016%    231.19s 91.95%  records.(*Writer).Add
     0.02s 0.008% 0.024%    229.18s 91.15%  records.(*Writer).flush
         0     0% 0.024%    212.35s 84.46%  evidence.(*Case).StoreTxTuned
         0     0% 0.024%    212.33s 84.45%  records.(*Writer).insertBatch
     0.04s 0.016%  0.04%    208.16s 82.79%  sqlite/lib.Xsqlite3_step
     1.87s  0.74%  0.84%    208.01s 82.73%  sqlite/lib._sqlite3VdbeExec
         0     0%  0.84%    157.06s 62.47%  records.(*Writer).insertBatch.func1
         0     0%  0.87%    156.45s 62.22%  sqlite.(*stmt).exec
         0     0%  0.99%    142.67s 56.74%  evidence.InsertFTSDocs
         0     0%  1.04%    140.96s 56.06%  sqlite/lib._fts5StorageInsert
     0.30s 0.12%  1.16%    107.28s 42.67%  sqlite/lib._fts5FlushOneHash
     4.71s 1.87%  3.03%     91.73s 36.48%  sqlite/lib._fts5IndexMergeLevel
                                      ... (rows elided) ...
         0     0% 35.46%     53.44s 21.25%  database/sql.(*Tx).Commit
    42.9s  ..    ..         42.90s 17.06%  windows.FlushFileBuffers
```

Shares that decide the sub-steps of Task 9:
- Preparation (`evidence.RowDigest`, `evidence.NewFTSDoc`/`NormalizeText`, `canonicalPayload`, `Writer.prepareRecord`): about 0.1 s of 251 s, 0.04 %. Far below 25 %, so parallel preparation (sub-step A) does not apply.
- The `records` and `record_times` insert statements: 14.0 s, 5.6 %. The 56.7 % under `stmt.exec` is one statement per batch, `InsertFTSDocs`, and it is FTS5 index maintenance (`fts5FlushOneHash`, segment merges 36.5 %), not driver overhead. A multi-row INSERT (sub-step B) cannot remove it.
- Commit and fsync: 21.3 % (`FlushFileBuffers` 17.1 %). The rest of the time is index maintenance inside SQLite.

The miss is in the engine (full-text and B-tree index maintenance); this plan does not change it. The FTS merge share (36.5 % here) only grows with index size: each merge level rewrites more segments as the index grows, so at 400,000 records this is a floor for larger runs, not a ceiling.

### Relaxed sync during ingest (5D Task 9b, rulings D89, D90 f)
A profile, not a spec-target run. Same machine as the baseline (Intel i7-1265U, 15.4 GB RAM, NVMe, Windows 11 Pro, go1.26.8), under normal desktop load, code of a557479, `go test -tags scale -run TestScale` with `MINUTIAE_SCALE_PHASES=ingest`, 400,000 records (ruling D30), each run alone through `heavy.sh`; NORMAL is `MINUTIAE_SCALE_RELAXED_SYNC=1` (`WriterOptions.RelaxedSync`).

| Ingest sync | Records | Ingest time | Rate | Peak RSS |
|---|---|---|---|---|
| FULL (default) | 400,000 | 255.2 s | 1,567.5 records/s | 479 MB |
| NORMAL (`--fast-sync`, write-ahead log) | 400,000 | 184.5 s | 2,167.5 records/s | 486 MB |

NORMAL is 1.38 times the FULL rate (-28 % ingest time), of the same order as the 21 % commit and fsync share of the Task 9 profile. The price is the power-loss window in `docs/limitations.md`. One run of each, so the difference carries run-to-run noise of a shared laptop.

### Stats retune (5D Task 6b, ruling D80)
Phase `stats` alone on the baseline's clean 10,000,000-record case (label `stats-retune`, not a run label of the record), code of acc067a (the index-only `Overview` and the totals-record `IndexStatus` of Task 6), an idle machine, through `heavy.sh`; the case had not been opened for five days (cold file cache). Each component is the worst of three calls.

| Component | Baseline | Retune |
|---|---|---|
| `stats.overview_s` (`Overview`, six statements) | 94.145 s | 53.622 s |
| `stats.group_s` (`Stats --by type`) | 5.552 s | 8.004 s |
| `stats.index_s` (`IndexStatus`, totals record) | 4.331 s | 0.0026 s |
| `stats_type_s` (sum) | 104.028 s | 61.628 s |
| `get_p95_ms` (200 `Get` samples; not part of this task) | 172.3 ms | 265.6 ms |

`stats_type_s` is 61.6 s against <= 3 s: the target is still missed, by a factor of about 20. Only the index status reached its floor (the totals record made it a point read). `Overview` still takes 53.6 s and `Stats --by type` 8.0 s, so the `group_s` floor of D22 (0.5 s) is exceeded 16 times over and goes to the Task 16 limitations line with this number. The baseline ran under desktop load straight after the ingest, this run on an idle machine against a cold cache, so a change of a few seconds either way (`group_s` rose, `get_p95_ms` rose) is not by itself a regression of the code. Opening the case for this phase appended one `case.open` entry to its `audit.jsonl` (as every earlier phase did); nothing else of the case changed (`artifacts.db`, manifest and `case.json` unchanged).

### After-pragmas ingest run (5D Task 8b, ruling D86)
`after-pragmas`: ingest only, 2,000,000 records, label `after-pragmas`, code of acc067a (the batch transactions carry the bounded 256 MiB page cache of Task 8), FULL sync (no `--fast-sync`), alone on an idle machine (no other builder or check running), through `heavy.sh`. Ingest took 931.1 s: 2148 records/s (`ingest_rate`), `db_ratio` 3.90, `peak_rss_ingest_bytes` 533,016,576 (533 MB), `ostemp_added_ingest` 0. It is one input of the ingest decision (still `apply`, ruling D17).

Peak memory against the baseline (D86): the baseline's 10,000,000-record ingest peaked at 261 MB; this 2,000,000-record ingest peaked at 533 MB, 272 MB more at one fifth of the records, consistent with, but not proven to be, the 256 MiB page cache the baseline did not have (the cache is a ceiling held once filled; the baseline used SQLite's default). The 400,000-record profiles above read 479 MB (FULL) and 486 MB (NORMAL) on the code of Tasks 8 and 9b. This is the peak of the whole test process (ruling D50), so it also includes the generator.

Rate, not comparable like for like: the baseline's 1451 records/s is a 10,000,000-record average over 6892 s and the rate falls as the index grows, so the two figures differ in size as well as in code; the figure at 400,000 records on the Task 9b code was 1567.5 records/s (FULL). Nothing here is a claim that the cache alone moved the rate.

### Selectivity-aware search plans (5D Task 10)
A word or prefix that matches a large share of the records made `r.id IN (SELECT rowid FROM <fts> WHERE <fts> MATCH ?)` materialize every matching rowid before SQLite could order by time (the baseline `matrix.search.*` p95 cells above, `search_plan` = apply). A page now runs one bounded probe (`SELECT count(*) FROM (SELECT 1 FROM <fts> WHERE <fts> MATCH ? LIMIT 4096)`); fewer than 4096 hits keep the FTS-first plan, otherwise the page is driven by `records_ts` (or `records_type_ts` with exactly one type) with an `EXISTS` on the full-text rowid and the first hits end the scan. Both shapes select the same records in the same order (`TestSearchShapesReturnIdenticalPages`). Query plan of the index-first page: `SCAN r USING INDEX records_ts` (`SEARCH r USING INDEX records_type_ts (type=?)` with one type) and `SCAN records_fts EXISTS VIRTUAL TABLE INDEX 0:=M2`, no temporary b-tree for the order. The FTS-first plan was `SEARCH r USING INTEGER PRIMARY KEY` over `LIST SUBQUERY` plus `USE TEMP B-TREE FOR ORDER BY`.

Known limit (D98, superseded by Task 14n: three bands by hits, a prefix or multi-term query never takes `EXISTS`, and a bounded filter probe drops the hint under 4096 filtered records; see `docs/limitations.md` and the invariants row). As first built, the choice looked only at the number of full-text hits, never at the selectivity of the other filters: a common word combined with a rare filter (deleted only, one artifact, a rare type pair) was driven by `records_ts` and scanned the time index across the table with one `EXISTS` per row, so it could be slower than the FTS-first plan. The result is identical either way (`TestSearchShapesAgreeOnEveryFilter`). The D83 re-measure added cells for these combinations (a common word with deleted only, with one artifact, with a rare type pair; results below); no code change is made before those numbers exist.

The 10M re-measure (D83), phase `search` alone on the baseline's clean 10,000,000-record case, label `search-retune` (not a run label of the record), code of acc067a, an idle machine, through `heavy.sh`; the case had not been opened for five days, so the operating system's file cache was cold, which the baseline's search phase (run straight after the ingest and the list matrix) was not. p95 in ms, with the sample count and the number of 20 s timeouts (the elapsed time of a timed-out query is what is recorded, and it can exceed the 20 s timeout when the deadline is noticed late, as in the 41.7 s cell, so a cell with timeouts is a lower bound; a cell with few samples ran out of its time budget):

| Cell | Baseline p95 (samples / timeouts) | Retune p95 (samples / timeouts) |
|---|---|---|
| `word.common.type` | 643.2 (192 / 0) | 75.3 (200 / 0) |
| `word.common.time` | 20006.1 (6 / 9) | 56.7 (200 / 0) |
| `word.mid.type` | 24.9 (200 / 0) | 4169.7 (64 / 0) |
| `word.mid.time` | 222.4 (200 / 0) | 3165.2 (46 / 0) |
| `word.rare.type` | 49.8 (200 / 0) | 20559.5 (6 / 9) |
| `prefix.mid.type` | 73.5 (200 / 0) | 20958.9 (6 / 9) |
| `substring.common` | 20004.9 (6 / 9) | 76.5 (200 / 0) |
| `substring.mid` | 233.5 (200 / 0) | 3717.5 (33 / 0) |
| `substring.mid.type` | 41.4 (200 / 0) | 4438.8 (30 / 0) |
| `selective.common.deleted` (D98) | not measured | 99.0 (200 / 0) |
| `selective.common.artifact_tiny` (D98) | not measured | 41683.3 (5 / 8) |
| `selective.common.typepair` (D98) | not measured | 61.7 (200 / 0) |

`search_word_p95_ms` is 20958.9 ms (was 20006.1) against <= 300 and `search_substring_p95_ms` 4438.8 ms (was 20004.9) against <= 1000: both still miss. The common-word cells, which the plan targets, went from 643 ms and 20 s to 57 to 77 ms. The mid and rare cells, which the FTS-first plan answered in 25 to 233 ms in the baseline, went the other way (3 to 21 s). The likely cause, not proven by this run, is the choice D98 names: a word with at least 4096 hits flips to index-first, which walks the time index and probes the full-text index once per row, and a filter that keeps a small share of the rows (a type, a time window) makes that walk long; no EXPLAIN or profile was taken at 10M to confirm it. Of the three cells added for D98, `selective.common.artifact_tiny` (a common word in the one small artifact) is the worst (5 samples, 8 timeouts); `deleted` (99 ms) and `typepair` (62 ms) are within the 300 ms word bar. Whether the cold cache or the plan accounts for the mid and rare cells cannot be separated from this one run; the `final` run (fresh data, same code) is the second observation and is compared with these numbers in the Task 14 notes. No code change is made in this task (D98); what to do about it is for the coordinator and Task 16 (limitations).

### The 10M search and stats re-measure (`search-stats-10m`, 5D Task 14m)
Phases `search` and `stats` (and, as a separate invocation of the same case and code, `probes`) on the 10,000,000-record clean case, code of d16cba3 (Task 14n bands and filter probe, Task 14o single-pass stats), an idle machine, through `heavy.sh`, `go test -v`. The case had just been read by the `verify-10m` run, so the file cache held whatever the end of that verify left; it is neither the cold state of `search-retune` nor the fresh-ingest state of `final`. p95 in ms of 200 samples unless stated, no cell timed out. The list matrix (`queries`) was not re-measured: nothing in the list path changed since `final`.

| Cell | `final` p95 (samples / timeouts) | `search-stats-10m` p95 | Bar |
|---|---|---|---|
| `word.common.type` | 36.6 (200 / 0) | 121.4 | 300 (word row) |
| `word.common.time` | 58.2 (200 / 0) | 92.3 | 300 |
| `word.mid.type` | 2,551.8 (76 / 0) | 26.8 | 300 |
| `word.mid.time` | 3,148.6 (47 / 0) | 37.5 | 300 |
| `word.rare.type` | 21,044.1 (6 / 9) | 52.5 | 300 |
| `prefix.mid.type` | 20,997.5 (6 / 9) | 77.5 | 300 |
| `substring.common` | 73.0 (200 / 0) | 128.3 | 1,000 (substring row) |
| `substring.mid` | 4,225.3 (33 / 0) | 61.7 | 1,000 |
| `substring.mid.type` | 8,957.1 (25 / 0) | 59.3 | 1,000 |
| `selective.common.deleted` (D98) | 103.8 (200 / 0) | 119.6 | none |
| `selective.common.artifact_tiny` (D98) | 43,778.8 (4 / 7) | 13.2 | none |
| `selective.common.typepair` (D98) | 63.7 (200 / 0) | 97.1 | none |
| `selective.common.pathprefix` (S13, new) | not measured | 1,042.9 (119 samples: the 120 s cell budget ended first) | none |

- `search_word_p95_ms` 121.4 ms against <= 300: pass (was 21,044). `search_substring_p95_ms` 128.3 ms against <= 1000: pass (was 8,957).
- The common-word cells are 1.6 to 3.3 times slower than in `final` (`word.common.type` 36.6 to 121.4 ms, `word.common.time` 58.2 to 92.3 ms, `substring.common` 73.0 to 128.3 ms). The probes below (15 ms for the large one) explain a part, not all, of the difference, and no profile was taken to attribute the rest. They stay far under the bars. One run of each, so the difference also carries the run-to-run noise of a laptop.
- S13: a path prefix with a common word (`/data/7/`, one of 200 directories of the generated source paths, not served by an index, so the filter is never probed and the plan keeps the hint) costs 1,042.9 ms at p95, which is above 300 ms; that is the bar of the word row, and this cell has no bar of its own (it is not part of that row). The plan walks the time index and tests the prefix per row, as `docs/limitations.md` says. It is the one search cell above 300 ms.
- S14 (a superseded run present, where the filter probe joins `record_batches`): not measured. No superseded 10M case exists (the 10M case is read-only and its supersede and superqueries phases were not run), and the 2M copies of this task were not superseded.
- Probe cost (S6), warm, mean of 20 calls after the first, in the page's own read transaction, ms. The hits column is capped by the probe's LIMIT:

| Query | Text probe, LIMIT 4096 | hits | Text probe, LIMIT 262145 | hits | Filter probe (LIMIT 4096) |
|---|---:|---:|---:|---:|---:|
| common word | 0.29 | 4,096 | 15.17 | 262,145 | not run (no filter) |
| mid word | 0.30 | 4,096 | 2.30 | 33,064 | not run |
| prefix | 11.48 | 4,096 | 23.07 | 199,887 | not run |
| common word, type filter (`note`) | 0.31 | 4,096 | 14.99 | 262,145 | 0.23 (not tiny) |
| common word, deleted only | 0.30 | 4,096 | 15.08 | 262,145 | 0.15 (not tiny) |

The large probe costs 15 ms on the common word and 23 ms on the prefix. The first call alone read 15.4 to 22.4 ms for those, within 1.5 ms of the mean; the index pages had been read by the search matrix in the invocation before, so these are warm costs and a cold cost was not measured. The platform clock ticks in steps of several ms, so single calls read as multiples of the step and the mean of 20 is the figure. The filter probe is below 0.3 ms.
- Stats (`stats_type_s`, worst of three calls each): 42.80 s against <= 3: miss (was 33.19 s in `final`, 61.63 s in `stats-retune`, 104.03 s in the baseline). `stats.overview_s` 36.59 s, `stats.group_s` 6.22 s, `stats.index_s` below the clock step. The worst call is the first, with a file cache that the verify before it had filled with other pages. `get_p95_ms` 270.8 ms.

### OpenArtifact manifest cache (5D Task 12)
A small benchmark, not a 10M run. Same machine as the baseline, `BenchmarkOpenArtifact`, `-count=3`, through `heavy.sh`, code of the Task 12 commit. ns/op, three runs each; the median of the 10,000-line row is the `open_artifact_ms` figure.

| Manifest lines | Before (baseline, no cache) | After (stat-validated cache) |
|---|---|---|
| 100 | 501,305 / 512,234 / 521,564 | 129,608 / 169,529 / 128,050 |
| 1,000 | 5,131,222 / 4,152,013 / 3,641,574 | 129,171 / 132,658 / 128,377 |
| 10,000 | 31,736,368 / 31,954,174 / 30,144,010 | 208,934 / 296,430 / 193,829 |

`open_artifact_ms` went from 31.74 ms to 0.209 ms (median of 3), under the <= 1 ms threshold. The remaining cost per open is the stat of the manifest, the linear scan of the cached records for the id, and the artifact file checks (link walk, open, regular-file and size checks), which the cache does not touch. The time still grows a little with the line count because the scan is linear. The cache is valid only while the manifest is the same file with the same size and modification time; the residual is in `docs/limitations.md`.

### LX-6 normalization and ingest check
Not a 10M run (ruling M17): the scan and the run index sit off the list and search SQL paths, and the plan-shape tests are unedited. Figures, not gates. Same machine as the other benchmarks (12th Gen Intel Core i7-1265U), `go test -run '^$' -bench ... -count 3` through `heavy.sh`, BASE `028f386` against the LX-6 branch. The benchmark file was copied into the BASE tree.

`BenchmarkNormalizeText` (200-byte ascii, `café Straße` repeated, `日本語のテキスト` repeated), ns/op, three runs each:

| Input | BASE | LX-6 | B/op, allocs/op (BASE, LX-6) |
|---|---|---|---|
| ascii | 12,437 / 11,633 / 11,616 | 10,970 / 11,908 / 12,170 | 672, 3 (both) |
| latin | 16,516 / 15,535 / 15,027 | 18,072 / 14,820 / 14,830 | 1,232, 5 (both) |
| cjk | 16,564 / 18,391 / 17,649 | 21,576 / 21,808 / 20,354 | 896, 3 and 1,312, 4 |

The ascii and latin paths are unchanged within noise: the segmentation step returns its input without allocating when the text holds no Han, Hiragana or Katakana letter. Text with CJK letters costs about 20% more (one extra allocation for the inserted spaces), which is the work of putting a space between letters.

`BenchmarkIngest/batch1000` (records/s, three runs): BASE 3,794 / 3,688 / 3,552; LX-6 3,577 / 3,604 / 4,227. No difference beyond run-to-run noise; the ingest corpus is ASCII.

The deterministic guard is `TestNormalizeTextASCIICostGuard` (at most 500 microseconds per 200 ascii bytes, about 40 times the measured cost) together with `TestSegmentUnigramsIsAFreeNoOpWithoutCJK` (0 allocations when there is nothing to segment).

## Parser performance (sub-project 4, plan 4H)

Risk R8 of the sub-project 4 spec asked three questions: is an input below 256 MiB served from memory, is a larger one streamed, and is memory held to a stated line. `TestScaleParse` (`go test -tags scale ./internal/artparse/`, one phase per process chosen by `MINUTIAE_SCALE_PHASE`, run through `heavy.sh`; `docs/testing.md`) measures them. The spec sets no time threshold, so none is asserted: throughput and per-job time are recorded only.

Machine: Intel i7-1265U (10 cores, 12 threads), 15.4 GB RAM, NVMe, Windows 11, go1.26.8, run on 2026-10-30 at commit fe0d7ab plus the uncommitted test fixes of the same plan (`debug.FreeOSMemory` before the run, `rssVerdict`), beside the other builders of the plan (the machine is shared; each run holds the machine-wide lock but a builder's editor, Docker Desktop and the user's applications run beside it). Disk used by the five phases: 5.0 GB in the scale directory (inputs 1.5 GB, cases 3.5 GB), deleted after the run. Inputs: `mmssms-200m.db` 209,940,480 bytes, 855,000 `sms` rows; `mmssms-1g.db` 1,342,775,296 bytes (1.25 GiB), 5,460,000 rows; both written through the SQL engine from `tools/fixtures/schemas/android-telephony/mmssms-aosp-baseline.sql`, bodies 40 to 160 bytes and every 50th row 2 to 4 KiB (overflow pages). `decode-*` run `android.mmssms` through `Host.Run` with a counting writer (the parse without the records writer); `ingest-200m` and `jobs-500` use the real records writer. `jobs-500` is 500 `android.calllog` bundles of 20 to 36 rows under `/data/user/<n>/`.

| Phase | MemBudget | Input bytes | Records | Seconds | Records/s | MiB/s | Peak RSS | RSS line | Streamed | Outcome |
|---|---|---|---|---|---|---|---|---|---|---|
| `decode-200m` | 1 GiB | 209,940,480 | 855,000 | 13.0 | 65,799 | 15.4 | 545 MiB | input + 2 GiB = 2,248 MiB (pass) | no | complete |
| `decode-1g` | 256 MiB | 1,342,775,296 | 5,460,000 | 96.0 | 56,892 | 13.3 | 136 MiB | 512 MiB (pass) | yes | complete |
| `ingest-200m` | 1 GiB | 209,940,480 | 855,000 | 224.7 | 3,805 | 0.89 | 698 MiB | input + 2 GiB = 2,248 MiB (pass) | no | complete |
| `jobs-500` | 256 MiB | 6,144,000 (500 files) | 13,965 | 74.5 | 187 | 0.08 | 94 MiB | 512 MiB (pass) | no | 500 of 500 complete |

`jobs-500` per-job time (the `Duration` of each job, parse and ingest of one bundle): mean 147.3 ms, p95 276.4 ms; the whole run, 74.5 s, is 149 ms per job including the host's per-job audit entries and re-hash.

What R8 asked, answered:
- Below 256 MiB in memory: shown. The 200 MiB input has no `streamed` entry in `parse.job.end` (both `decode-200m` and `ingest-200m`).
- Above it streamed: shown. The 1.25 GiB input is listed as streamed.
- Memory held to the lines: shown on this platform. In memory, the peak (545 MiB decode, 698 MiB ingest) is far below `input size + 2 x MemBudget`; streamed, 1.25 GiB costs 136 MiB (it does not cost its size) and 500 jobs at a 256 MiB budget cost 94 MiB, both below `2 x MemBudget` = 512 MiB. A platform that cannot read the peak (`peakrss_other_test.go`) skips the phase with "peak RSS not measured on this platform": it is "not measured" there, never a pass.

Caveats. The peak is the high-water mark of the whole test process (Windows peak working set), so it includes the phase's setup (capturing the input into a case, and for `jobs-500` generating the bundles in process): it is an upper bound of the parse. The ingest rate (3,805 records/s) is the records writer's (FTS maintenance and fsync, see the ingest bullets above), not the parsers': the same 855,000 rows decode at 65,799 records/s. Times on a shared machine vary: the first `decode-200m` run of this plan (118.4 s, 7,221 records/s, peak RSS 581 MiB, same code) ran while another builder's check was using the machine; the table is the later run. One run per phase, so there is no spread. The Linux `VmHWM` path and the unmeasured path were not run (Windows only).

## WhatsApp msgstore at 1,000,000 messages (plan 4I)

Spec section 14 of plan 4I asked for a parse of a synthetic msgstore.db of at least 1,000,000 messages. The phases `whatsapp-gen` and `whatsapp-decode-1m` of `TestScaleParse` (`go test -tags scale -run TestScaleParse ./internal/artparse/`, one phase per process, in the background) write and parse it; `TestScaleLookupCost` (`internal/parsers/androidwhatsapp`, `-tags scale`, `MINUTIAE_SCALE_WA_DB`) counts what the parse costs in lookups. The store is a modern schema (`modern-2026.sql`) written by the engine: 1,000,000 `message` rows over 1,000 chats, 10% of them image messages with a `message_media` row (100,000 attachments), 200 `deleted_chat_job` rows and no side rows for the other message features.

Machine: Intel i7-1265U (10 cores, 12 threads), 15.4 GB RAM, NVMe, Windows 11, go1.26.8, run on 2026-11-17 at commit 4b4d494 plus the uncommitted files of plan 4I task 15 (the tests and the scale phases), beside other projects on the same machine.

| Phase | MemBudget | Input bytes | Records | Seconds | Records/s | MiB/s | Peak RSS | Streamed | Outcome |
|---|---|---|---|---|---|---|---|---|---|
| `whatsapp-gen` | | 215,130,112 | (1,000,000 messages written) | 17 | | | | | generated |
| `whatsapp-decode-1m` | 1 GiB | 215,130,112 | 1,000,000 | 47.1 | 21,217 | 4.4 | 1,421 MiB | no | complete |

The input is below `MemInputMax` (256 MiB), so it is served from memory; the peak resident set (1,421 MiB) is the high-water mark of the whole test process, which includes the capture of the input into a case, and is far below `input size + 2 x MemBudget` (2,263 MiB). The scale phase registers the parser under a synthetic source hash: the phase registers the one parser directly, not through the release registry (whose registration holds the generated hash), and the measurement does not depend on the identity.

What the parse costs, counted over the same store by `TestScaleLookupCost` (the four mappings run through `rowrun.Run` with a counting mapping context and a counting `Lookuper`; 42.7 s with that instrumentation and the harness's sealed readers):

| Cost | Measured | What the plan expected |
|---|---|---|
| Side-table lookups per message row | 8.10: one `Get` each of `chat`, `jid`, `message_edit_info`, `message_ephemeral`, `message_forwarded`, `message_quoted`, `message_revoked` and `message_view_once_media`, and 0.10 of `message_media`; no `Match` | about 12 (met: fewer, because this store holds no system, location, vCard, LID or call rows, each of which adds lookups) |
| Case searches per attachment (`Lookuper.Find`) | 1.00 (100,000 for 100,000 attachments) | once per attachment (met) |
| The census, the second open and one extra scan of each counted table (4I-R2) | 1.8 s of 41.9 s (4.4% of the parse), and 1.7 s in the first run | a measured cost (limitation 15) |

Two bounds of the hostile tests, which the plan stated, are not met and are recorded rather than hidden (`docs/limitations/parsers.md`, item 15): a 64 MiB blob in an unread column is charged twice to the budget by the decoder, so MemBudget 128 MiB is the typed `ErrBudget` and 256 MiB parses; and the join index of a million `message_vcard` rows is charged about 260 MiB, so 256 MiB is the typed `ErrBudget` and the default 1 GiB parses.

## WhatsApp iOS ChatStorage at 1,000,000 messages (plan 4I2)

Plan 4I2 (ruling 4I2-R14) asked for one measurement of `ios.whatsapp.chats` on a synthetic ChatStorage.sqlite of at least 1,000,000 messages, the database file plus the peak resident set within 2 GiB. The phases `waios-gen` and `waios-decode-1m` of `TestScaleParse` (`go test -tags scale -run TestScaleParse ./internal/artparse/`, one phase per process) write and parse it. The store is the committed DDL snapshot (`tools/fixtures/schemas/whatsapp-ios/chatstorage.sql`) written by the engine: 1,000,000 `ZWAMESSAGE` rows over 1,000 chat sessions (the first 100 of them groups, each with one `ZWAGROUPMEMBER` row), 10% of them image messages with a `ZWAMEDIAITEM` row, and a `Z_PRIMARYKEY` naming the two entities the parser needs. The primary sits at an app-group extraction path, so attachments are looked up in the case (none is found).

Machine: Intel i7-1265U (10 cores, 12 threads), 15.4 GB RAM, NVMe, Windows 11, go1.26.8, run on 2026-11-18 at commit 85bc822, at below-normal priority, with no other build or test running.

| Phase | MemBudget | Input bytes | Records | Seconds | Records/s | MiB/s | Peak RSS | Streamed | Outcome |
|---|---|---|---|---|---|---|---|---|---|
| `waios-gen` | | 167,206,912 | (1,000,000 messages written) | 3 | | | | | generated |
| `waios-decode-1m` | 1 GiB | 167,206,912 | 1,000,000 | 45.3 | 22,077 | 3.5 | 1,336 MiB | no | complete |

The input is below `MemInputMax` (256 MiB), so it is served from memory. The database file plus the peak resident set is 1,495 MiB, within the 2 GiB cap the phase asserts (`peak_rss_limit` 1,980,276,736 bytes = 2 GiB minus the file). The peak is the high-water mark of the whole test process (Windows peak working set), which includes the capture of the input into a case, so it is an upper bound of the parse. The `waios-gen` seconds are the test's own run time (the phase does not time the write). One run per phase, so there is no spread; the parse registers the one parser directly under a synthetic source hash, as the Android phase does, and the measurement does not depend on the identity.

## Android calendar.db at 500,000 events (plan 4I3)

Plan 4I3 (4I3-P12) asked for one measurement of `android.calendar` on a synthetic calendar.db of 500,000 `Events` rows with 900,000 `Attendees` (below the join-index cap of 1,000,000 entries per column, so every join stays decided) and 500,000 `Reminders`, the database file plus the peak resident set within 2 GiB. The phases `calendar-gen` and `calendar-decode` of `TestScaleParse` (`go test -tags scale -run TestScaleParse ./internal/artparse/`, one phase per process) write and parse it. The store is the committed 601 snapshot (`tools/fixtures/schemas/calendar-android/601.sql`, user version 601) written by the engine: 10 calendars; 500,000 one-hour events in Europe/Berlin, every 20th all-day and every 50th a weekly series with a duration; the attendees spread over the events in turn (the first 400,000 events have two); one reminder per event. The parse runs through the host with a counting writer that also counts the records naming an undecided join.

Machine: Intel i7-1265U (10 cores, 12 threads), 15.4 GB RAM, NVMe SK hynix PC801 512 GB, Windows 11 Pro, go1.26.8 (`GOTOOLCHAIN=go1.26.8`, `go version go1.26.8 windows/amd64`), `CGO_ENABLED=0`, `GOMAXPROCS=2`, at below-normal priority, run on 2026-11-19 at commit e35db50 plus the uncommitted files of the plan 4I3 task 6 fix round 1 (which do not change the parse path of this store). Host load: the machine was not idle; the user's other workloads ran beside the measurement. CPU load sampled every 10 to 15 s during the two phases ranged from 3% to 100% (11 samples: 79, 56, 26, 3, 100, 68, 82, 74, 83, 80, 91%), and free RAM fell once to 327 MiB (otherwise 3.0 to 4.3 GiB), so the seconds are an upper bound of what the parse costs on this machine.

| Phase | MemBudget | Input bytes | Records | Seconds | Records/s | MiB/s | Peak RSS | Streamed | Outcome |
|---|---|---|---|---|---|---|---|---|---|
| `calendar-gen` | | 211,177,472 | (500,000 events, 900,000 attendees, 500,000 reminders written) | 11 | | | | | generated |
| `calendar-decode` | 1 GiB | 211,177,472 | 500,000 | 128.8 | 3,883 | 1.6 | 1,787 MiB | no | complete |

Every record is one `Events` row (500,000 of 500,000), none was rejected, the job raised no warning and no record names an undecided join (`raw.join_undecided`). The input is below `MemInputMax` (256 MiB), so it is served from memory. The database file plus the peak resident set is 2,084,872,192 bytes (1,988 MiB), within the 2 GiB cap the phase asserts (`peak_rss_limit` 1,936,306,176 bytes = 2 GiB minus the file) by about 60 MiB: the margin is small, and a store much larger than this one would exceed it at MemBudget 1 GiB. The peak is the high-water mark of the whole test process (Windows peak working set), which includes the capture of the input into a case, so it is an upper bound of the parse. The `calendar-gen` seconds are the time the phase logs for the write. The parse is about five times slower per record than the WhatsApp parses above: each event makes one `Get` (its calendar) and five `Match` joins (attendees, reminders, alerts, extended properties, raw times), and the join indexes of `Attendees` and `Reminders` hold 1,400,000 entries. One run per phase, so there is no spread; the phase registers the one parser directly under a synthetic source hash (the parser is not in the release registry in this task), and the measurement does not depend on the identity. An earlier run of the same phases on the same day under the host's default go1.27.3 (not the project toolchain, so not recorded as a row) took 130.6 s with a peak of 1,653 MiB.

## Telegram cache4.db at 1,000,000 messages (plan 4I4)

Plan 4I4 (4I4-P14) asked for one measurement of `android.telegram` on a synthetic cache4.db of 1,000,000 `messages_v2` rows with 10,000 `users` and 1,000 `chats`, with zero records in a `budget` state (F8) and the database file plus the peak resident set within 2 GiB. The phases `telegram-gen` and `telegram-decode` of `TestScaleParse` (`go test -tags scale -run TestScaleParse ./internal/artparse/`, one phase per process) write and parse it. The store is the committed v181 snapshot (`tools/fixtures/schemas/telegram-android/v181.sql`, user version 181) written by the engine: 10,000 users (a `TL_user` blob with a first name and a phone), 1,000 chats (a `TL_chat` blob with a title) and 1,000,000 messages over 1,000 dialogs in turn (500 user dialogs, 500 basic groups whose `chats` rows exist), each a `TL_message` text blob of 20 to 80 bytes of text with one bold entity and a trailer string, every 4th one outgoing; the blobs come from the test's own TL writer (spec 6.5). The parse runs through the host with a counting writer that also counts the records of each type, those naming an undecided join and those with a `budget` state in `raw.data_state` or any `raw.<col>_state`. Since the fix below, `telegram-decode` lowers the garbage collector's memory limit to twice the budget as the CLI does (`internal/cli/parse_recover.go`, `runHost`) and logs the peak live heap (`/memory/classes/heap/objects:bytes`) and Go-mapped memory sampled through `runtime/metrics` every 50 ms.

Machine: Intel i7-1265U (10 cores, 12 threads), 15.4 GB RAM, NVMe SK hynix PC801 512 GB, Windows 11 Pro, go1.26.8 (`GOTOOLCHAIN=go1.26.8`, `go version go1.26.8 windows/amd64`), `CGO_ENABLED=0`, `GOMAXPROCS=2`, at below-normal priority, all runs on 2026-11-20 on code of commit 9df184e (the first two runs at 26de920 with the uncommitted task 13 files, which do not touch the parse path) plus, for the last run, the uncommitted fix of task 13 fix 1. Host load: the machine was not idle; CPU load sampled every 10 to 15 s ranged from 32% to 94% during the runs (71 and 94% during the two `telegram-gen` runs; 59, 54, 1% in the first decode; 70, 62, 72, 44% in the second; 74, 32, 53% in the third), with 2.3 to 4.5 GiB of RAM free, so the seconds are an upper bound of what the parse costs on this machine.

| Phase | MemBudget | Input bytes | Records | Seconds | Records/s | MiB/s | Peak RSS | Streamed | Outcome |
|---|---|---|---|---|---|---|---|---|---|
| `telegram-gen` | | 215,695,360 | (1,000,000 messages, 10,000 users, 1,000 chats written) | 3 | | | | | generated |
| `telegram-decode` (first run, collector limit not set) | 1 GiB | 215,695,360 | 1,010,000 | 36.1 | 27,952 | 5.7 | 2,052 MiB | no | complete; the 2 GiB bound failed |
| `telegram-decode` (diagnostic, collector limit 2 GiB as the CLI) | 1 GiB | 215,695,360 | 1,010,000 | 33.0 | 30,571 | 6.2 | 1,950 MiB | no | complete; the 2 GiB bound failed |
| `telegram-decode` (after task 13 fix 1) | 1 GiB | 215,695,360 | 1,010,000 | 19.9 | 50,678 | 10.3 | 531 MiB | no | complete |

Every `messages_v2` row is one message record (1,000,000) and every `users` row one contact (10,000) in every run; none was rejected, the job raised no warning, no record is in a `budget` state (F8 holds: every decode's charge is freed with its row) and no record names an undecided join. The input is below `MemInputMax` (256 MiB), so it is served from memory. The first run's file plus peak was 2,258 MiB, above the 2 GiB cap the phase asserts (`peak_rss_limit` 1,931,788,288 bytes = 2 GiB minus the file); the diagnostic run with the collector limit as the CLI sets it was still over (2,156 MiB), with a peak live heap of 1,698 MiB: the heap kept after each collection grew linearly with the rows read (from about 240 MB to about 930 MB, gctrace), so it was retained memory, not collector slack. A heap profile taken at 900,000 records put 485 MB under `sqlitedb.(*Context).Get`: the mapping Context kept one clone of the joined `users` or `chats` row per lookup (one per message) until it rotated under budget pressure, and the clones charged the budget less than they cost the Go heap, so no rotation came before the end. Task 13 fix 1 makes the Context hand out a row it already holds again (`TestContextReusesTheRowsItHolds`): the million lookups now hold the 1,000 distinct joined rows (500 `users`, 500 `chats`). After it the file plus peak is 737 MiB (peak live heap 490 MiB), within the cap by about 1.3 GiB, and the parse is 1.8 times faster. The peak is the high-water mark of the whole test process (Windows peak working set), which includes the capture of the input into a case and the in-memory copy of the input, so it is an upper bound of the parse. The `telegram-gen` seconds are the time the phase logs for the write (the store was written twice, the same bytes from a fixed seed). One run per configuration, so there is no spread; the phase registers the one parser directly under a synthetic source hash (the parser is not in the release registry in this task), and the measurement does not depend on the identity.

Typed recovery cost (not measured): the typed recovery pass of `android.telegram` builds the mid index of the recovered row's table (`messages` or `messages_v2`) once per recovery Context, and `recrun` Context rotation rebuilds it (bounded: at most once per 1,000 rows, a full table scan each time). The scale fixture has no recovered rows, so this path is unmeasured at scale.

## Google Messages bugle_db at 1,000,000 messages (plan 4I5)

Plan 4I5 (spec 9) asked for one measurement of `android.googlemessages` on a synthetic `bugle_db` of 1,000,000 `messages` rows, with no undecided join, no budget state and the database file plus the peak resident set within 2 GiB. The phases `gmessages-gen` and `gmessages-decode` of `TestScaleParse` (`go test -tags scale -run TestScaleParse ./internal/artparse/`, one phase per process) write and parse it. The store is the cited AOSP v2 schema written by the engine: 1,000,000 messages, 1,000,000 parts (one text part per message), 1,000 conversations, 3,000 `conversation_participants` rows and 3,001 participants. The parse runs through the host with a counting writer that counts the records of each type, those naming an undecided join and those with a `budget` state; it logs the peak live heap and Go-mapped memory sampled through `runtime/metrics` every 50 ms.

Machine: Intel i7-1265U (10 cores, 12 threads), 15.4 GB RAM, NVMe SK hynix PC801 512 GB, Windows 11 Pro, go1.26.8 (`GOTOOLCHAIN=go1.26.8`), `CGO_ENABLED=0`, `GOMAXPROCS=2`, at below-normal priority, on code of commit a107626. One run per phase; the host load was not sampled.

| Phase | MemBudget | Input bytes | Records | Seconds | Records/s | MiB/s | Peak RSS | Streamed | Outcome |
|---|---|---|---|---|---|---|---|---|---|
| `gmessages-gen` | | 133,087,232 | (1,000,000 messages, 1,000,000 parts, 1,000 conversations, 3,000 conversation_participants, 3,001 participants written) | 8 | | | | | generated |
| `gmessages-decode` | 1 GiB | 133,087,232 | 1,000,000 | 63.4 | 15,770 | 2.0 | 1,949,687,808 B (1,859 MiB) | no | complete |

Every `messages` row is one message record (1,000,000), every part joined its message; the job raised 0 warnings, no record names an undecided join (0) and none is in a `budget` state (0). The phase asserts the peak resident set against the limit 2,014,396,416 bytes (2 GiB minus the file): the peak of 1,949,687,808 bytes passes with about 3% margin (64,708,608 bytes, about 62 MiB). The margin is thin: the peak heap objects (live plus not yet collected) were 1,712 MiB; no gctrace or profile was taken, so retention is not established; a store over 1,000,000 parts cannot build the parts index (every Body is stated undecided), so the measured point is near the worst case for the parts join, and the remaining growth term is the id set, so a modestly larger store, or the same store on a host whose collector runs later, may exceed the 2 GiB bound; this measurement does not show headroom. The peak is the high-water mark of the whole test process (Windows peak working set), including the capture of the input into a case and its in-memory copy. Source logs: the coordinator's `scale-gmessages-gen.txt` and `scale-gmessages-decode.txt` of plan 4I5 Task 7.

Typed recovery cost (not measured): the typed pass decides the join basis once per run (two lookups in `sqlite_master` and `sqlite_sequence`) and, for each recovered part that joins, reads the live message, its sender and self rows and its conversation's members without the job's member cache. The scale fixture has no recovered rows, so this path is unmeasured at scale.

## Telegram cache4.db at 1,000,000 messages with a media mix (plan 4I4b)

Plan 4I4b (Q17, B5) re-measured `android.telegram` once after its constructor table grew (535 rows) and its raw keys were added, because a media row now decodes 40 to 120 fields instead of 10 to 20 (spec section 13). The phases and the method are those of the section above (plan 4I4): `telegram-gen` and `telegram-decode` of `TestScaleParse` (`go test -tags scale -run TestScaleParse ./internal/artparse/`, one phase per process), the same 1,000,000 `messages_v2` rows over 1,000 dialogs, 10,000 `users` and 1,000 `chats`, MemBudget 1 GiB, the collector's memory limit at twice the budget. What changed is the message blobs (`tgMessage` in `scale_test.go`, by message id `i`): `i%10 < 3` (30%) carries a `TL_messageMediaPhoto` of a `TL_photo` with three `TL_photoSize` (90, 320 and 800 pixels, 1 to 50 KB declared), `i%10 == 3` (10%) a `TL_messageMediaDocument` of a `TL_document` (`application/pdf`, a filename `doc<i>.pdf`, an image size and an animated attribute), `i%10 == 4` (10%) `TL_messageReactions` with two `TL_reactionCount`; the other 50% are the text-only blobs of plan 4I4. The phase now also asserts zero message records whose `raw.data_state` is not `decoded` and 100,000 attachments with a name (one per document message), beside the earlier count, undecided-join, budget-state and 2 GiB assertions.

Machine: Intel i7-1265U (10 cores, 12 threads), 15.4 GB RAM, NVMe SK hynix PC801 512 GB, Windows 11 Pro, go1.26.8 (`GOTOOLCHAIN=go1.26.8`), `CGO_ENABLED=0`, `GOMAXPROCS=2`, at below-normal priority, run on 2026-11-27 on code of commit bd21fee (the commit that added the media mix and this section). Host load: only editor processes were running; CPU load read once before the decode was 6%, and was not sampled during it (the sampler failed to record), so the seconds are as for an idle host, not an upper bound.

| Phase | MemBudget | Input bytes | Records | Seconds | Records/s | MiB/s | Peak RSS | Streamed | Outcome |
|---|---|---|---|---|---|---|---|---|---|
| `telegram-gen` | | 273,342,464 | (1,000,000 messages, 10,000 users, 1,000 chats written) | 3 | | | | | generated |
| `telegram-decode` | 1 GiB | 273,342,464 | 1,010,000 | 32.1 | 31,496 | 8.1 | 144,707,584 B (138 MiB) | yes | complete |

Against plan 4I4 (after its task 13 fix 1: 215,695,360 bytes, 19.9 s, 50,678 records/s, 10.3 MiB/s, peak 531 MiB, in memory): the parse is 1.6 times slower (32.1 s against 19.9 s, 31,496 against 50,678 records per second), and the peak resident set is lower, not higher, for a reason that is not a saving of the parser. The media blobs make the store 27% larger (273,342,464 bytes), which puts it above `MemInputMax` (256 MiB = 268,435,456 bytes): the input is therefore streamed through a section of the verified size (and pre-hashed and re-hashed), where the 4I4 store was served from memory. The two peaks are not comparable: 138 MiB here contains no copy of the input, 531 MiB there contained one of 206 MiB. The seconds are comparable as a cost of the workload, but the streamed input adds its own reads and the second hash to them, so the whole 1.6 times is not the table's cost. Peak live heap objects were 71 MiB and peak Go-mapped memory 87 MiB (`runtime/metrics`, every 50 ms), against 490 MiB live heap in 4I4 (which held the input). The file plus the peak is 418,050,048 bytes (399 MiB), within the 2 GiB cap by about 1.6 GiB.

Every `messages_v2` row is one message record (1,000,000) and every `users` row one contact (10,000); none was rejected, the job raised no warning, no record is in a `budget` state, none names an undecided join, no message record has a `raw.data_state` other than `decoded`, and 100,000 attachments carry a name. One run, so there is no spread; the phase registers the one parser directly under a synthetic source hash, and the measurement does not depend on the identity. The peak is the high-water mark of the whole test process (Windows peak working set), including the capture of the input into a case, so it is an upper bound of the parse. A store of the 4I4 size with this mix, served from memory, was not run, so the split of the 1.6 times between the table and the streaming is not measured.

## Telegram cache4.db at 1,000,000 messages with keyboards and polls (plan 4I4c)

Plan 4I4c (Q16) re-measured `android.telegram` once after Stage B: its constructor table grew to 629 rows (from 535) and a message now also states inline reply markup with its buttons and polls with their answers and results in `raw`. The phases and the method are those of the two sections above: `telegram-gen` and `telegram-decode` of `TestScaleParse` (`go test -tags scale -run TestScaleParse ./internal/artparse/`, one phase per process), the same 1,000,000 `messages_v2` rows over 1,000 dialogs, 10,000 `users` and 1,000 `chats`, MemBudget 1 GiB, the collector's memory limit at twice the budget. What changed is the message blobs (`tgMessage` in `scale_test.go`, by message id `i`): the plan 4I4b mix is kept (`i%10 < 3` a photo, `i%10 == 3` a document, `i%10 == 4` reactions, the rest text only) and two kinds are added on ids that mix leaves free: `i%20 == 5` (5%, 50,000 messages) carries a `TL_replyInlineMarkup` of one row of four buttons (two URL buttons and two callback buttons with 8 bytes of data), `i%100 == 6` (1%, 10,000 messages) a `TL_messageMediaPoll` of a `TL_poll` with a question and four answers and a `TL_pollResults`. The phase now also asserts 50,000 message records that state `raw.reply_markup` and 10,000 that state `raw.poll`, beside the earlier zero records whose `raw.data_state` is not `decoded`, the 100,000 named attachments, and the count, undecided-join, budget-state and 2 GiB assertions.

Machine: Intel i7-1265U (10 cores, 12 threads), 15.4 GB RAM, NVMe SK hynix PC801 512 GB, Windows 11 Pro, go1.26.8 (`GOTOOLCHAIN=go1.26.8`), `CGO_ENABLED=0`, `GOMAXPROCS=2`, at below-normal priority, run on 2026-11-27 on `android.telegram` 1.2.3 at commit 8051fab (the parser code measured; this section's commit adds only the mix to the test and these notes). Host load: the machine was in use for editing and an IDE; CPU load read once before the decode was 14% and was not sampled during it, so the seconds are not those of an idle host. The run was made once and not repeated.

| Phase | MemBudget | Input bytes | Records | Seconds | Records/s | MiB/s | Peak RSS | Streamed | Outcome |
|---|---|---|---|---|---|---|---|---|---|
| `telegram-gen` | | 284,737,536 | (1,000,000 messages, 10,000 users, 1,000 chats written) | 4.49 (the whole gen-phase test process, setup included; the generator's own time was not captured) | | | | | generated |
| `telegram-decode` | 1 GiB | 284,737,536 | 1,010,000 | 43.3 | 23,332 | 6.3 | 112,250,880 B (107 MiB) | yes | complete |

Against plan 4I4b (same machine, same rows, also streamed: 273,342,464 bytes, 32.1 s, 31,496 records/s, 8.1 MiB/s, peak 138 MiB): the store is 4.2% larger (284,737,536 bytes, 11,395,072 more), both stores are above `MemInputMax` (256 MiB = 268,435,456 bytes) and both are streamed, so the mix crosses no threshold the earlier run had not crossed; the two runs are comparable in kind. The parse took 1.35 times as long (43.3 s against 32.1 s, 23,332 against 31,496 records per second) and the peak resident set was lower (107 MiB against 138 MiB). The slowdown is not attributed. Candidates are the larger table, the added objects (a keyboard of 6 objects in 5% and a poll of 12 objects in 1% of the messages) and the host load (read once, before the decode, at 14% against 6% for the 4I4b run), and none was isolated. The peak is lower (107 against 138 MiB); the cause is not measured, and one run each does not separate it from run-to-run variation. Peak live heap objects were 78 MiB and peak Go-mapped memory 100 MiB (`runtime/metrics`, every 50 ms). The file plus the peak is 396,988,416 bytes (379 MiB), within the 2 GiB cap by about 1.6 GiB. The 4I4 in-memory figures (19.9 s, 531 MiB) are not compared: that store was below `MemInputMax` and held a copy of its input.

Every `messages_v2` row is one message record (1,000,000) and every `users` row one contact (10,000); none was rejected, the job raised no warning, no record is in a `budget` state, none names an undecided join, no message record has a `raw.data_state` other than `decoded`, 100,000 attachments carry a name, 50,000 records state `raw.reply_markup` and 10,000 state `raw.poll`. One run, so there is no spread; the phase registers the one parser directly under a synthetic source hash. The peak includes the capture of the input into a case, so it is an upper bound of the parse. A real store (longer keyboards, polls with many answers and voters, other dialogs) is unmeasured.

## Telegram iOS Postbox at 1,000,000 messages (plan 4I6b)

Plan 4I6b (design 9, G8, rulings B6, Q17) asked for one measurement of `ios.telegram` 1.1.0 on a synthetic Postbox `db_sqlite` of 1,000,000 messages with referenced media, reactions, entities and read state, at MemBudget 1 GiB, with no `budget` state, no `undecided` join, every media ref resolved, the attachments one per file message, and the database file plus the peak resident set within 2 GiB. The phases `tgios-gen` and `tgios-decode` of `TestScaleParse` (`go test -tags scale -run TestScaleParse ./internal/artparse/`, one phase per process) write and parse it. The store is written by the engine with the pinned table definitions (`facts.tsv` `ddl.*`: `t0`, `t2`, `t6`, `t7` and `t14` rowid tables, `t4` and `t16` WITHOUT ROWID), version 25 in `t0` key 1, and values from the test's own Postbox writer (`scale_tgios_test.go`, built from the design's layouts and the pinned type hashes; it imports neither `iostelegram` nor `decode/postbox`): 1,000,000 `t7` messages over 1,000 dialogs in turn (500 user dialogs, 250 groups, 250 channels, every 4th message outgoing, 20 to 79 bytes of text), 10,500 `t2` rows (10,000 users, 250 groups, 250 channels), one `t4` index row per message, one `t14` row per dialog (an id-based state of namespace 0, the incoming and outgoing marks at the dialog's middle message) and an empty `t16`. By message index `i`: `i%10 < 3` embeds a `TelegramMediaImage` of two representations; `i%10 == 3` refers to the medium (0, `i`) through `t6`, a Direct `TelegramMediaFile` (`application/octet-stream`, 1,024 bytes, `f<i>.bin`) or, for `i%100 == 3`, a Reference to message `i-1`, which embeds that file beside its photo; `i%10 == 4` carries a `ReactionsMessageAttribute` (two results, one recent peer); `i%10 == 5` a `TextEntitiesMessageAttribute` (three entities). So `t6` holds 100,000 rows, 10,000 of them References, and the `t7` key index is built at exactly its cap of 1,000,000 entries (limitation item 17 of the Telegram iOS parser, `docs/limitations/parsers.md`: on a larger store every Reference is `undecided`). The parse runs through the host with a counting writer that also counts every state value in `raw` at any depth, the media ref states, the attachments, the records with entities and reactions and the incoming messages whose `read` is decided; the collector's memory limit is twice the budget, as the CLI sets it, and the peak live heap and Go-mapped memory are sampled through `runtime/metrics` every 50 ms.

Machine: 12th Gen Intel Core i7-1265U, 15 GiB RAM, SSD, Windows 11 Pro, go1.26.8 (`GOTOOLCHAIN=go1.26.8`), `CGO_ENABLED=0`, `GOMAXPROCS=2`, `-p=2`, at below-normal priority, run on 2026-12-06 on `ios.telegram` 1.1.0 at commit c4a2b95 (the parser code measured; this section's commit adds only the scale phases and these notes), with `TMP`, `TEMP` and `TMPDIR` under `MINUTIAE_SCALE_DIR` and `GOTMPDIR` outside it. Host load: CPU load read once before the decode was 3% with 6.7 GiB of RAM free; it was not sampled during the runs. After the measured run, the generator in `internal/artparse/scale_tgios_test.go` had a refactor-only change (one `t6` row-count formula and an unused field removed) that does not alter the written bytes; the smoke (`TestScaleParseSmoke`) was re-run green on it, and the full measurement was not repeated. The check of each ref's state (`resolved-direct` on `messages/10 - messages/100` refs, `resolved-embedded` on `messages/100`) was added to `tgios-decode` in the final review's fix wave and has run on the smoke only.

| Phase | MemBudget | Input bytes | Records | Seconds | Records/s | MiB/s | Peak RSS | Streamed | Outcome |
|---|---|---|---|---|---|---|---|---|---|
| `tgios-gen` | | 291,565,568 | (1,000,000 `t7`, 1,000,000 `t4`, 100,000 `t6`, 10,500 `t2`, 1,000 `t14` rows written) | 7 | | | | | generated |
| `tgios-decode` | 1 GiB | 291,565,568 | 1,010,000 | 26.4 | 38,301 | 10.5 | 974,921,728 B (930 MiB) | yes | complete |

Every `t7` row is one message record (1,000,000) and every `t2` user one contact (10,000); none was rejected, the job raised no warning, no state anywhere in `raw` is `budget` or `undecided`, all 100,000 messages with a media ref state `media_ref_state` `resolved` (90,000 refs `resolved-direct`, 10,000 `resolved-embedded`), 110,000 attachments carry a name (90,000 Direct files, 10,000 files resolved through a Reference and 10,000 embedded beside a photo), 100,000 records carry `raw.entities` and 100,000 `raw.reactions_results`, `read` is decided on all 750,000 incoming messages (375,000 read), and the note `t6_unreferenced` is 0. The store is above `MemInputMax` (256 MiB = 268,435,456 bytes), so it is streamed. Peak live heap objects were 851 MiB and peak Go-mapped memory 918 MiB. The file plus the peak is 1,266,487,296 bytes (1,208 MiB), within the 2 GiB cap the phase asserts (`peak_rss_limit` 1,855,918,080 bytes = 2 GiB minus the file) by 880,996,352 bytes (840 MiB).

Against the expected order (plan 4I4: 19.9 to 32.1 s; plan 4I5: peak heap 1,712 MiB): 26.4 s and a peak live heap of 851 MiB are in that order. Against the streamed Android Telegram runs of plans 4I4b and 4I4c (peak live heap 71 and 78 MiB), the live heap is more than ten times larger although this input is streamed too; the cause is not attributed (no profile or gctrace was taken). Candidates are the `t7` key index of 1,000,000 entries built for the References, the `t6` key index of 100,000 entries, the media cache (at most 100,000 entries, Q17) and the set of named `t6` keys behind `t6_unreferenced`. One run per phase, so there is no spread; the phase registers the one parser directly under a synthetic source hash, and the measurement does not depend on the identity. The peak is the high-water mark of the whole test process (Windows peak working set), including the capture of the input into a case, so it is an upper bound of the parse. The `tgios-gen` seconds are the time the phase logs for the write. A real store (other media classes, webpages, longer dialogs, more than 1,000,000 messages, where every Reference is `undecided`) is unmeasured.

Typed recovery cost (not measured): the typed pass looks each recovered `t7` row's key up in the live `t7` key index (`raw.live_key_state`); the scale store has no recovered rows, so this path is unmeasured at scale.

## Telegram iOS Postbox at 1,000,000 messages, re-measured (plan 4I6c)

Plan 4I6c (design 6.8, 12, rulings Q15, Q16, C5, P10) asked for one re-measurement of `ios.telegram` 1.2.0 after the generator fix and the Stage C mix, with the peak live heap attributed. The store is the 4I6b one (section above) with three changes in `scale_tgios_test.go`: the recent peer of a reaction on an outgoing message is the dialog's peer (in 4I6b it was the outgoing author 0, so a quarter of the recent peers read as `user:0`); a `t18` table (`facts.tsv` `table.keytype.t18` int64, rowid) with one `CachedUserData` per user, holding an about text `a` on even user indexes (5,000) and none on odd ones (5,000, `about_state absent`); and, on every message with `i%1000 == 7`, an embedded `TelegramMediaPoll` (kind poll, a question, two options with opaque ids, results of two entries), 1,000 in all. `tgios-decode` now also fails on a recent peer `user:0` or packed 0, on a user contact with neither `about` nor `about_state absent`, and on poll detail of `options_total` 2 on other than 1,000 records, and it logs both the peak heap objects (`/memory/classes/heap/objects:bytes`, the figure 4I6b called "peak live heap objects") and the peak live heap (`/gc/heap/live:bytes`, what the last collection kept).

Machine: as in 4I6b (12th Gen Intel Core i7-1265U, 15 GiB RAM, SSD, Windows 11 Pro), go1.26.8, `CGO_ENABLED=0`, `GOMAXPROCS=2`, `-p=2`, at below-normal priority, `MINUTIAE_SCALE_MACHINE=dev-workstation`, run on 2026-12-07 on `ios.telegram` 1.2.0 at commit 319e022 (the parser code measured; this section's commit adds only the harness changes above, which were in the working tree of the run, and these notes), with `TMP`, `TEMP` and `TMPDIR` under `MINUTIAE_SCALE_DIR` and `GOTMPDIR` outside it. Host load: CPU load read once before the decode was 0% with 6.8 GiB of RAM free; it was not sampled during the runs. Two runs, one phase per process each: a profile run (`MINUTIAE_SCALE_LABEL=4i6c-profile`, `MINUTIAE_SCALE_HEAPPROFILE=1`) and, separately, the timing run below (`MINUTIAE_SCALE_LABEL=4i6c`, no profile), each on a freshly generated store.

| Phase | MemBudget | Input bytes | Records | Seconds | Records/s | MiB/s | Peak RSS | Streamed | Outcome |
|---|---|---|---|---|---|---|---|---|---|
| `tgios-gen` | | 292,139,008 | (1,000,000 `t7`, 1,000,000 `t4`, 100,000 `t6`, 10,500 `t2`, 10,000 `t18`, 1,000 `t14` rows written) | 7 | | | | | generated |
| `tgios-decode` | 1 GiB | 292,139,008 | 1,010,000 | 25.3 | 39,939 | 11.0 | 996,737,024 B (951 MiB) | yes | complete |

Every `t7` row is one message record and every `t2` user one contact; none was rejected and the job raised no warning; no state anywhere in `raw` is `budget` or `undecided`; all 100,000 messages with a media ref are `resolved` (90,000 `resolved-direct`, 10,000 `resolved-embedded`), 110,000 attachments carry a name, 100,000 records carry `raw.entities` and 100,000 `raw.reactions_results`, and all 100,000 recent peers are an address other than `user:0`; `read` is decided on all 750,000 incoming messages; 5,000 contacts carry `about` and 5,000 `about_state absent`; 1,000 records carry poll detail of `options_total` 2 and no `voters_state` of `undecided`; the note `t6_unreferenced` is 0. Peak heap objects were 870 MiB, the peak live heap 481 MiB and peak Go-mapped memory 942 MiB. The file plus the peak is 1,288,876,032 bytes (1,229 MiB), within the 2 GiB cap (`peak_rss_limit` 1,855,344,640 bytes) by 858,607,616 bytes (819 MiB). Against 4I6b (26.4 s, peak RSS 930 MiB, peak heap objects 851 MiB), 25.3 s, 951 MiB and 870 MiB are the same order: the 10,000 `t18` Gets and the 1,000 polls do not move the run (design 12). One run per phase, so there is no spread. The profile run, perturbed by its forced collections and profile writes, took 26.2 s with a peak RSS of 994 MiB, peak heap objects of 923 MiB and a peak live heap of 488 MiB; it is not the timing row (ruling C5).

Attribution (the profile run; `go tool pprof -top -sample_index=inuse_space` on the last `heap-inuse.pb.gz`, taken after a forced collection at the 474 MiB in-use heap the profile shows, near the 488 MiB live peak). The ten largest in-use sites, by the memory they allocated that was still live: the key-index maps of `decode/sqlitedb` (`(*Table).Index`), 145 MiB, of which 136 MiB under the embedding lookups (the `t7` key index) and 8.5 MiB under the `t6` lookups; page images of `sqlitefile` (`readRawPage`), 49 MiB; cell-pointer arrays (`sqlitefile.CellPointers`), 32 MiB, 25 MiB of it allocated under the `t18` Gets of the about text; the rows the `sqlitedb` Context holds once handed out (`(*Context).get`), 31 MiB flat and 93 MiB with what they own (64 MiB under `Match`, the `t6` and embedding rows, 29 MiB under `Get`, the `t18` rows); the media cache's resolved values (`iostelegram.lookupMedia`), 28 MiB; the media cache's map (`cache.put`), 23 MiB; then `bytes.Clone` (18 MiB, the cell bytes of held rows), `sqlitefile.(*Table).Resolve` (18 MiB), `sqlitefile.readValue` (17 MiB) and `sqlitefile.(*env).readRecordMode` (16 MiB), the last three the values of the row being scanned. The largest allocators over the whole run (`allocs.pb.gz`, `alloc_space`, 21.0 GiB in all) are the host's copy of each record (`artparse.copyValue`, 3.7 GiB), the cell-pointer arrays (3.3 GiB) and the message mapping (`iostelegram.mapMessage`, 14.7 GiB with what it calls).

Against the charges (live heap only, BC5; the charges of the caches from `charge_internal_test.go`, whose entries match the scale run's within a few bytes). The cache rows and the named-key row are attribution estimates (the sampled live heap attributed to a structure by type), not measured per-structure byte counts; the unit tests measure the live heap before and after building one structure, at one size each:

| Structure | Entries | Live heap (profile) | Charge | Live / charge |
|---|---|---|---|---|
| `t7` key index (`decode/sqlitedb`, 96 bytes an entry) | 1,000,000 | 145 MiB | 92 MiB | 1.59 (undercount) |
| `t6` key index (`decode/sqlitedb`, 96 bytes an entry) | 100,000 | 9.5 MiB | 9.2 MiB | 1.04 |
| media cache (`resolved`, 1,554 bytes a Direct entry) | 100,000 | about 73 MiB (map 23, values 28, details and attachments 20, Reference keys 3) | about 142 MiB (90,000 Direct entries at 1,554 bytes, 10,000 Reference entries at about 860) | about 0.5 (unit test 0.52) |
| embedding cache (`embedding`, 1,545 bytes an entry) | 10,000 | about 13 MiB | about 15 MiB | about 0.9 (unit test 0.58) |
| named-key set (64 bytes a key) | 100,000 | 3.6 MiB | 6.1 MiB | 0.59 (unit test at 1,000,000 keys 1.12) |

The `t7` key index is the one undercount: about 152 bytes of live heap per entry against a charge of 96 (`indexEntryCost` 64 plus 32 for the key). It is in `decode/sqlitedb`, which this plan does not change (PL3); it is recorded for the sub-project 3 backlog (`docs/limitations/parsers.md`, item 16 of the Telegram iOS parser). The rows the `sqlitedb` Context holds (93 MiB) are not one of the four candidates of design 6.8; they are attributed by allocation site only, and whether the `t18` cell-pointer arrays are held by those rows or by a page cache of `sqlitefile` was not established. The 4I6b gap to the streamed Android Telegram runs (live heap more than ten times larger) is so attributed: about 145 MiB of it is the `t7` key index the References need, about 93 MiB the held rows and about 75 MiB the media cache; the live heap (481 MiB) is about half of the heap objects figure (870 MiB) 4I6b reported, the rest being garbage the collector had not yet taken under the twice-the-budget memory limit.

## Telegram iOS text-index residue at 100,000 indexed messages (plan 4I6d)

Plan 4I6d (design 6.10, 12, ruling Q13) asked for one measurement of the typed recovery of `ios.telegram` 1.3.0 on a store whose full-text index `ft41` holds 100,000 secret-chat messages, at MemBudget 1 GiB, the residue run timed apart and its peak live heap set beside its peak charge. The phases `tgios-fts-gen` and `tgios-fts-recover` of `TestScaleParse` (one phase per process, `internal/artparse/scale_tgios_fts_test.go`) write and recover it. The store is written by the engine: one transaction per message (its `t7`, `t4` and `ft41` rows), and 500 messages later, in a transaction of its own, the removal of every tenth message and the edit of every twentieth, each statement under the `secure_delete` setting the app gives it. Two departures from the app: the journal and the syncs are off for the build, and the `ft41` row to remove is named by its rowid, where the app names it by `itemId` (a scan of the whole table that writes the same index entries).

Machine: AMD Ryzen 7 260, 15.3 GiB RAM, SSD, Windows 11 Pro (not the machine of the sections above), go1.26.8, `CGO_ENABLED=0`, `GOMAXPROCS=2`, `-p=2`, at below-normal priority, `MINUTIAE_SCALE_MACHINE=dev-workstation`, run on 2026-12-19 at commit 5762d86d (the parser code measured; this section's commit adds only the phases, which were in the working tree of the run, and these notes), with `TMP`, `TEMP` and `TMPDIR` under `MINUTIAE_SCALE_DIR` and `GOTMPDIR` outside it. Host load, read once before the recovery runs: 39% CPU from other programs, 1.9 GiB of RAM free; the times are therefore upper values. The generator ran once, the recovery three times on the same store.

| Phase | MemBudget | Input bytes | Rows | Records | Seconds | Residue run | Peak RSS | Outcome |
|---|---|---|---|---|---|---|---|---|
| `tgios-fts-gen` | | 38,756,352 | 100,000 messages written, 10,000 removed, 5,000 edited, 90,000 `t7` rows left | | 21.1 | | | generated |
| `tgios-fts-recover`, run 1 | 1 GiB | 38,756,352 | 90,000 | 405 | 0.51 | 345 ms | 147,873,792 B | complete |
| `tgios-fts-recover`, run 2 | 1 GiB | 38,756,352 | 90,000 | 405 | 0.62 | 437 ms | 147,488,768 B | complete |
| `tgios-fts-recover`, run 3 | 1 GiB | 38,756,352 | 90,000 | 405 | 0.59 | 420 ms | 147,353,600 B | complete |

The yield is the figure to keep: of the 15,000 versions the store superseded, the live segments still hold 405 (2.7%), all with no gap seen; the engine's automatic merges dropped the others. The index has 18 segments on 7 levels, no version of markers only and no unreferenced `ft41_data` row. Each of the 405 records agrees with the generator: its message was removed or edited, its item state follows from which, and its words are the first words of the text that was written. No row or version was unmapped and no state is `undecided` or `budget`; the job's one warning is the reader's `schema-sql-unparsed` for the virtual table `ft41`, which every store with a text index gives. How many versions a real store keeps depends on how it was written; this store is one even mix.

Memory of the residue run (sampled every 5 ms; live heap is `/gc/heap/live:bytes`, what the last finished collection kept, so a peak between two collections is not seen and the true peak may be higher; the budget's charge is its `Used`, 0 before each run):

| Run | Peak charge | Live heap before the run | Peak live heap | Growth / charge |
|---|---|---|---|---|
| 1 | 25,419,660 B | 43,145,824 B | 66,761,152 B | 0.93 |
| 2 | 25,422,466 B | 43,172,912 B | 70,078,712 B | 1.06 |
| 3 | 25,505,801 B | 43,105,984 B | 69,455,744 B | 1.03 |

The live heap before the run is mostly the input: 37 MiB held in memory, which `MemInputMax` bounds and the budget does not charge. The observed growth is 0.93 to 1.06 times the charge, which also covers the run's view of the live rows. It is an observation, not a bound: the evidence for the decoder's `EntryOverhead`, left unchanged, is `TestFTS5ChargeCoversLiveHeap`, which holds the decoder to 1.25 times its charge.

## A report of 100,000 records (plan 7A)

Plan 7A asked for one measurement of `report create` (`internal/report.Create`) on a whole case: its time, its size on disk and whether memory grows with the number of records. `TestScaleReport` (`internal/report/scale_test.go`) writes a case of 100,000 generated records of about 1 KiB over 8 artifacts, then one report of all of them, HTML pages and CSV tables, without `--verify`.

Machine: AMD Ryzen 7 260, 15.3 GiB RAM, SSD, Windows 11 Pro, go1.26.8, `CGO_ENABLED=0`, `GOMAXPROCS=2`, run on 2026-12-20 at commit 6955ea77, with `TMP`, `TEMP` and `TMPDIR` under `MINUTIAE_SCALE_DIR`. The three runs followed each other, each in its own process with its own case, as the only heavy work on the machine; the processor load read just before the first one, after the test was built, was 27%, after the last one 1%.

| Run | Records | Seconds | Records/s | Files | Bytes written | Live heap before | Peak live heap |
|---|---|---|---|---|---|---|---|
| 1 | 100,000 | 27.4 | 3,645 | 121 | 394,113,032 | 833,536 B | 3,174,576 B |
| 2 | 100,000 | 27.8 | 3,594 | 121 | 394,113,036 | 829,920 B | 3,028,416 B |
| 3 | 100,000 | 27.4 | 3,651 | 121 | 394,113,034 | 831,184 B | 2,995,600 B |

The report is about 3.9 KB a record, because each record is written twice (page and table) with its whole stored payload and source. The live heap is `/gc/heap/live:bytes`, what the last finished collection kept, sampled every 20 ms, so a peak between two collections is not seen; the peak of about 3 MiB for 376 MiB written shows that records are streamed and not held. Not measured: the peak resident memory, other numbers of records, right-to-left text (which is split into parts), and a run with `--verify`. The page code was changed after this commit in how it cuts such text and the strings of the stored data; it was not measured again.

## PDF files of a report (plan 7B)

Plan 7B asked whether one page of 1,000 records can be printed by the browser in under 60 s and 2 GiB, and otherwise for PDF files smaller than the HTML pages. `TestScaleReport` with `MINUTIAE_SCALE_PDF=1` prints the report of 100,000 records of about 1 KiB (as in plan 7A), and `TestScaleReportLargeRecords` one page of 1,000 records of 4, 16 and 64 KiB of stored data each. Both log each printed file; the memory of the browser was read once a second by a script beside the test: the private bytes of every process below the test process, summed ("tree") and the largest one. A part that lives less than a second can be missed, so the memory figures are a floor.

Machine: AMD Ryzen 7 260, 15.3 GiB RAM, SSD, Windows 11 Pro, Chrome 159.0.8154.110, go1.26.8, `CGO_ENABLED=0`, `GOMAXPROCS=2`, below-normal priority, run on 2026-12-20, with `TMP`, `TEMP` and `TMPDIR` under `MINUTIAE_SCALE_DIR`. No other run of this project was going, but the examiner's own programs (an editor and a browser) were: the processor load read just before was 76% for the first run and 58% for the second, so the times are high rather than low.

First, one PDF of each HTML page (commit bb901661):

| Run | Printed files | Seconds a file (median, largest) | Browser memory (tree, one process) | Whole report |
|---|---|---|---|---|
| 100,000 records of 1 KiB, pages of 1,000 (2.8 MB of HTML) | 120 | 9.8, 45.4 | 4.0 GiB, 3.8 GiB | 19 min 23 s |
| 1,000 records of 4 KiB | 1 | 21.4 | | |
| 1,000 records of 16 KiB | 1 | 50.6 | | |
| 1,000 records of 64 KiB (67 MB of HTML) | 1 | 180.5 | 8.8 GiB, 8.7 GiB | |

A page of ordinary records already needed twice the 2 GiB, and memory grows with the entries a browser lays out at once. So a page is printed in parts (commit 20e51f8f): at most 250 entries and 512 KiB of them, or one larger entry alone, each part with the head and the foot of the page.

| Run | Printed files | Seconds a file (median, largest) | Browser memory (tree, one process) | Whole report |
|---|---|---|---|---|
| 100,000 records of 1 KiB | 580 | 2.0, 5.1 | 1.11 GiB, 0.51 GiB | 23 min 53 s |
| 1,000 records of 4 KiB | 14 | 2.4, 2.8 | | 30.0 s |
| 1,000 records of 16 KiB | 38 | 1.0, 2.3 | | 42.1 s |
| 1,000 records of 64 KiB | 146 | 0.9, 1.2 | 0.30 GiB, 0.10 GiB (all three) | 2 min 15 s |

The report of 100,000 records takes 4.5 minutes longer, for 460 more starts of the browser; the printed files of each run come to 1.72 to 1.73 GB of PDF for 361 to 363 MB of HTML. The live heap of the report stays under 8 MiB in both: the pages are read one at a time. Not measured: a single record near the 16 MiB limit of a stored payload, other browsers, Linux and macOS, and a run with `--verify`.

## The timeline of a report (plan 6A)

Plan 6A adds a timeline to every report: each time of each record (its main time and its named times) as an entry of `timeline/` pages and of `csv/timeline.csv`, with the times of unknown zone apart. It asked what this costs on the report of plan 7A. `TestScaleReport` (as in plan 7A: 100,000 generated records of about 1 KiB over 8 artifacts, HTML pages and CSV tables, no `--verify`, no `--pdf`) now also checks that both timeline tables hold every stored event.

Machine: AMD Ryzen 7 260, 15.3 GiB RAM, SSD, Windows 11 Pro, go1.26.8, `CGO_ENABLED=0`, `GOMAXPROCS=2`, below-normal priority, run on 2026-12-21, with `TMP`, `TEMP` and `TMPDIR` under `MINUTIAE_SCALE_DIR`. Each run was its own process with its own case, one after the other, as the only work of this project on the machine; the examiner's own programs were open, and the processor load read before each run is given. "Before" is commit 63625392 (no timeline); "after" is commit 1d498aea; "after, leaner" is the commit that keeps one copy of each page name and state text in the index the timeline links through; "streamed" is the commit that writes the timeline through `Reader.EachEvent`, one walk in which each stream is read once in chunks of 256, where before every page re-read up to 1,001 rows of every stream. Runs 7 and 8 ran in one process, one after the other. Run 8 is `TestScaleReportNamedTimes`: the same case with 8 named times on each timed record, so the timeline merges 9 streams; it asserts a live heap of at most 64 MiB.

| Run | Build | Load before | Seconds | Files | Bytes written | Peak live heap |
|---|---|---|---|---|---|---|
| 1 | before | 19% | 22.2 | 121 | 418,011,322 | 3,884,408 B |
| 2 | after | 34% | 27.3 | 219 | 468,098,052 | 21,254,192 B |
| 3 | before | 23% | 28.6 | 121 | 418,011,314 | 3,826,152 B |
| 4 | after | 17% | 33.3 | 219 | 468,098,050 | 21,377,488 B |
| 5 | after, leaner | (not read) | 27.4 | 219 | 468,098,040 | 15,187,200 B |
| 6 | after, leaner | 22% | 30.9 | 219 | 468,098,048 | 16,865,880 B |
| 7 | streamed | (not read) | 31.0 | 219 | 468,098,032 | 11,587,512 B |
| 8 | streamed, 8 named times | (not read) | 70.6 | 979 | 908,107,460 | 17,680,680 B |

The generated case has 95,036 timed events (no named times, none of unknown zone). The timeline adds 98 files (96 pages of 1,000 entries and two tables), 50 MB (12%) and about 5 seconds (about 20%) to the report. The live heap grows by the index of every record the report shows (its id, page and state, about 40 bytes a record and the growth of the slice that holds it), about 12 MiB for 100,000 records; before the page names and states were shared it was 17 MiB. With 8 named times per record (855,324 events, 9 streams) the report took 70.6 seconds and 979 files, and its live heap stayed at 17.7 MB: the walk holds a chunk per stream, so memory does not grow with the number of events or kinds, only with the index of records. Streaming also lowered the plain case from 15 to 17 MiB to 11.6 MB. Not measured: times of unknown zone, a run with `--pdf`, and more records (the index grows with them).

## The communication summary of a report (plan 6B)

Plan 6B adds a communication summary to every report: the addresses of its messages and calls, with their counts and contact names, and the links between addresses that share a conversation, as `comms/` pages and `csv/comms-addresses.csv` and `csv/comms-links.csv`. It asked what this costs on the report of plan 6A. `TestScaleReport` and `TestScaleReportNamedTimes` (as in plan 6A) now also log the number of addresses and links. The generated records have no parties (their participants are unknown), so the summary finds no address: these runs measure the walk over every message and call of the case and the decoding of each, not the work done per address.

Machine and settings as in plan 6A, run on 2026-12-21. "Before" is commit 3fcbeca4 (no summary); "after" is the commit that adds the summary to the report. Runs 1 to 4 were each their own process, one after the other, alternating; runs 5 and 6 ran in one process, one after the other, while the examiner's own programs kept the processor at about 94% (read between the runs), so their times are not comparable with runs 1 to 4.

| Run | Build | Load before | Seconds | Files | Bytes written | Peak live heap |
|---|---|---|---|---|---|---|
| 1 | before | 30% | 50.1 | 219 | 468,098,044 | 8,502,456 B |
| 2 | after | 49% | 40.8 | 221 | 468,099,632 | 11,687,680 B |
| 3 | before | 48% | 28.0 | 219 | 468,098,026 | 8,517,592 B |
| 4 | after | 38% | 40.4 | 221 | 468,099,634 | 11,582,768 B |
| 5 | after | (busy) | 59.1 | 221 | 468,099,620 | 11,810,904 B |
| 6 | after, 8 named times | (busy) | 197.3 | 981 | 908,109,072 | 18,427,904 B |

The summary adds two files (the two tables; with no address it writes no page) and about 12 seconds to the plain report (runs 3 and 4; run 1 shows how much a busy machine moves a single run). The live heap grows by about 3 MB, most likely the chunk of whole records, payloads included, that the walk holds (not profiled). With 8 named times the heap stayed at 18.4 MB, under the 64 MiB the test asserts. Not measured: a case whose messages and calls have parties (the work per address and per conversation, bounded by the limits in `docs/limitations/records.md`), and a run with `--pdf`.

## Batches of small files (plan 4K2)

One ingest reads the whole manifest and the audit log, so a job per file costs more with every file the case holds. Measured on 2026-12-25 on the machine above (go1.26.8, `GOMAXPROCS=2`) with a parser that writes one record per file of a few bytes; the times are of `Host.Run` alone:

| Files | Files per job | Jobs | Seconds | Per file |
|---|---|---|---|---|
| 150 | 1 | 150 | 6.4 | 43 ms |
| 300 | 1 | 300 | 17.6 | 59 ms |
| 1,000 | 200 | 5 | 1.6 | 1.6 ms |
| 2,000 | 200 | 10 | 3.5 | 1.8 ms |

Reading and hashing the files themselves comes on top: every file is read in full before and after its job.
