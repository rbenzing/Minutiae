package iossignal

import (
	"slices"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	tblAttachment = "Attachment"
	tblReference  = "MessageAttachmentReference"
	tblOldFile    = "model_TSAttachment"
	tblLongText   = "BackupOversizeTextCache"
)

// The owner of a file (ownerType): which part of a message it belongs to.
const (
	ownerBody    = 0
	ownerText    = 1
	ownerPreview = 2
	ownerQuote   = 3
	ownerSticker = 4
	ownerContact = 5
)

func partOf(owner int64) string {
	switch owner {
	case ownerText:
		return "long_text"
	case ownerPreview:
		return "link_preview"
	case ownerSticker:
		return "sticker"
	case ownerContact:
		return "shared_contact"
	}
	return "unknown"
}

type file struct {
	order int64
	att   message.Attachment
	raw   map[string]any
}

// readAttachments describes the files of a message in display order (R8). The app keeps them encrypted; their keys are in
// the database and never read, and no file is linked. A thumbnail of a quoted message is only counted. media is true when
// at least one file is one the sender attached.
func (r *messageRow) readAttachments(msg *message.Message) (media bool, err error) {
	files, media, err := r.references()
	if err != nil {
		return false, err
	}
	old, err := r.oldFiles()
	if err != nil {
		return false, err
	}
	slices.SortStableFunc(files, func(a, b file) int { return rowcell.Compare(a.order, b.order) })
	media = media || len(old) > 0
	files = append(files, old...)
	var list []any
	size := 0
	for i, f := range files {
		if size += len(f.att.Mime) + len(f.att.Name) + len(f.att.SourceRef) + rowcell.TextLen(f.raw); size > rowcell.MaxListText {
			r.Raw["attachments_unlisted"] = int64(len(files) - i)
			break
		}
		msg.Attachments = append(msg.Attachments, f.att)
		list = append(list, f.raw)
	}
	if len(list) > 0 {
		r.Raw["attachments"] = list
	}
	return media, nil
}

func (r *messageRow) references() (files []file, media bool, err error) {
	if !r.hasID {
		return nil, false, nil
	}
	rows, st, err := rowcell.MatchInt(r.m, tblReference, "ownerRowId", r.id)
	if err != nil {
		return nil, false, err
	}
	if st == rowcell.Undecided {
		rowcell.UndecidedJoin(r.Raw, tblReference)
	}
	if len(rows) > rowcell.MaxList {
		r.Raw["attachments_total"] = int64(len(rows))
		rows = rows[:rowcell.MaxList]
	}
	var quoted int64
	cols := rowrun.Resolve(r.m, tblReference, "ownerType", "attachmentRowId", "orderInMessage", "sourceFilename", "mimeType", "sourceUnencryptedByteCount",
		"renderingFlag", "sourceMediaWidthPixels", "sourceMediaHeightPixels", "caption", "stickerId", "isViewOnce")
	for _, row := range rows {
		c := rowcell.Cells{Row: row, Cols: cols, Raw: r.Raw, Unknown: r.Unknown, Prefix: tblReference + "."}
		owner, ok := c.Int("ownerType")
		if ok && owner == ownerQuote {
			quoted++
			continue
		}
		f := file{raw: map[string]any{}}
		f.order, _ = c.Int("orderInMessage")
		if !ok || owner != ownerBody {
			f.raw["part_of"] = "unknown"
			if ok {
				if f.raw["part_of"] = partOf(owner); f.raw["part_of"] == "unknown" {
					f.raw["owner_type"] = owner
				}
			}
		}
		media = media || ok && (owner == ownerBody || owner == ownerSticker)
		if err := r.readFile(c, &f, ok && owner == ownerText); err != nil {
			return nil, false, err
		}
		files = append(files, f)
	}
	if quoted > 0 {
		r.Raw["quoted_attachments"] = quoted
	}
	return files, media, nil
}

// readFile joins the row of the file to its reference. The name, the type and the sizes of the reference are what the
// sender claims; the ones of the file were measured when it was loaded.
func (r *messageRow) readFile(c rowcell.Cells, f *file, longText bool) error {
	id, hasID := c.Int("attachmentRowId")
	a := rowcell.Cells{Cols: rowrun.Resolve(r.m, tblAttachment, "mimeType", "localRelativeFilePath", "unencryptedByteCount", "contentType", "cachedMediaWidthPixels", "cachedMediaHeightPixels"), Raw: r.Raw, Unknown: r.Unknown, Prefix: tblAttachment + "."}
	state := stateUnreadableID
	if hasID {
		f.raw["id"] = id
		row, st, err := rowcell.GetRow(r.m, tblAttachment, id)
		if err != nil {
			return err
		}
		a.Row, state = row, "no-attachment-row"
		if st == rowcell.Undecided {
			rowcell.UndecidedJoin(r.Raw, tblAttachment)
			state = stateUndecided
		}
	}
	f.att = message.Attachment{Name: c.Text("sourceFilename"), Mime: c.Text("mimeType")}
	size, known := int64(0), false
	pixels := map[string]int64{}
	if a.Row != nil {
		if f.att.Mime == "" {
			f.att.Mime = a.Text("mimeType")
		}
		f.att.SourceRef = a.Text("localRelativeFilePath")
		size, known = a.Int("unencryptedByteCount")
		if v, ok := a.Int("contentType"); ok {
			rowcell.PutText(f.raw, "content", labelAt([]string{"invalid", "file", "image", "video", "animated_image", "audio"}, v))
		}
		pixels["width"], _ = a.Int("cachedMediaWidthPixels")
		pixels["height"], _ = a.Int("cachedMediaHeightPixels")
		state = "not-stored"
		if f.att.SourceRef != "" {
			state = "encrypted"
		}
	}
	f.raw["file"] = state
	if !known {
		size, known = c.Int("sourceUnencryptedByteCount")
	}
	if known && size >= 0 {
		f.att.Size = &size
	}
	if v, ok := c.Int("renderingFlag"); ok {
		rowcell.PutText(f.raw, "shown_as", labelAt([]string{"", "voice_message", "borderless", "loop"}, v))
	}
	for key, col := range map[string]string{"width": "sourceMediaWidthPixels", "height": "sourceMediaHeightPixels"} {
		if pixels[key] == 0 {
			pixels[key], _ = c.Int(col)
		}
		if pixels[key] != 0 {
			f.raw[key] = pixels[key]
		}
	}
	rowcell.PutText(f.raw, "caption", c.Text("caption"))
	for key, col := range map[string]string{"sticker_id": "stickerId", "view_once": "isViewOnce"} {
		if v, ok := c.Int(col); ok && v != 0 {
			f.raw[key] = v
		}
	}
	if !longText {
		return nil
	}
	r.Raw["body_state"] = "the full text is in an attachment"
	if !hasID {
		return nil
	}
	// A forwarded text can belong to several messages, but a small file must not repeat a large one without end.
	k := joinKey{tblReference, "attachmentRowId", rowText(id)}
	_, st, err := r.e.few(r.m, k, func() ([]parse.Row, rowcell.JoinState, error) { return rowcell.MatchInt(r.m, k.Table, k.Col, id) })
	if err != nil {
		return err
	}
	if st == rowcell.Undecided {
		r.Raw["full_text_state"] = stateUndecided
		if r.e.many[k] {
			r.Raw["full_text_state"] = "in-too-many-messages"
		}
		return nil
	}
	rows, st, err := rowcell.MatchInt(r.m, tblLongText, "attachmentRowId", id)
	if err != nil {
		return err
	}
	if st == rowcell.Undecided {
		rowcell.UndecidedJoin(r.Raw, tblLongText)
	}
	if len(rows) > 0 {
		l := rowcell.Cells{Row: rows[0], Cols: rowrun.Resolve(r.m, tblLongText, "text"), Raw: r.Raw, Unknown: r.Unknown, Prefix: tblLongText + "."}
		if v := l.TextAs("text", "full_text"); v != "" {
			r.Raw["full_text"], r.Raw["full_text_source"] = v, tblLongText
		}
	}
	return nil
}

// oldFiles describes the files of a message that the app has not moved to its present tables (P9).
func (r *messageRow) oldFiles() (files []file, err error) {
	b := r.Blob("deprecated_attachmentIds")
	if len(b) == 0 {
		b = r.Blob("attachmentIds")
	}
	if len(b) == 0 {
		return nil, nil
	}
	ids, total, state := readStrings(b, r.budget())
	rowcell.PutText(r.Raw, "legacy_attachments_state", state)
	if total > rowcell.MaxList {
		r.Raw["legacy_attachments_total"] = total
	}
	var missing int64
	for _, id := range ids {
		rows, st, err := r.e.fewText(r.m, tblOldFile, "uniqueId", []byte(id))
		if err != nil {
			return nil, err
		}
		if st == rowcell.Undecided {
			rowcell.UndecidedJoin(r.Raw, tblOldFile)
		}
		if len(rows) != 1 {
			missing++
			continue
		}
		c := rowcell.Cells{Row: rows[0], Cols: rowrun.Resolve(r.m, tblOldFile, "sourceFilename", "contentType", "localRelativeFilePath", "byteCount", "caption"), Raw: r.Raw, Unknown: r.Unknown, Prefix: tblOldFile + "."}
		f := file{raw: map[string]any{"file": "not-stored"}}
		rowcell.PutText(f.raw, "legacy_id", rowcell.CleanField(r.Raw, "attachments.legacy_id", []byte(id)))
		f.att = message.Attachment{Name: c.Text("sourceFilename"), Mime: c.Text("contentType"), SourceRef: c.Text("localRelativeFilePath")}
		if f.att.SourceRef != "" {
			f.raw["file"] = "unknown-form" // the source does not say whether these files are encrypted
		}
		if v, ok := c.Int("byteCount"); ok && v > 0 {
			f.att.Size = &v
		}
		rowcell.PutText(f.raw, "caption", c.Text("caption"))
		files = append(files, f)
	}
	if missing > 0 {
		r.Raw["legacy_attachments_missing"] = missing
	}
	return files, nil
}
