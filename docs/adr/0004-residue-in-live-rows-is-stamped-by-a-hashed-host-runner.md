# ADR-0004: Residue inside live rows is stamped as recovered by a hashed host runner in the typed pass

- **Status:** Accepted
- **Date:** 2026-12-07
- **Deciders:** the plan 4I6d coordinator, on the user's delegation (design Q1 and Q2, as amended by builder
  check 1)
- **Supersedes:** none
- **Superseded by:** none

## Context

Some superseded or deleted content survives inside rows that are still live. The first case is an FTS5 text index.
When an indexed row is removed or edited, the engine writes delete markers. The removed row's terms, columns and
positions stay in the segment leaf that held them until a merge drops them. That leaf is a live row of the
index's `%_data` table. For Telegram iOS secret chats, these words are the only copy of deleted and edited
messages. Plan 4I6d's design (§4.2) states the engine's write, delete and merge rules this rests on.

The words are recovered data, but no row of the database's history holds them. Sub-project 3's history (free pages,
freeblocks, WAL and journal images) never sees them, and neither does the typed recovery runner `recrun`, which maps
that history. Two rules constrain where they can go:

- **The host stamps recovery.** A live parse may set `Deleted` but never `Recovery` or `Confidence`. `Deleted`
  without `Recovery` means "the application's own structure says deleted" (parent spec C8). An FTS5 delete flag is
  the engine's, and an edit writes one too. So a live record cannot carry this residue honestly.
- **The recovery code is in the identity.** The code that turns a finding into recovery facts (method,
  confidence, locator, range) must be inside the parser's `.recover` identity hash
  ([invariants](../invariants/parsers.md), row "Parser identity is the hash of its syntax…"; parent spec §12.3).
  Otherwise a change to it would alter the records of an unchanged identity, and `sqlite recover` would keep
  honouring an older run as complete.

The design (§5) placed the residue run and its method table in `internal/artparse`, to keep every hash fixed. Builder
check 1 showed that this put the runner and its confidence outside every hash, against the identity rule.

## Decision

We give parsers a residue route in the typed recovery pass (Approach B, as ruled):

- **The parser.** A parser declares `parse.ResidueMapping`s (`parse.ResidueMapper`). Each mapping reads the live view
  and hands its findings to a `parse.ResidueSink`. A finding names a table, column, rowid and blob offset, and a
  relation.
- **The runner.** The hashed decode-class runner `internal/decode/sqlitedb/resrun` runs the mappings after `recrun`,
  in the same typed job. It resolves each finding's location in its own view, so the parser's word is never taken
  for a location. It also holds the residue method table (`fts5-segment-residue`, base 50).
- **The stamp.** The runner hands each finding to the existing stamp, `EmitRecovered`/`Unmapped`. There is no second
  emitter. The facts carry origin `live-structure`, and the host writes `via` `typed-residue` for them.
- **The identity.** `tools/parserhash` adds `resrun` to the `.recover` identity of residue-declaring parsers only.

The rules this produces are in [architecture.md](../architecture.md) (the `resrun` package and the `artparse` edge)
and in the [parser invariants](../invariants/parsers.md) (rows "No laundering of a recovered database…" and "Residue
inside live rows reaches a case only through the host's residue runner…").

## Consequences

- **Good:**
  - The words of deleted and edited messages enter the records database as recovered records: `Deleted`, a method,
    a confidence capped by the bundle, the locator and range of the live cell, and `payload.recovery`. They are
    never presented as live.
  - A change to the runner or its method table moves the `.recover` identity of every parser that uses it, and of
    no other parser.
- **Bad:**
  - The typed job runs two runners over two views of the same files. Both forward the library warnings of those
    files, so the host drops the residue runner's copy of a warning the typed runner already forwarded.
  - A finding the host cannot locate makes the whole job incomplete, and so does a budget refusal in a mapping. Then
    `sqlite recover` honours none of the parser's table claims for that job.
  - The parent spec gains a recovered class and two payload values (§12, C10).
- **Neutral:**
  - An unmapped residue finding is a counted warning and a note. It is not an unmapped claimed row: no generic run
    covers live rows, so its locator is not handed on.

## Two FTS5 readers

With plan 4I6d, Minutiae has two readers of the FTS5 segment format. This is a documented trade-off, not a copy (ruling P12):

- **`internal/evidence/fts5seg.go`.** A strict reader that proves Minutiae's own records index for `case verify`. It
  lives in the trust root, which imports only `internal/version` ([architecture.md](../architecture.md)), and it reads
  two-column tables that Minutiae wrote itself.
- **`internal/decode/fts5`.** The parser-side reader of hostile third-party stores. It reports superseded entries,
  and it must sit inside the parser hash.

**Why they stay separate.** Merging them would need one of two things. Either the trust root imports a decoder, a new
import edge into `internal/evidence`, or a shared leaf package that both may import. Either is an architecture
decision of its own, not a side effect of a parser plan. `decode/fts5` is written from the pinned format and cites
the engine source; no code is copied from `internal/evidence`.

**Conditions for merging.** Either a ruling that admits the trust-root import edge, or a shared leaf package that
both the trust root and the parsers may import, with the evidence reader's strictness kept. Until then each reader is
maintained against the same pinned format facts.

## Revisit if

- A second application stores residue inside live rows, or the generic FTS5 residue line of sub-project 3 is opened.
  A generic producer may then replace the per-parser route.
- The runner needs a method whose confidence cannot be fixed per method.
- A ruling admits a trust-root import edge, or a shared leaf package, for the FTS5 format (see "Two FTS5 readers").

## Alternatives considered

- **A. Live records from `Parse`:** rejected. Parent C8 reserves `Deleted` without `Recovery` for the application's
  own deletion structure, and an edit writes the delete flag too. The records would carry no recovery method and no
  capped confidence, so historical data would sit beside live records with only a payload word to tell them apart.
- **C. Generic FTS5 residue in sub-project 3:** the principled long-term home, but not taken now. It needs a residue
  producer beside the sqlite history, a generic record shape for token lists and a claim form for a virtual table,
  which is a plan of its own. It is recorded as a backlog line.
- **D. Counts only (one located warning per version):** rejected. The words of deleted secret-chat messages, the
  item's whole value, would stay out of the records database.
- **The runner and its method table unhashed in `internal/artparse`** (the design's first placement): rejected by
  builder check 1. A change to the runner or its confidence would alter records under an unchanged `.recover`
  identity, and `sqlite recover` would keep honouring the older run.
