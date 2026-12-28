# ADR-0009: The map carries the borders, highways and towns of the United States

- **Status:** Accepted
- **Date:** 2026-12-28
- **Deciders:** the project owner
- **Supersedes:** [ADR-0008](0008-the-map-has-no-street-map.md)
- **Superseded by:** none

## Context

With a coast line alone an examiner cannot tell from the map in which state or near which town a position lies. The project
owner wants an offline map of the United States, not for extreme zoom, so that the file stays small. The reasons of ADR-0008
against a map server stand: it would learn the places of a case.

## Decision

The program carries one file of 3.3 MB, made from public domain data of the United States Census Bureau of 2023: the borders of
states and counties, the primary and secondary roads with their numbers, and the names of towns. The program draws them as SVG,
with no script and no network, in views from 60 degrees down to 0.1 degree (about 11 km) high, with more detail the nearer the
view. Nearer there is no map behind the positions: the lines can be off by some hundred metres and would put a place on the
wrong side of a road. The rest of the world keeps the coast of Natural Earth.

## Consequences

- **Good:** a position is seen beside its town and highway, and still nothing leaves the computer. Nothing has to be installed.
- **Bad:** every release is 3.3 MB larger, also for who works elsewhere. There are no streets, and roads of after 2023 are missing
  until the file is made again.
- **Neutral:** the page names the source and says that the map is no evidence.

## Revisit if

Examiners need other countries, or streets: then map files beside the program, chosen by the examiner, are to be weighed.

## Alternatives considered

- **A folder of map files beside the program:** it can be missing or changed, and at this size gains nothing.
- **Ready-made tiles with streets:** gigabytes for the country, and a decoder or a script for their format.
- **The finer lines of Natural Earth, 1:10 million:** off by kilometres, and few highways.
