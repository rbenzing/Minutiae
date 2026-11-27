package iostelegram

import "github.com/rbenzing/minutiae/internal/decode/postbox"

// The type-hash table (design 8, plan P4, ruling Q6): typeRows (typehashes.go, generated from typehashes.tsv) names a
// class by its hash. A hash outside the table is unknown-class; a nested or generic rendering is unknown-class too
// (its hash rests on an assumption, Q6); two names of one hash are ambiguous and never named; a sealed class is never
// named and never walked. Nothing is ever named by key shape.

// classRow is one class of the table: its name, rendering, status and source, as typehashes.tsv states them.
type classRow struct{ Name, Rendering, Status, Source string }

// typeRow is one generated literal: a hash and its row.
type typeRow struct {
	Hash uint32
	Row  classRow
}

// typeTable maps a type hash to its class row.
type typeTable map[uint32]classRow

// The rendering and status words of typehashes.tsv the parser reads.
const (
	renderTopLevel   = "top-level"
	statusDeclared   = "declared"
	statusHistorical = "historical"
	statusSealed     = "sealed"
	statusAmbiguous  = "ambiguous"
)

// The item states classOf answers (plan "State vocabularies").
const (
	itemUnknownClass = "unknown-class"
	itemAmbiguous    = "ambiguous"
	itemSealed       = "sealed"
)

// newTypeTable builds the table from the generated rows. It is a function, not a package variable (purity rule P5):
// each caller builds its own.
func newTypeTable() typeTable { return buildTypeTable(typeRows()) }

// buildTypeTable keys the rows by hash; two rows of one hash become one ambiguous entry that names no class, whatever
// their statuses (a sealed one among them stays sealed for the decoder: sealedHash is a separate fixed set).
func buildTypeTable(rows []typeRow) typeTable {
	t := make(typeTable, len(rows))
	for _, r := range rows {
		if prev, dup := t[r.Hash]; dup {
			t[r.Hash] = classRow{Status: statusAmbiguous, Source: prev.Source + "," + r.Row.Source}
			continue
		}
		t[r.Hash] = r.Row
	}
	return t
}

// classOf names the class of hash: state "" and the name for a top-level row that is declared or historical; else no
// name and the state unknown-class (no row, or a nested or generic rendering), ambiguous or sealed.
func (t typeTable) classOf(hash uint32) (name, state string) {
	r, ok := t[hash]
	switch {
	case !ok:
		return "", itemUnknownClass
	case r.Status == statusAmbiguous:
		return "", itemAmbiguous
	case r.Status == statusSealed:
		return "", itemSealed
	case r.Rendering != renderTopLevel:
		return "", itemUnknownClass
	case r.Status == statusDeclared || r.Status == statusHistorical:
		return r.Name, ""
	}
	return "", itemUnknownClass
}

// sealed says the table marks hash sealed. The decoder's Opts.Sealed is sealedHash, the generated fixed set.
func (t typeTable) sealed(hash uint32) bool {
	return t[hash].Status == statusSealed || sealedHash(hash)
}

// postboxOpts are the decoder options of every value the parser reads: the caller's budget and the generated fixed set
// of sealed hashes (plan P5, rulings B10, B11: Opts.Sealed is a fixed-set lookup).
func postboxOpts(b postbox.Budget) postbox.Opts { return postbox.Opts{Budget: b, Sealed: sealedHash} }
