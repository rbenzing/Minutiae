# ADR-0005: An installed browser prints the PDF files of a report

- **Status:** Accepted
- **Date:** 2026-12-20
- **Deciders:** the coordinating session of plan 7B, under the project owner's standing delegation
- **Supersedes:** none
- **Superseded by:** none

## Context

Readers of a report ask for PDF files. Plan 7A writes HTML pages, and four reviews of them found texts in mixed
directions (Hebrew or Arabic with numbers, paths, names) that looked right and were not: a wrong order is a wrong phone
number or a wrong place. Whatever writes the PDF must show the same text in the same order, in every script, with the
fonts to do so. A report is a derived file: the case, the HTML pages and the CSV tables stay the record.

## Decision

We print the report's own HTML pages with a Chrome, Edge or Chromium browser that is installed on the computer, only when
`--pdf` asks for it. The browser is found in fixed places or named by the examiner, never through `PATH`; it runs with an
empty profile, told to use no extensions and a dead proxy; every PDF must name its HTML page by hash in its title; its path, version and program hash are printed and audited. The
rules are in the [reporting invariants](../invariants/reporting.md) and in [architecture.md](../architecture.md).

## Consequences

- **Good:** the PDF shows the text and markup whose order was measured for the HTML pages, with its own print style; no new library and no fonts to ship; a report
  without `--pdf` starts no other program.
- **Bad:** `--pdf` needs a browser on the computer. Two computers, or two runs, give PDF files that differ in bytes. A
  large program that we do not control reads the text of a device, though from a page without scripts; a policy that manages the computer can give it a
  network or an extension.
- **Neutral:** the hash is of the program file alone, not of the libraries beside it; the version says more.

## Revisit if

- A reader needs PDF files that are the same on every computer, or PDF/A.
- The browsers drop printing without a window.
- A mature pure-Go library shapes and orders mixed text in every script, and the fonts can be shipped.

## Alternatives considered

- **Write the PDF in Go:** a second layout engine, in which the order of mixed text would have to be proved again, on
  young libraries, with tens of megabytes of fonts for Chinese, Japanese and Korean alone.
- **No PDF, and a line that says how to print:** nothing would record which program made the file, and no hash list
  would cover it.
