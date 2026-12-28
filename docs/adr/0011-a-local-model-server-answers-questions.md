# ADR-0011: A model server on this computer answers questions, and Minutiae does the counting

- **Status:** Accepted
- **Date:** 2026-12-28
- **Deciders:** the project owner
- **Supersedes:** none
- **Superseded by:** none

## Context

An examiner wants to ask a case in plain words. A language model can choose a search and word an answer, but it states wrong
things in the same tone as right ones: in a first trial it counted three received calls where there were two. The data of a
case must not leave the computer, and Minutiae is one program without cgo.

## Decision

`minutiae ask` starts a server program that the examiner installed (`llama-server` of llama.cpp) with a model file the
examiner names by its SHA-256. The server listens on 127.0.0.1, with a random key for each run, and ends with the command. The
model may only choose among four searches that read (`search_records`, `count_records`, `get_record`, `list_people`). Minutiae
runs them, counts, takes out citations of records the model was not shown, and marks numbers and dates whose origin it does
not know. The question and the whole exchange are kept in the case beside the artifacts, never among them.

## Consequences

- **Good:** every number under "Counted by Minutiae" is right whatever the model says, and every cited record exists.
- **Good:** text of the case can at worst mislead the words of an answer: no search writes, runs or sends anything.
- **Bad:** the examiner has to install two more things and check a hash.
- **Bad:** the server is a program of others. It is told to use no network; that it obeys cannot be proven from here.
- **Bad:** that a sentence follows from the record it cites is not checked. The output says so each time.
- **Neutral:** another server or model can take its place behind `internal/llm`.

## Revisit if

A model that runs in pure Go fast enough on an ordinary computer appears, or the measured answers
([limitations](../limitations/ask.md)) turn out to mislead more than they help.

## Alternatives considered

- **The model writes SQL.** It answers more questions, but a wrong query gives a wrong number that looks counted, and text in
  the case could shape the query.
- **The model runtime inside Minutiae, by cgo.** One file to install, but a build for each system and graphics card, and a
  crash of the runtime is a crash of Minutiae ([ADR-0001](0001-cgo-only-where-no-pure-go-route-exists.md)).
- **A model on a server of somebody else.** Better models, but the data of the case would leave the computer.
- **Bundling or downloading the model.** Easier to begin with, but gigabytes of files of others would go with the program, and
  it would use the network by itself.
