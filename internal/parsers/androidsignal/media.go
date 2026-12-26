package androidsignal

import (
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	tblAttachment = "attachment"
	mimeViewed    = "application/x-signal-view-once" // what the app leaves of a view-once file that was opened
	mimeLongText  = "text/x-signal-plain"            // a text too long for the column body
)

// filesIn lists the attachments a JSON value of the app names, as "rowId":<n> (the key is from memory). A quote inside a
// JSON text is escaped, so what a person wrote cannot name one.
func filesIn(json string) map[int64]bool {
	out := map[int64]bool{}
	for {
		_, rest, ok := strings.Cut(json, `"rowId":`)
		if !ok {
			return out
		}
		json = strings.TrimLeft(rest, " ")
		end := 0
		for end < len(json) && json[end] >= '0' && json[end] <= '9' {
			end++
		}
		if n, err := strconv.ParseInt(json[:end], 10, 64); err == nil {
			out[n] = true
		}
	}
}

func textOf(raw map[string]any, key string) string {
	s, _ := raw[key].(string)
	return s
}

func attachmentColumns() []string {
	return []string{
		"content_type", "file_name", "data_file", "data_size", "transfer_state", "quote", "voice_note", "borderless", "video_gif",
		"width", "height", "caption", "sticker_id", "sticker_emoji", "display_order",
	}
}

func transferLabel(v int64) string {
	labels := []string{"done", "started", "pending", "failed", "permanent_failure", "needs_restore", "restore_in_progress", "offloaded"}
	if v < 0 || v >= int64(len(labels)) {
		return ""
	}
	return labels[v]
}

// attachmentFacts say what the files of a message make of it.
type attachmentFacts struct {
	LongText bool // the text in the database is cut, the whole one is a file
	Media    bool // at least one file is one the sender attached
}

// readAttachments describes the files of a message in display order (R8). The app keeps them encrypted under a key that
// is not in the database, so no file is linked; the keys and the remote place of a file are never read. A thumbnail
// that belongs to a quote is only counted, and the picture of a link preview or of a shared contact says so.
func (r *messageRow) readAttachments(msg *message.Message) (got attachmentFacts, err error) {
	rows, err := r.related(tblAttachment, "attachments")
	if err != nil || len(rows) == 0 {
		return got, err
	}
	previews, contacts := filesIn(textOf(r.raw, "link_previews")), filesIn(textOf(r.raw, "shared_contacts"))
	type item struct {
		order, id int64
		att       message.Attachment
		raw       map[string]any
	}
	var items []item
	var quoted, unlisted int64
	size := 0
	cols := rowrun.Resolve(r.m, tblAttachment, attachmentColumns()...)
	for _, row := range rows {
		c := cells{row: row, cols: cols, raw: r.raw, unknown: r.unknown, prefix: tblAttachment + "."}
		if v, _ := c.int("quote"); v == 1 {
			quoted++
			continue
		}
		it := item{raw: map[string]any{}}
		it.id, _ = row.Rowid()
		it.raw["id"] = it.id
		it.order, _ = c.int("display_order")
		it.att = message.Attachment{Mime: c.text("content_type"), Name: c.text("file_name"), SourceRef: c.text("data_file")}
		if it.att.Mime == mimeViewed {
			r.raw["view_once_state"] = "viewed"
		}
		switch {
		case it.att.Mime == mimeLongText:
			got.LongText = true
		case previews[it.id]:
			it.raw["part_of"] = "link_preview"
		case contacts[it.id]:
			it.raw["part_of"] = "shared_contact"
		default:
			got.Media = true
		}
		if v, ok := c.int("data_size"); ok && v >= 0 {
			it.att.Size = &v
		}
		it.raw["file"] = "not-stored"
		if it.att.SourceRef != "" {
			it.raw["file"] = "encrypted"
		}
		if v, ok := c.int("transfer_state"); ok {
			it.raw["transfer_state"] = v
			putText(it.raw, "transfer_label", transferLabel(v))
		}
		for _, n := range []string{"voice_note", "borderless", "video_gif", "width", "height"} {
			if v, ok := c.int(n); ok && v != 0 {
				it.raw[n] = v
			}
		}
		putText(it.raw, "caption", c.text("caption"))
		if v, ok := c.int("sticker_id"); ok && v >= 0 {
			it.raw["sticker_id"] = v
			putText(it.raw, "sticker_emoji", c.text("sticker_emoji"))
		}
		if size += len(it.att.Mime) + len(it.att.Name) + len(it.att.SourceRef) + textLen(it.raw); size > maxListText {
			unlisted++
			continue
		}
		items = append(items, it)
	}
	if unlisted > 0 {
		r.raw["attachments_unlisted"] = unlisted
	}
	slices.SortStableFunc(items, func(a, b item) int { return compare(a.order, b.order) }) // the rows came in id order
	var list []any
	for _, it := range items {
		msg.Attachments = append(msg.Attachments, it.att)
		list = append(list, it.raw)
	}
	if len(list) > 0 {
		r.raw["attachments"] = list
	}
	if quoted > 0 {
		r.raw["quoted_attachments"] = quoted
	}
	return got, nil
}
