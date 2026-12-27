# ADR-0006: The window of a case is an installed browser showing pages of this program

- **Status:** Accepted
- **Date:** 2026-12-27
- **Deciders:** the coordinating session of plan 9A, under the project owner's standing delegation
- **Supersedes:** none
- **Superseded by:** none

## Context

Examiners need to look through a case without a command per question (sub-project 9). A window must show text in every
script, in the order it is stored: the reviews of plan 7A showed how easily a phone number in Hebrew or Arabic text is
shown wrongly. The default release is one binary without cgo ([ADR-0001](0001-cgo-only-where-no-pure-go-route-exists.md)).
What is shown is evidence, so no other program and no web page may read it through the window.

## Decision

We serve the pages from the program itself, on `127.0.0.1` only, to one window of a Chrome, Edge or Chromium browser that
is installed on the computer and found as [ADR-0005](0005-an-installed-browser-prints-the-pdf-report.md) finds it. A key
that works once opens the session, a cookie keeps it, and every other request is refused. The pages hold no script. The
window only reads the case. The rules are in the [invariants of the window](../invariants/gui.md).

## Consequences

- **Good:** one binary, no cgo, no new library; a record looks the same as in a report, through the same code
  (`internal/present`); zoom, find in page, copying and several tabs come with the browser.
- **Bad:** it needs a browser on the computer. A large program that we do not control shows the case. Without a script a
  page cannot update itself, and a drawn graph or map (plan 9C) needs another way or a new decision.
- **Neutral:** the look differs a little between browsers.

## Revisit if

- Plan 9C cannot draw a usable graph or map without a script in the page.
- Examiners work on computers without such a browser.
- A mature pure-Go toolkit orders and shapes mixed text in every script.

## Alternatives considered

- **A native toolkit:** the mature ones need cgo on every system, and the order of mixed text would have to be proved again
  in a second layout of every record.
- **A bundled browser shell:** the same pages, with a very large dependency to update and a second build system.
- **The browser the examiner uses every day:** its extensions, history and synchronisation would see the evidence.
