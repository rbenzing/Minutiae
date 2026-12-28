# ADR-0008: The map of the window has a coast line and no street map

- **Status:** Superseded by ADR-0009
- **Date:** 2026-12-27
- **Deciders:** the maintainer, who delegated the decision
- **Supersedes:** none
- **Superseded by:** [ADR-0009](0009-the-map-carries-the-united-states.md)

## Context

Records hold positions, and an examiner wants to see where they lie. Maps in other programs come
as tiles from a server, asked for place by place: whoever runs the server learns which places a
case is about, and when. The window of a case reaches nothing but this program
([ADR-0006](0006-the-window-of-a-case-is-an-installed-browser.md)), and its one script is told no
text of the case ([ADR-0007](0007-one-fixed-script-draws-heic-pictures.md)). A street map of the
world to carry along takes tens of gigabytes.

## Decision

We draw the map in the program, as SVG inside the page, without a script and without a network. Its
background is the lines of latitude and longitude, a scale and the coast of Natural Earth at
1:110 million, a file of 20 KB in the public domain. The coast is not drawn in a view lower than
2 degrees, about 220 km, as it is off by many kilometres. The graph of addresses is drawn the same
way.

## Consequences

- **Good:** no place of a case leaves the computer. The same case gives the same drawing, and the
  drawing is text that a test can read.
- **Bad:** a street or a house is not recognized in the window: the examiner looks the coordinates
  up in a map of their choice. The view moves in steps, with a click for each.
- **Neutral:** the window offers no link to a map service, not even one to click.

## Revisit if

Examiners have maps of their own on the computer, in a format that can be read here without a new
dependency on a server.

## Alternatives considered

- **Tiles from a map service:** the service learns the places of the case.
- **A map library in the page:** it needs tiles all the same, and brings much foreign code into a
  page that shows evidence.
- **A finer coast, 1:10 million:** several megabytes, and still no street.
