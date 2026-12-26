package iossignal

import (
	"slices"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
)

const (
	reasonNobody     = "recipient row has no address and no name"
	reasonUnreadable = "recipient row has no readable address or name"
)

func recipientInts() []string {
	return []string{"status", "blockedAtMs", "unregisteredAtTimestamp"}
}

func recipientSpecs() []parse.ColumnSpec {
	return slices.Concat(rowcell.Columns("text", true, "recipientPhoneNumber", "recipientUUID"), rowcell.Columns("text", false, "pni"), rowcell.Columns("integer", false, recipientInts()...))
}

func recipientMapping(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblRecipient, Columns: recipientSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapRecipient(m, row, e)
	}}
}

// mapRecipient maps one recipient row: a person the app knows, with every name stored for them and who gave it (R6).
func mapRecipient(m parse.MapContext, row parse.Row, e *memo) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	if _, err := e.of(m); err != nil {
		return nil, err
	}
	d := map[string]any{}
	w, err := e.describe(m, d, row)
	if err != nil {
		return nil, err
	}
	if w.Addr == "" {
		if d["state"] != "no-address" {
			return nil, rowrun.Unmappable(reasonUnreadable)
		}
		return nil, rowrun.Unmappable(reasonNobody)
	}
	raw, unknown := map[string]any{"source_table": tblRecipient}, map[string]any{}
	c := rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblRecipient, rowcell.Names(recipientSpecs())...), Raw: raw, Unknown: unknown}
	ct := contact.Contact{DisplayName: w.Name, Raw: raw}
	if id, ok := row.Rowid(); ok {
		ct.SourceID = rowText(id)
	}
	for _, k := range [][2]string{
		{"name_source", "name_source"},
		{"address_book_state", "address_book_state"},
		{"join_undecided", "person_join_undecided"},
		{"text_flags", "person_text_flags"},
		{"unknown_columns", "person_unknown_columns"},
	} {
		rowcell.PutText(raw, k[1], textOf(d, k[0]))
	}
	if w.Self {
		raw["local_user"] = true
	}
	lines := []string{w.Name}
	if v := textOf(d, "phone"); v != "" {
		ct.Phones, lines = []contact.Value{{Value: v}}, append(lines, v)
	}
	for _, k := range []string{"aci", "pni", "username"} {
		if v := textOf(d, k); v != "" {
			ct.IMs, lines = append(ct.IMs, contact.Value{Value: v, Kind: "signal_" + k}), append(lines, v)
		}
	}
	all := map[string]any{}
	for _, n := range w.names {
		all[n.Source] = n.Name
		lines = append(lines, n.Name)
	}
	if len(all) > 0 {
		raw["names"] = all
	}
	rowcell.PutText(raw, "about", textOf(w.profile, "about"))
	rowcell.PutText(raw, "about_emoji", textOf(w.profile, "about_emoji"))
	rowcell.PutText(raw, "note", w.note)
	c.Kept(recipientInts()...)
	if v, ok := raw["status"].(int64); ok {
		rowcell.PutText(raw, "status_label", labelAt([]string{"", "whitelisted", "blocked"}, v))
	}
	lines = append(lines, textOf(raw, "about"), w.note)
	finishRaw(raw, unknown, row)
	rec := records.Record{Type: contact.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator, Range: &place.Range}
	var body []string
	for _, l := range lines {
		if l != "" && !slices.Contains(body, l) {
			body = append(body, l)
		}
	}
	rec.Body, rec.Summary, rec.Payload = strings.Join(body, "\n"), contact.Summary(ct), ct.Payload()
	return []records.Record{rec}, nil
}
