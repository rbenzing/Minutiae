package iostelegram

import "github.com/rbenzing/minutiae/internal/parse"

// Typed recovery (design 13, plan P10, rulings B4, B5): ios.telegram claims t7 only, so the host's typed pass,
// ios.telegram.recover, maps the recovered t7 rows with the same code and no Parse context. A recovered t2 row stays
// a generic db_row.

// ClaimableTables are the tables whose mapping is total (ruling B5): every t7 row gives one record.
func ClaimableTables() []string { return []string{tableMessages} }

// claimsOf are the claims of tables on the db role (restated from androidtelegram, F29).
func claimsOf(tables []string) []parse.TableClaim {
	out := make([]parse.TableClaim, len(tables))
	for i, t := range tables {
		out[i] = parse.TableClaim{Role: "db", Table: t}
	}
	return out
}
