# Limitations: the window of a case

What the current build does not do, does approximately, or has validated only on builder data, for `internal/gui` and the `gui` command. Part of the [known limitations](../limitations.md), which say how to add or close an item.

- The window shows records, the timeline and artifacts as text (plan 9A). It shows no picture, video, conversation view or bytes of a file, draws no graph and no map, and does not acquire, parse, verify, export or take notes: those are commands, or later plans of sub-project 9.
- It needs a Chrome, Edge or Chromium browser on the computer. A policy that manages the computer outranks what the browser is told: it can set a proxy, install an extension that reads the pages, or forbid private windows.
- When Minutiae itself is ended by force or the computer stops, the profile of the browser (`minutiae-window-*` in the folder for temporary files) can stay. Pages are never stored in it (`no-store`, private window), but what the browser writes there by itself was not examined.
- The key that opens the session is an argument of the browser, which other programs of the same user can read. It works once: if another program used it first, the window itself is refused, which is seen. A program that runs as the same user can read the files of the case anyway.
- While the window is open the case is held: no other command can use it.
- A list counts up to 10,000 and then says "more than". A list has no link to the page before: the browser's Back goes there. A text search ends after 30 seconds; a list without a text has no limit and can take long in a very large case. Search by relevance, by reading the stored text (`--scan`), in one column, by parser, by confidence or by path prefix are in `records search` and `records list` only.
- The first page reads every record once. On the reference case of 10,000,000 records the same numbers take `records stats` 42.8 s ([performance](../performance.md)); the window was measured with 100,000 records, where every page took under 0.1 s.
- How the pages look was checked by eye in one browser on Windows; on Linux and macOS the window was not tried. A browser on macOS normally keeps running after its last window is closed: there the command, and its hold on the case, can last until the browser is quit or Ctrl-C.
