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

// The site table (plan 4I6b P3, design 4.7, 6.3, rulings Q4, T2c): an element of an object array the app reads through
// decodeObjectArrayWithDecoderForKey is built as the class of the container's pinned reader, whatever hash it stores; so
// an element is typed by its site (container class, key), never by its own hash, and its stored hash is compared with
// the class's, never trusted alone. newSiteTable (typehashes.go, generated from sites.tsv) holds one row per site.

// siteKey is one site: the container class and the key of its object array.
type siteKey struct{ Container, Key string }

// siteRow is the element class of a site, its hash and rendering (its typehashes.tsv row: a site row, or the declared
// row of a registered element, ruling T2c), the site's source line and its form (array: an object array read through
// decodeObjectArrayWithDecoderForKey; field: one object read through decodeObjectForKey with a closure, design 6.5).
type siteRow struct {
	Element   string
	Hash      uint32
	Rendering string
	Source    string
	Form      string // siteFormArray or siteFormField
}

// The forms of a site (sites.tsv, its last column).
const (
	siteFormArray = "array"
	siteFormField = "field"
)

// siteTable maps a site to its element row.
type siteTable map[siteKey]siteRow

// siteEntry is one generated literal: a site and its row.
type siteEntry struct {
	Site siteKey
	Row  siteRow
}

// buildSiteTable keys the generated entries by site (sites.tsv holds one row per site, TestTelegramIOSTypeTableMatchesFacts).
func buildSiteTable(entries []siteEntry) siteTable {
	t := make(siteTable, len(entries))
	for _, e := range entries {
		t[e.Site] = e.Row
	}
	return t
}

// The element states (design 6.3, ruling Q4).
const (
	elemMatch      = "match"                 // the stored hash is the site class's
	elemUnverified = "unverified-rendering"  // the site class's rendering is nested-unverified: mapped, its hash unchecked
	elemMismatch   = "element-hash-mismatch" // another writer type: nothing of it is mapped
	elemNoSite     = "no-site"               // no pinned site: never mapped, never named
)

// renderNestedUnverified is the typehashes.tsv rendering of a nested class whose Swift name rendering is from memory.
const renderNestedUnverified = "nested-unverified"

// element is the class and state of one object read at container.key in form (siteFormArray: an element of an object
// array; siteFormField: a field object, plan 4I6c design 6.5) whose stored hash is stored: the site's class with match
// when stored is its hash, or with unverified-rendering when its rendering is nested-unverified (its hash cannot be
// checked; the app ignores it, design 4.7); no class and element-hash-mismatch for another hash; no class and no-site
// when the table has no row for the site or its row is of the other form (ruling T9a: one form check for both paths;
// an object is never named from its own hash).
func (s siteTable) element(container, key, form string, stored uint32) (class, state string) {
	r, ok := s[siteKey{Container: container, Key: key}]
	switch {
	case !ok || r.Form != form:
		return "", elemNoSite
	case r.Rendering == renderNestedUnverified:
		return r.Element, elemUnverified
	case stored == r.Hash:
		return r.Element, elemMatch
	}
	return "", elemMismatch
}
