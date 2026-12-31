// Package dataload loads rows into a table through COPY: the files a load
// reads (.csv, .tsv and pgms's .jsonl), how their columns map onto a table's,
// a new table's column types guessed from a file, and a table copied to
// another database or server. The command line's data import and the TUI's
// Import Data and Copy Table share it. No TUI and no CLI dependency.
package dataload

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/radix29/gokit/export"
	"github.com/radix29/gokit/textenc"
)

// file.go reads the files a load takes: what data export (or --out-file)
// writes as .csv, .tsv and .jsonl, one result set per file, and any other
// .csv or .tsv its Options describe (options.go).

// Format is a file's format.
type Format string

const (
	CSV   Format = "csv"
	TSV   Format = "tsv"
	JSONL Format = "jsonl"
)

// Formats are the formats, each also the extension that names it.
var Formats = []string{string(CSV), string(TSV), string(JSONL)}

// File is an input file's columns, then its rows.
type File interface {
	// Columns is the file's column names, from its header row or its
	// _resultSet line.
	Columns() []string
	// Next is the next row: one cell per column, isNull marking a NULL, and
	// the line the row began on. io.EOF at the end; any other error is a
	// *FileError.
	Next() (cells []string, isNull []bool, line int, err error)
}

// ExportSettings is the script a session runs before it writes a table's rows
// to a file: values another session reads alike, whatever the database's or the
// role's own settings. 'ISO' keeps the order the session reads dates in; money
// is read back under UseFileSettings.
const ExportSettings = "SET DateStyle = 'ISO'; SET IntervalStyle = 'postgres'; SET extra_float_digits = 1; SET lc_monetary = 'C'"

// FileError is a file that cannot be read or a cell that cannot be
// converted: where, and why.
type FileError struct {
	Line   int
	Column string // "" when the fault is the row's, not a cell's
	Err    error
}

func (e *FileError) Error() string {
	if e.Column == "" {
		return fmt.Sprintf("line %d: %v", e.Line, e.Err)
	}
	return fmt.Sprintf("line %d, column %s: %v", e.Line, e.Column, e.Err)
}

func (e *FileError) Unwrap() error { return e.Err }

// FormatOf is the format path's extension names, ok false for any other.
func FormatOf(path string) (f Format, ok bool) {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	return Format(ext), slices.Contains(Formats, ext)
}

// NewFile reads r as format f, written as o says, a byte order mark skipped:
// its columns at once, its rows as Next asks. A header that does not read is a
// *FileError.
func NewFile(r io.Reader, f Format, o Options) (File, error) {
	switch f {
	case CSV, TSV:
		r, enc, err := decoded(r, o.Encoding)
		if err != nil {
			return nil, err
		}
		return newCSVImport(r, f.delimiter(o), enc, o.NoHeader)
	case JSONL:
		return newJSONLImport(textenc.SkipUTF8BOM(r))
	}
	return nil, fmt.Errorf("unknown file format %q", string(f))
}

// delimiter is what separates a .csv's or .tsv's fields under o.
func (f Format) delimiter(o Options) byte {
	switch {
	case o.Delimiter != 0:
		return o.Delimiter
	case f == TSV:
		return export.TSV
	}
	return export.CSV
}

// Open is NewFile of the file at path. The caller closes the closer, which is
// nil only with an error.
func Open(path string, f Format, o Options) (File, io.Closer, error) {
	r, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	if fi, err := r.Stat(); err == nil && fi.IsDir() {
		r.Close()
		return nil, nil, fmt.Errorf("%s is a directory", path)
	}
	file, err := NewFile(r, f, o)
	if err != nil {
		r.Close()
		return nil, nil, err
	}
	return file, r, nil
}

// SetJSONColumns marks the columns of f loading a json or jsonb column,
// parallel to its Columns: a .jsonl keeps their cells' JSON form. The other
// formats have no such difference.
func SetJSONColumns(f File, json []bool) {
	if j, ok := f.(*jsonlImport); ok {
		j.jsonCols = json
	}
}

// CutShort reports a .jsonl read to its end that has no _summary line, which
// pgms writes last: rows may be missing.
func CutShort(f File) bool {
	j, ok := f.(*jsonlImport)
	return ok && !j.done
}

func fileErrorf(line int, format string, args ...any) *FileError {
	return &FileError{Line: line, Err: fmt.Errorf(format, args...)}
}

// recordError is an export.RecordReader failure as a *FileError.
func recordError(err error) error {
	if pe, ok := errors.AsType[*export.ParseError](err); ok {
		return &FileError{Line: pe.Line, Err: pe.Err}
	}
	return err
}

// csvImport reads a .csv or .tsv: a header row naming the columns, unless the
// file has none, then the rows, with RecordReader's NULL convention (an empty
// field NULL, "" the empty string).
type csvImport struct {
	rr       *export.RecordReader
	cols     []string
	encoding string // what the file was read as
	// first is a headerless file's first row, read to count the columns.
	first *csvRow
	// width names the row the columns were counted on, for a message.
	width string
}

type csvRow struct {
	cells  []string
	isNull []bool
	line   int
}

func newCSVImport(r io.Reader, sep byte, encoding string, noHeader bool) (*csvImport, error) {
	c := &csvImport{rr: export.NewRecordReader(r, rune(sep)), encoding: encoding, width: "the header row"}
	cells, isNull, err := c.rr.Read()
	switch {
	case err == io.EOF && noHeader:
		return nil, fileErrorf(1, "the file is empty")
	case err == io.EOF:
		return nil, fileErrorf(1, "the file is empty: it needs a header row naming the columns")
	case err != nil:
		return nil, recordError(err)
	case len(cells) == 0 && noHeader:
		return nil, fileErrorf(1, "a blank line where the first row belongs")
	case len(cells) == 0:
		return nil, fileErrorf(1, "a blank line where the header row naming the columns belongs")
	}
	if noHeader {
		c.width = "the first row"
		c.first = &csvRow{cells: cells, isNull: isNull, line: c.rr.Line()}
		for i := range cells {
			c.cols = append(c.cols, fmt.Sprintf("column%d", i+1))
		}
		return c, nil
	}
	for i, name := range cells {
		if name == "" {
			return nil, fileErrorf(1, "header field %d is empty: every column needs a name", i+1)
		}
		if err := checkText(name, encoding); err != nil {
			return nil, &FileError{Line: 1, Err: err}
		}
	}
	c.cols = cells
	return c, nil
}

func (c *csvImport) Columns() []string { return c.cols }

func (c *csvImport) Next() ([]string, []bool, int, error) {
	row, err := c.read()
	if err != nil {
		return nil, nil, 0, err
	}
	if len(row.cells) == 0 {
		// A blank line separates result sets: only blank lines may follow.
		for {
			more, err := c.read()
			if err != nil {
				return nil, nil, 0, err
			}
			if len(more.cells) > 0 {
				return nil, nil, 0, fileErrorf(more.line,
					"a second result set after the blank line on line %d: import one set per file", row.line)
			}
		}
	}
	if len(row.cells) != len(c.cols) {
		return nil, nil, 0, fileErrorf(row.line, "%d fields, and %s has %d", len(row.cells), c.width, len(c.cols))
	}
	for i, cell := range row.cells {
		if err := checkText(cell, c.encoding); err != nil {
			return nil, nil, 0, &FileError{Line: row.line, Column: c.cols[i], Err: err}
		}
	}
	return row.cells, row.isNull, row.line, nil
}

// read is the next record: a headerless file's first, then the reader's.
func (c *csvImport) read() (csvRow, error) {
	if c.first != nil {
		row := *c.first
		c.first = nil
		return row, nil
	}
	cells, isNull, err := c.rr.Read()
	if err != nil {
		return csvRow{}, recordError(err)
	}
	return csvRow{cells: cells, isNull: isNull, line: c.rr.Line()}, nil
}

// jsonlImport reads pgms's jsonl: a _resultSet line naming the columns
// and their keys, then one object per row; a _summary line ends it.
type jsonlImport struct {
	r    *bufio.Reader
	line int
	cols []string // names
	keys []string // the row objects' keys, by column
	// jsonCols marks the columns loading a json or jsonb column, set once
	// the table is read.
	jsonCols []bool
	// loose reads any value into any column, for a sample taken before the
	// columns' types are known (ReadSample).
	loose bool
	types []string // the columns' type names, "" where the file has none
	done  bool
}

func newJSONLImport(r io.Reader) (*jsonlImport, error) {
	j := &jsonlImport{r: bufio.NewReader(r)}
	b, err := j.readLine()
	if err == io.EOF {
		return nil, fileErrorf(1, "the file is empty: it needs a _resultSet line naming the columns")
	}
	if err != nil {
		return nil, err
	}
	var head struct {
		Set *struct {
			Columns []struct {
				Name string `json:"name"`
				Key  string `json:"key"`
				Type string `json:"type"`
			} `json:"columns"`
		} `json:"_resultSet"`
	}
	if json.Unmarshal(b, &head) != nil || head.Set == nil || len(head.Set.Columns) == 0 {
		return nil, fileErrorf(j.line, "not a _resultSet line: data import reads the jsonl pgms writes "+
			"(a _resultSet line naming the columns, then one object per row)")
	}
	for i, c := range head.Set.Columns {
		if c.Name == "" || c.Key == "" {
			return nil, fileErrorf(j.line, "_resultSet column %d has no name or no key", i+1)
		}
		j.cols, j.keys, j.types = append(j.cols, c.Name), append(j.keys, c.Key), append(j.types, c.Type)
	}
	j.jsonCols = make([]bool, len(j.cols))
	return j, nil
}

func (j *jsonlImport) Columns() []string { return j.cols }

// readLine is the next line that is not blank, without its line break. One
// that is not UTF-8 is an error: encoding/json reads each such byte as U+FFFD,
// which would load in place of the text.
func (j *jsonlImport) readLine() ([]byte, error) {
	for {
		b, err := j.r.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return nil, err
		}
		if err == io.EOF && len(b) == 0 {
			return nil, io.EOF
		}
		j.line++
		if b = bytes.TrimRight(b, "\r\n"); len(bytes.TrimSpace(b)) > 0 {
			if !utf8.Valid(b) {
				return nil, &FileError{Line: j.line, Err: encodingError(encodingUTF8)}
			}
			return b, nil
		}
		if err == io.EOF {
			return nil, io.EOF
		}
	}
}

func (j *jsonlImport) Next() ([]string, []bool, int, error) {
	if j.done {
		return nil, nil, 0, io.EOF
	}
	b, err := j.readLine()
	if err != nil {
		return nil, nil, 0, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(b, &obj); err != nil {
		return nil, nil, 0, fileErrorf(j.line, "not a JSON object: %v", err)
	}
	if summary, ok := obj["_summary"]; ok {
		// The envelope's summary closes the file; nothing after it is rows.
		if err := summaryError(summary); err != nil {
			return nil, nil, 0, &FileError{Line: j.line, Err: err}
		}
		j.done = true
		return nil, nil, 0, io.EOF
	}
	if _, ok := obj["_resultSet"]; ok {
		return nil, nil, 0, fileErrorf(j.line, "a second result set: import one set per file")
	}
	if len(obj) != len(j.keys) {
		return nil, nil, 0, fileErrorf(j.line, "%d values, and the _resultSet line names %d columns", len(obj), len(j.keys))
	}
	cells, isNull := make([]string, len(j.keys)), make([]bool, len(j.keys))
	for i, k := range j.keys {
		raw, ok := obj[k]
		if !ok {
			return nil, nil, 0, fileErrorf(j.line, "no value for key %q", k)
		}
		var err error
		asJSON := j.jsonCols[i] || j.loose && (raw[0] == '{' || raw[0] == '[')
		if cells[i], isNull[i], err = jsonCellText(raw, asJSON); err != nil {
			return nil, nil, 0, &FileError{Line: j.line, Column: j.cols[i], Err: err}
		}
	}
	return cells, isNull, j.line, nil
}

// statusOK is a _summary line's status for a command that succeeded.
const statusOK = "ok"

// summaryError refuses a file whose _summary line says rows are missing: a
// limit of pgms's stdout dropped them, or the command that wrote it failed.
func summaryError(raw json.RawMessage) error {
	var s struct {
		Status     string `json:"status"`
		ResultSets []struct {
			RowCount      int    `json:"rowCount"`
			TotalRowCount int    `json:"totalRowCount"`
			Truncated     bool   `json:"truncated"`
			TruncatedBy   string `json:"truncatedBy"`
		} `json:"resultSets"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return fmt.Errorf("the _summary line does not read: %w", err)
	}
	for _, r := range s.ResultSets {
		if r.Truncated {
			return fmt.Errorf("the file holds %d of %d rows, cut by --%s: write it with data export, which has no limits",
				r.RowCount, r.TotalRowCount, r.TruncatedBy)
		}
	}
	if s.Status != "" && s.Status != statusOK {
		return fmt.Errorf("the command that wrote the file did not succeed (status %s): its rows may not be all", s.Status)
	}
	return nil
}

// cutCell is the end of a cell --max-col-width cut (output's clip).
var cutCell = regexp.MustCompile(`…\[\+[0-9,]+ chars\]$`)

// jsonCellText is a jsonl cell as the text COPY takes: null a NULL, a
// string as it is, a number as written (decimal digits are not rounded
// through a float), true and false by name. An object or array — how the
// export writes a json or jsonb cell — is its own text; asJSON says the
// column is one, where a string, a number and null keep their JSON form too,
// except a bare null, which the export writes for SQL NULL.
func jsonCellText(raw json.RawMessage, asJSON bool) (text string, null bool, err error) {
	switch {
	case raw[0] == 'n':
		return "", true, nil
	case asJSON:
		return string(raw), false, nil
	case raw[0] == '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", false, err
		}
		if m := cutCell.FindString(s); m != "" {
			return "", false, fmt.Errorf("the text ends in %s, as a cell --max-col-width cut does: write the file with "+
				"data export, to .csv if the text is really so", m)
		}
		return s, false, nil
	case raw[0] == '{' || raw[0] == '[':
		return "", false, errors.New("an object or array, which only a json or jsonb column takes")
	}
	return string(raw), false, nil
}
