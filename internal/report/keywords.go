package report

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"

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

// keywordNotLive is the not-live value of a term: empty when no hit is listed (no state was read), "of listed" when
// more hits exist than are listed.
func keywordNotLive(tr keywords.TermResult) string {
	if tr.Listed == 0 {
		return ""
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
	terms, err := writeEntries(w, "Keyword terms", "keywords", "terms", "kwterm", "csv/keywords-terms.csv", keywordTermCols, keywordTermTableCols, res.Terms,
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
		head.Note = fmt.Sprintf("The term: %s. Hits: %s, of which the first %s are listed (lowest record id first).", tr.Text, count(tr.Count), count(tr.Listed))
		if tr.More > 0 {
			head.Note += " records search lists them all."
		}
		p := newPages(w.f, "keywords/"+termPage(tr.Line), "kwhit", head)
		for _, h := range tr.Hits {
			i, ok := slices.BinarySearchFunc(w.index, h.ID, func(x indexed, id int64) int { return cmp.Compare(x.id, id) })
			if !ok {
				return errors.Join(fmt.Errorf("report: the term on line %d hits record %d, which no record page of the report shows", tr.Line, h.ID), p.end())
			}
			when := timeText(h.Time)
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
	ov.KeywordsList = []field{
		{"List", l.Name},
		{"Size", count(l.Size) + " bytes"},
		{"SHA-256", l.SHA256},
		{"Lines", count(int64(l.Lines))},
		{"Terms", count(int64(len(l.Terms)))},
		{"Mode", keywordMode(l)},
		{"Terms with hits", count(int64(res.WithHits))},
	}
	return nil
}
