# ADR-0007: One fixed script lets the browser draw HEIC pictures

- **Status:** Accepted
- **Date:** 2026-12-27
- **Deciders:** the coordinating session of plan 9B, under the project owner's standing delegation
- **Supersedes:** none; it changes one rule of [ADR-0006](0006-the-window-of-a-case-is-an-installed-browser.md), "the pages hold no script"
- **Superseded by:** none

## Context

The project owner requires that the window shows the photos of a case. iPhones store most photos as HEIC, which Chrome and
Edge 159 do not show as a picture. The data inside are HEVC pictures, which the same browsers can decode where the computer
has an HEVC decoder, through an interface that only a script can use (WebCodecs).

## Decision

A page that shows a picture, a video or a sound also holds one script, a fixed file of this program. It draws the HEIC
pictures, and puts the reason in the place of a file that the browser fails to show: without it that is an empty player. The policy of every answer names it by
its SHA-256, so no other script runs. It is given numbers, words of a fixed set and the coded data, never text of the case,
and can ask only this program. This program reads the structure of the file (`photometa.ReadPicture`) and decodes nothing.

## Consequences

- **Good:** no decoder to write, license or keep safe; the same code on every system; the original is what is decoded.
- **Bad:** a computer without an HEVC decoder shows the reason instead of the picture. The rule "no script" is now "one
  script", which every change of the pages has to keep.
- **Neutral:** what is drawn is labelled as drawn from the original, and is stored nowhere.

## Revisit if

- The browsers show HEIC by themselves.
- Examiners work on computers without an HEVC decoder.

## Alternatives considered

- **A decoder in this program:** none in pure Go was known to us as mature, and it would read hostile data in our process.
- **The decoder of the operating system:** a different way on each system, and none on many.
- **Only the preview pictures of the phone:** smaller than the photo, not always extracted, and not the original.
