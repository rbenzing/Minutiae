package report

import (
	"encoding/csv"
	"errors"
	"strings"

	"github.com/rbenzing/minutiae/internal/safetext"
)

// escapedColumn is the last column of every table: it names the cells of the row that do not hold the stored text
// exactly, with ; between them, so no value is changed silently.
const escapedColumn = "escaped_columns"

// table writes one CSV file. Lines end in a newline alone: with UseCRLF the writer would also change the newlines inside
// a cell.
type table struct {
	out  *outFile
	w    *csv.Writer
	cols []string
}

func newTable(f *folder, rel string, cols []string) (*table, error) {
	out, err := f.create(rel)
	if err != nil {
		return nil, err
	}
	t := &table{out: out, w: csv.NewWriter(out), cols: cols}
	if err := t.w.Write(append(append([]string{}, cols...), escapedColumn)); err != nil {
		return nil, errors.Join(err, out.Close())
	}
	return t, nil
}

// add writes one row; values are in the order of the columns.
func (t *table) add(values []string) error {
	row := make([]string, 0, len(values)+1)
	var changed []string
	for i, v := range values {
		c := cell(v)
		if c != v {
			changed = append(changed, t.cols[i])
		}
		row = append(row, c)
	}
	return t.w.Write(append(row, strings.Join(changed, ";")))
}

func (t *table) Close() error {
	t.w.Flush()
	return errors.Join(t.w.Error(), t.out.Close())
}

// cell is v as a spreadsheet may open it: hidden characters are visible escapes, and text a spreadsheet could run as a
// formula gets a leading apostrophe. A plain number is not a formula and stays one.
func cell(v string) string {
	v = safetext.Document(v)
	if v == "" || !strings.ContainsRune("=+-@\t\r\n＝＋－＠", []rune(v)[0]) || plainNumber(v) {
		return v
	}
	return "'" + v
}

// plainNumber reports whether v is a minus sign and digits, with at most one point between them, as a negative offset or a
// coordinate is.
func plainNumber(v string) bool {
	whole, frac, point := strings.Cut(strings.TrimPrefix(v, "-"), ".")
	return v[0] == '-' && digits(whole) && (!point || digits(frac))
}

func digits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }
