# ADR-0010: The program is under the GNU Affero General Public License, version 3 or later

- **Status:** Accepted
- **Date:** 2026-12-28
- **Deciders:** the project owner
- **Supersedes:** none
- **Superseded by:** none

## Context

The source has been public without a license, so nobody had permission to use, change or share it. The project owner wants a
license that protects the project and keeps it open source: who passes on a changed version has to pass on its source too. The
window of a case is a set of pages from a local server, and the same program could be changed and offered over a network
without a copy of it ever being passed on.

## Decision

Minutiae is under the GNU Affero General Public License, version 3 or any later version (`AGPL-3.0-or-later`). The text is in
[LICENSE](../../LICENSE). Contributions are taken under the same license.

## Consequences

- **Good:** everyone may use, study, change and share the program, also for money. Who passes on a changed version, or lets
  others use one over a network, has to offer them its source under the same license.
- **Good:** what the program finds is not covered: a case, a report or an export belongs to whom it belonged before.
- **Bad:** some organizations do not allow software under this license, and its code cannot go into closed products.
- **Bad:** a copy given out under it stays under it. A later change of license holds only for what comes after, and needs the
  consent of everyone who holds a part of the copyright.
- **Neutral:** a dependency has to be compatible with it. Those of today are under MIT, BSD, ISC-like and Apache 2.0 licenses,
  which are; the notices they ask for have to go with a release.

## Revisit if

The owner wants to offer the program under a second license as well, or a needed dependency is not compatible.

## Alternatives considered

- **GPL, version 3:** the same protection for copies, none for a changed version offered over a network.
- **MIT, BSD or Apache 2.0:** anyone could close a changed version.
- **MPL 2.0:** protects single files, and a closed product could be built around them.
- **A license that forbids selling or some uses:** it would not be open source.
