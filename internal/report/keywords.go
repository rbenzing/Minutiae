package report

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/rbenzing/minutiae/internal/present"

	"github.com/rbenzing/minutiae/internal/keywords"
)

var (
	keywordTermCols      = []string{"line", "term", "hits", "listed", "not live of listed"}
	keywordTermTableCols = keywordTermCols
	keywordHitCols       = []string{"record", "type", "time", "state", "summary"}
	keywordHitTableCols  = []string{"line", "term", "record id", "type", "time", "state", "summary"}
)

// keywordTermItem is one term as the terms page shows it.
type keywordTermItem struct {
	Line                int
	Term, NotLive, Link string
	Hits, Listed        int64
}

// keywordHitItem is one listed hit as a term's page shows it.
type keywordHitItem struct {
	ID                               int64
	Link, Type, Time, State, Summary string
}

// keywordMode names the kind of terms of a list.
func keywordMode(l keywords.List) string {
	if l.Substring {
		return "substring"
	}
	return "word"
}

// What a search ignores and misses, by mode: a number of hits must not be read as more than it is.
const (
	keywordWordNote = "Each term is matched as a word or phrase: letter case, accents, punctuation, symbols and emoji are ignored, so the term C++ matches every record with the word c. " +
		"A word inside a run written without spaces (Thai, Lao, Khmer, or a Korean word with an ending) is not found, so no hits is not proof that the text is absent; a substring search finds such a word when it has at least 3 characters."
	keywordSubstringNote = "Each term is matched as a piece of text of at least 3 characters, also inside a longer word; letter case and accents are ignored."
)

// keywordNotLive is the not-live value of a term; with no hit listed no state was read, which is not the same as 0.
func keywordNotLive(tr keywords.TermResult) string {
	if tr.Listed == 0 {
		return "state not read"
	}
	return strconv.FormatInt(tr.NotLiveListed, 10)
}

// writeKeywords writes the keyword search made before the report was audited: the terms as pages and a table, and the
// listed hits of each term with hits as its own pages and as rows of one table.
func (w *writer) writeKeywords(ov *overview) (err error) {
	if w.kw == nil {
		return nil
	}
	res, l := w.kw, w.kw.List
	termPage := func(line int) string { return fmt.Sprintf("term-%04d", line) }
	terms, err := writeEntries(w, "Keyword terms", "", "keywords", "terms", "kwterm", "csv/keywords-terms.csv", keywordTermCols, keywordTermTableCols, res.Terms,
		func(tr keywords.TermResult) (any, []string) {
			it := keywordTermItem{Line: tr.Line, Term: tr.Text, Hits: tr.Count, Listed: tr.Listed, NotLive: keywordNotLive(tr)}
			if tr.Listed > 0 {
				it.Link = pageName(termPage(tr.Line), 1)
			}
			return it, []string{strconv.Itoa(tr.Line), tr.Text, n64(tr.Count), n64(tr.Listed), it.NotLive}
		})
	if err != nil {
		return err
	}
	table, err := newTable(w.f, "csv/keywords-hits.csv", keywordHitTableCols)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, table.Close()) }()
	var shown int64
	for _, tr := range res.Terms {
		if len(tr.Hits) == 0 {
			continue
		}
		shown += tr.Listed
		head := w.head(fmt.Sprintf("Hits of the term on line %d", tr.Line), "hits")
		head.Total, head.Cols = tr.Listed, keywordHitCols
		head.Term = tr.Text
		head.Note = fmt.Sprintf("Hits: %s. Listed: %s, the lowest record ids first.", present.Count(tr.Count), present.Count(tr.Listed))
		if tr.More > 0 {
			head.Note += fmt.Sprintf(" %s more hits are not listed here.", present.Count(tr.More))
		}
		p := newPages(w.f, "keywords/"+termPage(tr.Line), "kwhit", head)
		for _, h := range tr.Hits {
			i, ok := slices.BinarySearchFunc(w.index, h.ID, func(x indexed, id int64) int { return cmp.Compare(x.id, id) })
			if !ok {
				return errors.Join(fmt.Errorf("report: the term on line %d hits record %d, which no record page of the report shows", tr.Line, h.ID), p.end())
			}
			when := present.TimeText(h.Time)
			if err := p.add(keywordHitItem{
				ID: h.ID, Link: "../" + w.index[i].page + "#r" + strconv.FormatInt(h.ID, 10), Type: h.Type, Time: when, State: h.State, Summary: h.Summary,
			}); err != nil {
				return errors.Join(err, p.end())
			}
			if err := table.add([]string{strconv.Itoa(tr.Line), tr.Text, strconv.FormatInt(h.ID, 10), h.Type, when, h.State, h.Summary}); err != nil {
				return errors.Join(err, p.end())
			}
		}
		if err := p.Close(); err != nil {
			return err
		}
	}
	ov.Keywords = []listed{terms, {Title: "Listed hits", Count: shown, Table: "csv/keywords-hits.csv"}}
	ov.KeywordsNote = keywordWordNote
	if l.Substring {
		ov.KeywordsNote = keywordSubstringNote
	}
	ov.KeywordsList = []field{
		{"List", l.Name},
		{"Size", present.Count(l.Size) + " bytes"},
		{"SHA-256", l.SHA256},
		{"Lines", present.Count(int64(l.Lines))},
		{"Terms", present.Count(int64(len(l.Terms)))},
		{"Mode", keywordMode(l)},
		{"Terms with hits", present.Count(int64(res.WithHits))},
	}
	return nil
}
