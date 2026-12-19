# Limitations: reporting

What the current build does not do, does approximately, or has validated only on builder data, for `internal/report` and `report create`. Part of the [known limitations](../limitations.md), which say how to add or close an item.

- No PDF yet: it is plan 7B. The pages carry print styles, so a browser can print them; a browser that does not know the `::details-content` selector prints "All stored data" only where it was opened.
- Attachments, photos and other files are named with the artifact id and hash when the parser linked the file, never shown or copied into the report. Without a link the report says "no file linked": it does not say whether the file was missing, ambiguous or never looked for (some parsers say so in the stored data).
- A variation selector (an invisible character that picks the form of the one before it, common in emoji and Japanese names) and the empty Braille pattern are printed as they are, so two texts that look the same can still differ.
- What a parser cut or altered is found by the names the parsers of this build use (`*_truncated`, `*_total_bytes`, `truncated_fields`, `body_flags`, `text_flags`); a mark of another name is only in the stored data.
- "Earliest" and "Latest" on the first page compare a local time of an unknown zone as if it were UTC.
- The report prints the hashes recorded at acquisition. Only `--verify` checks the files against them, and `--verify` takes no audit anchor: to check a case against an anchor, run `case verify` with it.
- `report create` selects by the filters of `records list`; a full-text query (`records search`) cannot select the records of a report.
- The audit list of a report ends with the entry that opens it. The entry that closes it, with the hash of `SHA256SUMS`, is only in the case: without the case, `SHA256SUMS` shows a later change of a file only when the list itself is known to be unchanged.
- The files hold the whole selected content in clear, with the examiner's name and the computer account name the audit log records. The folder is created for the current user only, where the system supports file modes.
- A spreadsheet can cut what it opens (many stop at 32,767 characters a cell and 1,048,576 rows) and can reinterpret dates and long numbers; the file on disk is whole.
- Pages, headings and explanations are in English only. Text of a device keeps its script, and its direction is chosen by the browser.
