package impact

import "encoding/json"

// JSONVersion is the version of the JSON document: fields are added under
// it, and it changes when one is removed or changes meaning.
const JSONVersion = 1

// severityNames are the severities as --fail-on and the JSON name them.
var severityNames = map[Severity]string{SeverityLow: "low", SeverityUnknown: "unknown", SeverityWarning: "warning", SeverityCritical: "critical"}

type jsonReport struct {
	Version int `json:"version"`
	// Worst is the most urgent severity of a change (see Worst), "" when
	// nothing is at risk.
	Worst string `json:"worst,omitempty"`
	Report
	AtRisk []jsonTable `json:"atRisk"`
}

// jsonTable is a table at risk with its severity (see TableSeverity), as
// the report's ledger marks it.
type jsonTable struct {
	Table
	Severity string       `json:"severity"`
	Columns  []jsonColumn `json:"columns"`
}

// jsonColumn is a dropped or retyped column with its severity (see
// ImpactSeverity).
type jsonColumn struct {
	Column
	Severity string       `json:"severity"`
	Readers  []jsonReader `json:"readers"`
	// OpenReaders is how many tables and consumers are still to look at (see
	// OpenReaderTables): fewer than the entries of Readers when a table reads
	// the column into several of its own.
	OpenReaders int `json:"openReaders"`
}

// jsonReader is a reader, saying of an external consumer whether the change
// likely breaks it (see BreaksConsumer): its warning alone doesn't.
type jsonReader struct {
	Reader
	BreaksConsumer bool `json:"breaksConsumer,omitempty"`
}

func jsonReaders(change ColumnChange, readers []Reader) []jsonReader {
	out := make([]jsonReader, len(readers))
	for i, r := range readers {
		out[i] = jsonReader{Reader: r, BreaksConsumer: BreaksConsumer(change, r)}
	}
	return out
}

// JSON is the report for scripts: a document of JSONVersion with the
// report's fields, each table at risk and its columns with a severity, and
// its lists empty rather than null.
func JSON(r *Report) ([]byte, error) {
	out := jsonReport{Version: JSONVersion, Report: *r, AtRisk: []jsonTable{}}
	if worst, found := Worst(r); found {
		out.Worst = severityNames[worst]
	}
	for _, t := range r.AtRisk {
		jt := jsonTable{Table: t, Severity: severityNames[TableSeverity(t)], Columns: []jsonColumn{}}
		for _, c := range t.Columns {
			jt.Columns = append(jt.Columns, jsonColumn{Column: c, Severity: severityNames[ImpactSeverity(c.Change, c.Readers, c.ReadersError)],
				Readers: jsonReaders(c.Change, c.Readers), OpenReaders: OpenReaderTables(c.Readers)})
		}
		out.AtRisk = append(out.AtRisk, jt)
	}
	for _, l := range []*[]Table{&out.Safe, &out.New} {
		if *l == nil {
			*l = []Table{}
		}
	}
	if out.Unchecked == nil {
		out.Unchecked = []Unchecked{}
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
