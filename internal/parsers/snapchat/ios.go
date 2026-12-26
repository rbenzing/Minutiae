package snapchat

import (
	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/flatbuf"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
)

const tblSnapchatter = "snapchatter"

func snapchatterSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{rowcell.Column("userId", "text", true), rowcell.Column("p", "blob", true)}
}

func snapchatterMapping() parse.TableMapping {
	return parse.TableMapping{Table: tblSnapchatter, Columns: snapchatterSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := newBase(m, row)
		if err != nil {
			return nil, err
		}
		raw := base.Raw
		c := cellsOf(m, row, snapchatterSpecs(), raw, base.Unknown, "")
		p := chat.Person{ID: string(c.Bytes("userId"))}
		r := flatbuf.New(c.Blob("p"))
		root, ok := r.Root()
		if !ok {
			raw["profile_state"] = stateUndecodable
			return one(base, p)
		}
		text := func(field int) string {
			b, _ := r.Bytes(root, field)
			return string(b[:min(len(b), rowcell.MaxText)])
		}
		if id := text(0); p.ID == "" {
			p.ID = id
		} else if id != "" && id != p.ID {
			raw["id_in_profile"] = rowcell.CleanField(raw, "id_in_profile", []byte(id))
		}
		p.Username, p.Name = text(1), text(2)
		for field, key := range map[int]string{14: "mutable_username", 15: "legacy_username"} {
			if name := text(field); name != p.Username {
				rowcell.PutText(raw, key, rowcell.CleanField(raw, key, []byte(name)))
			}
		}
		if r.Damaged {
			raw["profile_state"] = statePartly
		}
		return one(base, p)
	}}
}
