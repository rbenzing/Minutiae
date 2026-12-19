# Limitations: reporting

What the current build does not do, does approximately, or has validated only on builder data, for `internal/report` and `report create`. Part of the [known limitations](../limitations.md), which say how to add or close an item.

- No PDF yet: it is plan 7B. The pages carry print styles, so a browser can print them; a browser that does not know the `::details-content` selector prints "All stored data" only where it was opened.
- Attachments, photos and other files are named with the artifact id and hash when the parser linked the file, never shown or copied into the report. Without a link the report says "no file linked": it does not say whether the file was missing, ambiguous or never looked for (some parsers say so in the stored data).
- A variation selector (an invisible character that picks the form of the one before it, common in emoji and Japanese names) and the empty Braille pattern are printed as they are, so two texts that look the same can still differ.
- What a parser cut or altered is found by the marks `<name>_truncated`, `<name>_cut`, `<name>_total_bytes`, `truncated_fields`, `text_flags` and `<name>_flags` with the flags of `common.CleanText`. A mark of another form is only in the stored data. So is a value the parser left out because it was too long (`<name>_state` is `too-long`, with the length and the SHA-256): the report does not name it.
- In right-to-left text, digit groups with a space between them are read as one phone number when they hold 7 to 15 digits together. Two other numbers next to each other with that many digits (`1000 2000`) are then shown left to right, and two phone numbers with only a space between them, written in groups, right to left group by group. A sign at the end of Latin text (`C++`) is placed by the browser. The stored data and the tables hold the text as it is.
- "Earliest" and "Latest" on the first page compare a local time of an unknown zone as if it were UTC.
- The report prints the hashes recorded at acquisition. Only `--verify` checks the files against them, and `--verify` takes no audit anchor: to check a case against an anchor, run `case verify` with it.
- `report create` selects by the filters of `records list`; a full-text query (`records search`) cannot select the records of a report.
- The audit list of a report ends with the entry that opens it. The entry that closes it, with the hash of `SHA256SUMS`, is only in the case: without the case, `SHA256SUMS` shows a later change of a file only when the list itself is known to be unchanged.
- The files hold the whole selected content in clear, with the examiner's name and the computer account name the audit log records. The folder is created for the current user only, where the system supports file modes.
- A spreadsheet can cut what it opens (many stop at 32,767 characters a cell and 1,048,576 rows) and can reinterpret dates and long numbers; the file on disk is whole.
- Pages, headings and explanations are in English only. Text of a device keeps its script, and its direction is chosen by the browser.
