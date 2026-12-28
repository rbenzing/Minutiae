# ADR-0012: The window of a case may ask a language model, and only then takes a form

- **Status:** Accepted
- **Date:** 2026-12-28
- **Deciders:** the coordinating session of plan 12B, under the project owner's standing delegation
- **Supersedes:** none; it narrows "the window only reads the case" of [ADR-0006](0006-the-window-of-a-case-is-an-installed-browser.md)
- **Superseded by:** none

## Context

An examiner who looks through a case in the window wants to ask it in plain words there ([ADR-0011](0011-a-local-model-server-answers-questions.md)).
The window holds the case, so `minutiae ask` cannot run beside it. A question is audited and its transcript kept, so asking
adds to the case, and until now the window could not: every request but a read was refused.

## Decision

The window asks only when the command line names a model and its server, with the flags and checks of `ask`. Then two addresses
take a form, for a question and for its stop. A form counts only with a random token of this window, besides the cookie, the
exact address and the origin that every request needs. The answer is made in the background and the page loads itself again
until it is there; it has no script for this. What the page shows was stored and audited before. The rules are in the
[invariants of the window](../invariants/gui.md).

## Consequences

- **Good:** the same searches, checks, audit entries and transcripts as `minutiae ask`, through the same code; a citation is a link.
- **Good:** a window opened without a model still cannot add anything to a case.
- **Bad:** "the window only reads" now has an exception that has to be explained.
- **Bad:** the words of an answer do not appear one by one, and a model cannot be added to a window that is open.
- **Neutral:** the token stands in place of a check of the `Origin` header, which is empty of meaning under the referrer policy of the pages.

## Revisit if

Examiners need a conversation in which one question builds on another, or want to begin without a command line.

## Alternatives considered

- **A script that shows the words as they come.** It feels faster, but shows citations and numbers before they are checked, and
  needs a second script in pages that hold text of the case.
- **Choosing a model in the window.** It would let a page name programs that are started.
- **Starting `minutiae ask` from the window.** The case is held by the window.
