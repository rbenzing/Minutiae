package androidsignal

import (
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
)

const (
	reasonNotPerson = "recipient row is not a person (%s)"
	reasonNobody    = "recipient row has no address and no name"
)

func recipientInts() []string {
	return []string{"registered", "blocked", "hidden", "profile_sharing"}
}

func recipientTexts() []string {
	return []string{"about", "about_emoji", "note", "system_phone_label"}
}

// recipientSpecs are the columns read of recipient. The key columns (profile_key, storage_service_id and the like) are
// never read (R9); the note unmapped_columns.recipient names them.
func recipientSpecs() []parse.ColumnSpec {
	return slices.Concat(
		[]parse.ColumnSpec{column("type", "integer", true), column("e164", "text", true), column("aci", "text", true)},
		columns("text", false, addressColumns()[2:]...),
		columns("text", false, "group_id", "call_link_room_id"),
		columns("text", false, nameColumns()...),
		columns("integer", false, recipientInts()...),
		columns("text", false, recipientTexts()...),
	)
}

func recipientMapping() parse.TableMapping {
	return parse.TableMapping{Table: tblRecipient, Columns: recipientSpecs(), Map: mapRecipient}
}

// mapRecipient maps one recipient row: a person is a contact; a group, a list, a call link and a row that names nobody
// are counted warnings. It reads no other table.
func mapRecipient(m parse.MapContext, row parse.Row) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	raw, unknown := map[string]any{"source_table": tblRecipient}, map[string]any{}
	c := cells{row: row, cols: rowrun.Resolve(m, tblRecipient, names(recipientSpecs())...), raw: raw, unknown: unknown}
	if t, ok := c.int("type"); ok && t != 0 {
		kind, known := recipientKind(t)
		if !known {
			kind = "type " + strconv.FormatInt(t, 10)
		}
		return nil, rowrun.Unmappable(reasonNotPerson, kind)
	}
	ct := contact.Contact{Raw: raw}
	if id, ok := row.Rowid(); ok {
		ct.SourceID = strconv.FormatInt(id, 10)
	}
	var source string
	ct.DisplayName, source = nameOf(c)
	putText(raw, "name_source", source)
	lines := []string{ct.DisplayName}
	for _, col := range addressColumns() {
		v := c.text(col)
		if v == "" {
			continue
		}
		lines = append(lines, v)
		switch col {
		case "e164":
			ct.Phones = []contact.Value{{Value: v}}
		case "email":
			ct.Emails = []contact.Value{{Value: v}}
		default:
			ct.IMs = append(ct.IMs, contact.Value{Value: v, Kind: "signal_" + col})
		}
	}
	if len(lines) == 1 && ct.DisplayName == "" {
		if len(unknown) > 0 {
			return nil, rowrun.Unmappable("recipient row has no readable address or name")
		}
		return nil, rowrun.Unmappable(reasonNobody)
	}
	all := map[string]any{}
	for _, col := range nameColumns() {
		v := c.text(col)
		putText(all, col, v)
		lines = append(lines, v)
	}
	if len(all) > 0 {
		raw["names"] = all
	}
	c.kept(recipientInts()...)
	for _, col := range recipientTexts() {
		putText(raw, col, c.text(col))
	}
	for _, col := range []string{"about", "note"} {
		v, _ := raw[col].(string)
		lines = append(lines, v)
	}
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

// finishRaw states what could not be read of the row.
func finishRaw(raw, unknown map[string]any, row parse.Row) {
	if len(unknown) > 0 {
		raw["unknown_columns"] = unknown
	}
	if f := rowrun.DamageFlags(row); f != nil {
		raw["row_flags"] = f
	}
}
