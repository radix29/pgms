package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"

	"github.com/radix29/pgms/internal/cli/connect"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/dataload"
)

// data_import.go is data import: gossms's data_import.go over COPY. The
// server parses every value as its column's type, so there are no cell
// parsers, and COPY has no switches for constraints, triggers or table
// locks. TRUNCATE is transactional, so --truncate-first and the load are one
// transaction.

// data import's options.
const (
	optInFile        = "in-file"
	optInFormat      = "in-format"
	optTruncateFirst = "truncate-first"
	optDelimiter     = "delimiter"
	optHeader        = "header" // given as --no-header
)

func dataImportCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"data", "import"},
		Summary: "Load a .csv, .tsv or .jsonl file into a table (COPY)",
		Description: "Streams --in-file into the table through COPY FROM STDIN, the way psql's \\copy loads. The file " +
			"is what data export writes: .csv or .tsv with a header row (NULL an empty field, the empty string \"\"; " +
			"a byte order mark is ignored), or pgms's .jsonl (a _resultSet line, one object per row, a _summary " +
			"line); one that a limit such as --max-rows cut, or that a failed command wrote, is exit 2; one result set per file. " +
			"A .csv or .tsv from elsewhere: --delimiter for fields separated by another character, --encoding for text " +
			"that is not UTF-8 (without it, a UTF-16 byte order mark is honoured), --no-header for a file whose first " +
			"row is data. --in-format names the format for stdin (--in-file -) or another " +
			"extension. File columns are matched to the table's by name, exactly; a name the table lacks is exit 2; " +
			"with --no-header they are the table's columns in order, generated ones left out, or those --columns names, " +
			"and the file must have as many. " +
			"The table's columns missing from the file take their defaults; generated columns in the file are skipped " +
			"with a warning, so an export loads back; an identity column in the file keeps the file's values, GENERATED " +
			"ALWAYS too, and its sequence is not advanced. The server parses each value as its column's type; one it " +
			"refuses is exit 2 naming the line and column. The load is one statement, all or nothing: on any failure " +
			"the table is as it was. CHECK and FOREIGN KEY constraints are checked and triggers fire, as for any " +
			"insert. Needs --allow write and INSERT on the columns loaded (exit 9 without). --truncate-first empties " +
			"the table first (TRUNCATE TABLE) in the load's transaction, so a load that fails keeps the old rows: it " +
			"is ddl, needs TRUNCATE on the table, and needs --confirm with the table as given. A table another " +
			"table's foreign key references cannot be truncated. --dry-run reads the whole file and loads nothing; " +
			"values are checked by the server only when they are loaded. A record — object, type, inFile, format, " +
			"truncateFirst, rows, dryRun (and sql, on a dry run) — and set columns: each file column and the table " +
			"column it loads (action load or skipped), then the table's columns left to their defaults (action default).",
		Args: []spec.Arg{{Name: "table", Help: "The table to load: schema.name, or a name alone when one schema has it",
			Format: "schema.name", Required: true}},
		Options: slices.Concat(ConnectOptions(), writeOptions(), []spec.Option{
			{Name: optInFile, Type: spec.TypeString, Help: "The file to load: .csv, .tsv or .jsonl; - reads stdin (with --in-format)"},
			{Name: optInFormat, Type: spec.TypeEnum, Enum: dataload.Formats,
				Help: "The file's format when its extension does not name one, or for stdin"},
			{Name: optDelimiter, Type: spec.TypeString,
				Help: "What separates a .csv's or .tsv's fields: one ASCII character, or tab (default: the format's)"},
			{Name: optEncoding, Type: spec.TypeString,
				Help: "A .csv's or .tsv's encoding: windows-1252, iso-8859-1, utf-16le...; an unknown name lists them " +
					"(default: by its byte order mark, UTF-8 without one)"},
			{Name: optHeader, Type: spec.TypeBool, Default: "true",
				Help: "The .csv's or .tsv's first row names its columns; --no-header reads it as data"},
			columnsOption("With --no-header: the table columns the file's fields load into, in the file's order, " +
				"comma-separated (default: every column but the generated ones)"),
			{Name: optTruncateFirst, Type: spec.TypeBool,
				Help: "TRUNCATE TABLE before loading, in the same transaction: ddl, needs TRUNCATE on the table and --confirm"},
			{Name: optConfirm, Type: spec.TypeString, Help: "The table, as given: accepts --truncate-first"},
			{Name: optTimeout, Type: spec.TypeInt, Default: strconv.Itoa(defaultTimeout),
				Help: "Seconds the load may take; 0 is no limit"},
		}),
		Class: spec.ClassWrite,
		Run:   d.dataImport,
		Examples: []string{
			"pgms data import -p dev sales.customer --in-file customers.csv --allow write --dry-run",
			"pgms data import -p dev sales.customer --in-file customers.jsonl --allow write",
			"pgms data import -p dev sales.customer --in-file bank.csv --delimiter ';' --encoding windows-1252 --no-header " +
				"--columns id,name --allow write",
			"pgms data import -p dev sales.customer --in-file customers.csv --truncate-first --confirm sales.customer --allow ddl",
		},
	}
}

// importInput is --in-file, its format and how it is written.
type importInput struct {
	path    string // "-" is stdin
	format  dataload.Format
	options dataload.Options
	columns []string // --columns, nil when not given
}

// readImportInput checks --in-file and the options saying how it is written.
func readImportInput(inv *spec.Invocation) (importInput, error) {
	in, err := readImportFormat(inv)
	if err != nil {
		return in, err
	}
	if in.format == dataload.JSONL {
		for _, n := range []string{optDelimiter, optEncoding, optHeader, optColumns} {
			if inv.Given[n] {
				return in, usageError("--"+n+" describes a .csv or .tsv file",
					"A .jsonl is read as pgms writes it: UTF-8, its columns named.")
			}
		}
	}
	if inv.Given[optDelimiter] {
		if in.options.Delimiter, err = dataload.ParseDelimiter(inv.Values[optDelimiter].(string)); err != nil {
			return in, usageError("--delimiter: "+err.Error(), "")
		}
	}
	if inv.Given[optEncoding] {
		in.options.Encoding = strings.ToLower(inv.Values[optEncoding].(string))
		if _, ok := dataload.EncodingByName(in.options.Encoding); !ok {
			return in, usageError(fmt.Sprintf("--encoding %q: not an encoding data import reads", in.options.Encoding),
				"Use one of "+strings.Join(dataload.EncodingNames(), ", ")+".")
		}
	}
	in.options.NoHeader = !inv.Values[optHeader].(bool)
	if inv.Given[optColumns] && !in.options.NoHeader {
		return in, usageError("--columns: only with --no-header", "The header row names the file's columns.")
	}
	in.columns, err = readColumnNames(inv)
	return in, err
}

// readImportFormat checks --in-file and settles its format: --in-format, or
// the extension.
func readImportFormat(inv *spec.Invocation) (importInput, error) {
	if !inv.Given[optInFile] {
		return importInput{}, usageError("data import needs --in-file",
			"Name the file to load (.csv, .tsv or .jsonl), or - for stdin with --in-format.")
	}
	in := importInput{path: inv.Values[optInFile].(string)}
	if in.path == "" {
		return in, usageError("--in-file: empty path", "")
	}
	if inv.Given[optInFormat] {
		in.format = dataload.Format(inv.Values[optInFormat].(string))
		return in, nil
	}
	if in.path == "-" {
		return in, usageError("--in-file -: stdin has no extension to name its format", "Add --in-format csv, tsv or jsonl.")
	}
	f, ok := dataload.FormatOf(in.path)
	switch {
	case ok:
		in.format = f
	case strings.EqualFold(filepath.Ext(in.path), ".json"):
		return in, usageError("--in-file "+in.path+": .json is not imported",
			"Export to .jsonl instead — the same rows, one per line, which a load streams.")
	default:
		return in, usageError("--in-file "+in.path+": the extension names no format",
			"Use .csv, .tsv or .jsonl, or add --in-format.")
	}
	return in, nil
}

// openImportFile opens in and reads its header. The caller closes the
// returned closer.
func openImportFile(inv *spec.Invocation, in importInput) (dataload.File, io.Closer, error) {
	var r io.Reader
	closer := io.NopCloser(nil)
	if in.path == "-" {
		if inv.Stdin == nil {
			return nil, closer, usageError("--in-file -: no stdin to read", "")
		}
		r = inv.Stdin
	} else {
		f, err := os.Open(in.path)
		if err != nil {
			return nil, closer, usageError(fmt.Sprintf("--in-file %s: %v", in.path, errors.Unwrap(err)), "")
		}
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			f.Close()
			return nil, closer, usageError("--in-file "+in.path+": is a directory", "")
		}
		r, closer = f, f
	}
	file, err := dataload.NewFile(r, in.format, in.options)
	if err != nil {
		closer.Close()
		return nil, io.NopCloser(nil), importFileError(in, err)
	}
	return file, closer, nil
}

// importFileError is a failure reading the file: USAGE_ERROR naming where.
func importFileError(in importInput, err error) *output.Error {
	if ie, ok := errors.AsType[*dataload.FileError](err); ok {
		err = ie
	}
	return usageError(fmt.Sprintf("--in-file %s: %v", in.path, err), encodingHint(in, err))
}

// encodingHint is what to do about a .csv or .tsv that is not in the encoding
// it was read as, "" for any other failure.
func encodingHint(in importInput, err error) string {
	if in.format != dataload.JSONL && errors.Is(err, dataload.ErrEncoding) {
		return "Name the file's encoding with --encoding (windows-1252, utf-16le, ...)."
	}
	return ""
}

// readTruncate is --truncate-first and its --confirm, checked before
// connecting: TRUNCATE removes every row, so --confirm must repeat the table
// exactly as given (BLOCKED otherwise).
func readTruncate(inv *spec.Invocation) (bool, error) {
	truncate := inv.Values[optTruncateFirst].(bool)
	confirm, _ := inv.Values[optConfirm].(string)
	if !truncate {
		if inv.Given[optConfirm] {
			return false, usageError("--confirm accepts --truncate-first, which was not given", "")
		}
		return false, nil
	}
	table := inv.Args[0]
	if confirm != table {
		msg := "--truncate-first removes every row of " + table + " before the load"
		if inv.Given[optConfirm] {
			msg += fmt.Sprintf("; --confirm %q is not the table as given", confirm)
		}
		// Logged as the ddl gateClass would have checked.
		inv.Audit.Class = spec.ClassDDL
		return false, output.NewError(output.CodeBlocked, msg, "Add --confirm "+table+" to accept it.")
	}
	return true, nil
}

// planImport maps the file's columns onto object's (cols). A file column the
// table lacks, or two naming one column, is USAGE_ERROR.
func planImport(fileCols []string, cols []*pgmo.Column, object string) (*dataload.Plan, error) {
	p := &dataload.Plan{}
	named := map[*pgmo.Column]bool{}
	for _, name := range fileCols {
		i := slices.IndexFunc(cols, func(c *pgmo.Column) bool { return c.Name == name })
		if i < 0 {
			e := columnNotFound(name, cols, object)
			return nil, usageError(fmt.Sprintf("the file's column %s is not a column of %s", pgsql.QuoteIdent(name), object),
				e.Hint+" Remove the column from the file, or rename it.")
		}
		c := cols[i]
		if named[c] {
			return nil, usageError(fmt.Sprintf("the file names column %s twice", pgsql.QuoteIdent(name)), "")
		}
		named[c] = true
		p.Add(name, c, "")
	}
	if len(p.Load) == 0 {
		return nil, usageError("no column of the file can be loaded: each is one the server generates", "")
	}
	for _, c := range cols {
		if !named[c] {
			p.Defaults = append(p.Defaults, c)
		}
	}
	return p, nil
}

// planHeaderless maps a file without a header row onto object's columns (cols)
// by position: those named, or every column the server does not generate.
func planHeaderless(fileCols, named []string, cols []*pgmo.Column, object string) (*dataload.Plan, error) {
	into := slices.DeleteFunc(slices.Clone(cols), func(c *pgmo.Column) bool { return c.Generated != pgmo.GeneratedNone })
	if named != nil {
		var err error
		if into, err = matchColumns(named, cols, object); err != nil {
			return nil, err
		}
	}
	if len(fileCols) != len(into) {
		what := object + " takes"
		hint := "Name the columns the file's fields load into, in order, with --columns."
		if named != nil {
			what, hint = "--columns names", ""
		}
		return nil, usageError(fmt.Sprintf("the file has %d columns, and %s %d", len(fileCols), what, len(into)), hint)
	}
	p := &dataload.Plan{}
	for i, c := range into {
		p.Add(fileCols[i], c, "")
	}
	if len(p.Load) == 0 {
		return nil, usageError("no column of the file can be loaded: each is one the server generates", "")
	}
	for _, c := range cols {
		if !slices.Contains(into, c) {
			p.Defaults = append(p.Defaults, c)
		}
	}
	return p, nil
}

// mappingSet is set columns: the file's columns and what each loads into,
// then the table's columns left to their defaults.
func mappingSet(p *dataload.Plan) output.Set {
	set := output.Set{Name: "columns", Columns: []output.Column{
		{Name: "file_column", Nullable: true}, {Name: "column"}, {Name: "type"}, {Name: "action"},
	}}
	str := func(s string) *string { return &s }
	for _, ic := range p.Columns {
		action := "load"
		if ic.Skip != "" {
			action = "skipped (" + ic.Skip + ")"
		}
		set.Rows = append(set.Rows, []*string{str(ic.File), str(ic.Col.Name), str(ic.Col.Type), str(action)})
	}
	for _, c := range p.Defaults {
		set.Rows = append(set.Rows, []*string{nil, str(c.Name), str(c.Type), str("default")})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

// planWarnings are what the plan makes of the file that the caller may not
// expect: columns left out, and identity columns taking the file's values.
func planWarnings(p *dataload.Plan) []string {
	var skipped, out []string
	for _, ic := range p.Columns {
		if ic.Skip != "" {
			skipped = append(skipped, pgsql.QuoteIdent(ic.File)+" ("+ic.Skip+")")
		}
	}
	if len(skipped) > 0 {
		out = append(out, "Not loaded — the server writes these columns itself, so the file's values are ignored: "+
			strings.Join(skipped, ", ")+".")
	}
	if note := dataload.IdentityNote(p.Identities()); note != "" {
		out = append(out, note)
	}
	return out
}

func (d Deps) dataImport(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	in, err := readImportInput(inv)
	if err != nil {
		return nil, err
	}
	if in.path == "-" && inv.Values[connect.OptPasswordStdin].(bool) {
		return nil, usageError("--in-file - and --password-stdin both read stdin",
			"Pass the password another way (--password-env), or load from a file.")
	}
	truncate, err := readTruncate(inv)
	if err != nil {
		return nil, d.confirmRefusal(inv, err)
	}
	timeout, err := readTimeout(inv)
	if err != nil {
		return nil, err
	}
	class := spec.ClassWrite
	if truncate {
		class = spec.ClassDDL
	}
	res := &output.Result{}
	cfg, profile, err := d.gateClass(inv, res, class)
	if err != nil {
		return res, err
	}
	// The header is read before connecting: a file that is not one to load
	// never costs a connection.
	file, closer, err := openImportFile(inv, in)
	if err != nil {
		return res, err
	}
	defer closer.Close()

	t, sc, err := d.dial(ctx, inv, cfg, profile, false, res)
	if err != nil {
		return res, err
	}
	s := &dataSource{target: t, conn: sc, dbase: sc.Server.DatabaseRef(sc.Server.CurrentDatabase())}
	defer s.close()
	if err := s.resolve(ctx, inv.Args[0]); err != nil {
		return res, err
	}
	if s.kind != kindTable {
		return res, usageError(fmt.Sprintf("%s is a %s: data import loads a table", s.name(),
			strings.ReplaceAll(s.kind, "_", " ")), "Name the table behind it.")
	}
	table, err := s.dbase.TableByName(ctx, s.obj.Schema, s.obj.Name)
	if err != nil {
		return res, readError(err)
	}
	cols, err := table.Columns(ctx)
	if err != nil {
		return res, readError(err)
	}
	var plan *dataload.Plan
	if in.options.NoHeader {
		plan, err = planHeaderless(file.Columns(), in.columns, cols, s.name())
	} else {
		plan, err = planImport(file.Columns(), cols, s.name())
	}
	if err != nil {
		return res, err
	}
	names := slicex.Map(plan.Columns, func(ic dataload.Column) string { return ic.Col.Name })
	cc, err := s.dbase.CopyColumns(ctx, pgmo.CopyTarget{Schema: s.obj.Schema, Table: s.obj.Name, Columns: names})
	if err != nil {
		return res, readError(err)
	}
	dataload.SetJSONColumns(file, dataload.JSONColumns(cc))
	res.Warnings = append(res.Warnings, planWarnings(plan)...)
	res.Sets = []output.Set{mappingSet(plan)}
	format := in.format
	dry := dryRun(inv)
	rowsField := output.Field{Key: "rows", Value: "0"}
	res.Fields = append(s.fields(),
		output.Field{Key: "inFile", Value: in.path},
		output.Field{Key: "format", Value: string(format)},
		output.Field{Key: "truncateFirst", Value: strconv.FormatBool(truncate)})
	finish := func() {
		res.Fields = append(res.Fields, rowsField, output.Field{Key: "dryRun", Value: strconv.FormatBool(dry)})
	}

	money := dataload.MoneyColumns(cc)
	read := &dataload.Rows{Money: slicex.Map(plan.Load, func(fi int) bool { return money[fi] })}
	rows := read.Read(plan, file)
	warnFile := func() {
		if dataload.CutShort(file) {
			res.Warnings = append(res.Warnings, "The file has no _summary line, which pgms writes last: "+
				"if pgms wrote it, it was cut short and rows are missing.")
		}
		if note := dataload.OneColumnNote(format, len(file.Columns()), read.EmptyCells); note != "" {
			res.Warnings = append(res.Warnings, note)
		}
	}
	truncateTable := func(ctx context.Context) error { return table.Truncate(ctx, pgmo.TruncateOptions{}) }
	target := pgmo.CopyTarget{Schema: s.obj.Schema, Table: s.obj.Name, Columns: plan.LoadColumns()}

	if dry {
		var sql string
		if truncate {
			sctx, script := pgmo.WithScript(ctx)
			if err := truncateTable(sctx); err != nil {
				finish()
				return res, writeError(err)
			}
			sql = script.String()
		}
		for _, err := range rows {
			if err != nil {
				finish()
				return res, importLoadError(in, err, read.Lines, target)
			}
		}
		rowsField.Value = strconv.FormatInt(read.Count, 10)
		finish()
		// pgmo scripts no COPY: its rows are a data stream. These are the
		// statements sent, in one transaction.
		quoted := slicex.Map(target.Columns, pgsql.QuoteIdent)
		sql += "SET LOCAL lc_monetary = 'C';\nCOPY " + s.name() + " (" + strings.Join(quoted, ", ") + ") FROM STDIN;\n"
		res.Fields = append(res.Fields, output.Field{Key: "sql", Value: sql, Verbatim: true})
		warnFile()
		return res, nil
	}

	rctx, cancel := withTimeout(ctx, timeout)
	defer cancel()
	var n int64
	load := func(ctx context.Context) error {
		if truncate {
			if err := truncateTable(ctx); err != nil {
				return err
			}
		}
		if err := dataload.UseFileSettings(ctx, s.conn.Server); err != nil {
			return err
		}
		var err error
		n, err = s.dbase.CopyFrom(ctx, target, rows)
		return err
	}
	if err := s.conn.Server.InTransaction(rctx, load); err != nil {
		finish()
		if ctx.Err() == nil && errors.Is(rctx.Err(), context.DeadlineExceeded) {
			return res, loadTimeoutError(timeout)
		}
		return res, importLoadError(in, err, read.Lines, target)
	}
	rowsField.Value = strconv.FormatInt(n, 10)
	finish()
	warnFile()
	return res, nil
}

const nothingLoaded = "Nothing was loaded: the load is all or nothing."

// importLoadError is a failed load's answer. A file or value fault is
// USAGE_ERROR naming the file's line and column; any other server error maps
// as a write's, its hint naming the line when the server named the row.
// Nothing was loaded, or truncated, either way.
func importLoadError(in importInput, err error, lines dataload.RowLines, target pgmo.CopyTarget) *output.Error {
	at, value, ok := dataload.Fault(err, target.Table, lines)
	if ok && value {
		return usageError(fmt.Sprintf("--in-file %s: %v", in.path, at),
			cmp.Or(encodingHint(in, at), "Fix the file and run again.")+" "+nothingLoaded)
	}
	e := writeError(err)
	hint := nothingLoaded
	switch {
	case e.Code == output.CodePermissionDenied:
		e.Hint = "A load needs INSERT on the columns loaded, and --truncate-first TRUNCATE on " +
			pgsql.QualifiedName(target.Schema, target.Table) + "."
	case ok:
		hint = fmt.Sprintf("The row is at line %d of the file. %s", at.Line, hint)
	}
	e.Hint = strings.TrimSpace(e.Hint + " " + hint)
	return e
}

func loadTimeoutError(d time.Duration) *output.Error {
	return output.NewError(output.CodeTimeout,
		fmt.Sprintf("the load ran longer than --timeout %d s and was cancelled; nothing was loaded", int(d/time.Second)),
		"Raise --timeout (0 is no limit).")
}
