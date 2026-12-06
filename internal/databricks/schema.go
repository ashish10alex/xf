package databricks

import (
	"encoding/json"
	"strings"

	"github.com/ashish10alex/xf/internal/warehouse"
)

// enrichColumn populates nested Fields on a Databricks/Spark STRUCT or
// ARRAY<STRUCT> column while preserving col.Type as the Spark SQL type text.
// When Unity Catalog's type_json is present, it is preferred because it carries
// exact field nullability and nested comments; otherwise col.Type is parsed.
func enrichColumn(col warehouse.Column, typeJSON string) warehouse.Column {
	if typeJSON != "" {
		if fields, ok := parseSparkTypeJSON(typeJSON); ok {
			col.Fields = fields
			return col
		}
	}
	if fields, ok := parseSparkTypeText(col.Type); ok {
		col.Fields = fields
	}
	return col
}

// sparkStructField mirrors Spark SQL's StructField JSON encoding used by
// Unity Catalog's column type_json field.
type sparkStructField struct {
	Name     string          `json:"name"`
	Type     json.RawMessage `json:"type"`
	Nullable *bool           `json:"nullable"`
	Metadata map[string]any  `json:"metadata"`
}

func parseSparkTypeJSON(raw string) ([]warehouse.Column, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw[0] != '{' {
		return nil, false
	}
	var field sparkStructField
	if err := json.Unmarshal([]byte(raw), &field); err != nil {
		return nil, false
	}
	// Unity Catalog encodes either the StructField ({"name":..., "type":...})
	// or a bare complex DataType ({"type":"struct","fields":[...]}).
	if len(field.Type) > 0 && field.Name != "" {
		_, fields := parseSparkJSONDataType(field.Type)
		return fields, len(fields) > 0
	}
	_, fields := parseSparkJSONDataType(json.RawMessage(raw))
	return fields, len(fields) > 0
}

func parseSparkJSONDataType(raw json.RawMessage) (string, []warehouse.Column) {
	if len(raw) == 0 {
		return "", nil
	}
	var scalar string
	if json.Unmarshal(raw, &scalar) == nil {
		return canonicalSparkJSONScalar(scalar), nil
	}
	var obj struct {
		Type        string             `json:"type"`
		Fields      []sparkStructField `json:"fields"`
		ElementType json.RawMessage    `json:"elementType"`
		KeyType     json.RawMessage    `json:"keyType"`
		ValueType   json.RawMessage    `json:"valueType"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return "", nil
	}
	switch strings.ToLower(obj.Type) {
	case "struct":
		cols := make([]warehouse.Column, 0, len(obj.Fields))
		parts := make([]string, 0, len(obj.Fields))
		for _, f := range obj.Fields {
			if f.Name == "" {
				continue
			}
			typ, nested := parseSparkJSONDataType(f.Type)
			desc, _ := f.Metadata["comment"].(string)
			cols = append(cols, warehouse.Column{
				Name:        f.Name,
				Type:        typ,
				Description: desc,
				Required:    f.Nullable != nil && !*f.Nullable,
				Fields:      nested,
			})
			parts = append(parts, f.Name+":"+typ)
		}
		return "struct<" + strings.Join(parts, ",") + ">", cols
	case "array":
		elemTyp, elemFields := parseSparkJSONDataType(obj.ElementType)
		// Match parseSparkTypeText: only promote Fields for direct
		// array<struct<...>>, not array<array<struct<...>>>, so Unity Catalog
		// type_json and DESCRIBE QUERY type_text produce identical shapes.
		if !strings.HasPrefix(strings.ToLower(elemTyp), "struct<") {
			elemFields = nil
		}
		return "array<" + elemTyp + ">", elemFields
	case "map":
		kt, _ := parseSparkJSONDataType(obj.KeyType)
		vt, _ := parseSparkJSONDataType(obj.ValueType)
		return "map<" + kt + "," + vt + ">", nil
	default:
		return canonicalSparkJSONScalar(obj.Type), nil
	}
}

func canonicalSparkJSONScalar(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "long":
		return "bigint"
	case "integer":
		return "int"
	case "short":
		return "smallint"
	case "byte":
		return "tinyint"
	default:
		return s
	}
}

// parseSparkTypeText parses Spark SQL STRUCT<...> or ARRAY<STRUCT<...>> type
// strings (from DESCRIBE QUERY, statement manifests, or UC type_text) into
// nested warehouse.Columns.
func parseSparkTypeText(typ string) ([]warehouse.Column, bool) {
	s := strings.TrimSpace(typ)
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "struct<") && strings.HasSuffix(s, ">"):
		return parseSparkStructBody(s[7 : len(s)-1])
	case strings.HasPrefix(lower, "array<") && strings.HasSuffix(s, ">"):
		inner := strings.TrimSpace(s[6 : len(s)-1])
		if strings.HasPrefix(strings.ToLower(inner), "struct<") && strings.HasSuffix(inner, ">") {
			return parseSparkStructBody(inner[7 : len(inner)-1])
		}
	}
	return nil, false
}

func parseSparkStructBody(inner string) ([]warehouse.Column, bool) {
	if strings.TrimSpace(inner) == "" {
		return nil, false
	}
	parts := splitTopLevelSpark(inner, ',')
	cols := make([]warehouse.Column, 0, len(parts))
	for _, p := range parts {
		name, rest, ok := splitTopLevelSparkColon(p)
		if !ok {
			return nil, false
		}
		name = strings.Trim(strings.TrimSpace(name), "`")
		if name == "" {
			return nil, false
		}
		typ, required, desc := parseSparkFieldType(rest)
		col := warehouse.Column{
			Name:        name,
			Type:        typ,
			Required:    required,
			Description: desc,
		}
		if nested, ok := parseSparkTypeText(typ); ok {
			col.Fields = nested
		}
		cols = append(cols, col)
	}
	return cols, len(cols) > 0
}

// parseSparkFieldType strips trailing NOT NULL / NULL / COMMENT '...' clauses
// from a Spark STRUCT field definition, returning the clean type, required
// flag, and unquoted comment text.
func parseSparkFieldType(raw string) (typ string, required bool, comment string) {
	s := strings.TrimSpace(raw)
	for {
		if idx, text, ok := trailingSparkFieldComment(s); ok {
			if comment == "" {
				comment = text
			}
			s = strings.TrimSpace(s[:idx])
			continue
		}
		upper := strings.ToUpper(s)
		if strings.HasSuffix(upper, " NOT NULL") {
			required = true
			s = strings.TrimSpace(s[:len(s)-len(" NOT NULL")])
			continue
		}
		if strings.HasSuffix(upper, " NULL") {
			s = strings.TrimSpace(s[:len(s)-len(" NULL")])
			continue
		}
		break
	}
	return s, required, comment
}

func trailingSparkFieldComment(s string) (idx int, comment string, ok bool) {
	if len(s) < 2 {
		return -1, "", false
	}
	q := s[len(s)-1]
	if q != '\'' && q != '"' {
		return -1, "", false
	}
	i := len(s) - 2
	for i >= 0 {
		if s[i] == q {
			bs := 0
			for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
				bs++
			}
			if bs%2 == 0 {
				break
			}
		}
		i--
	}
	if i <= 0 {
		return -1, "", false
	}
	before := strings.TrimRight(s[:i], " \t\r\n")
	if len(before) >= len("COMMENT") && strings.EqualFold(before[len(before)-len("COMMENT"):], "COMMENT") {
		pos := len(before) - len("COMMENT")
		if pos == 0 || before[pos-1] == ' ' || before[pos-1] == '\t' || before[pos-1] == '>' || before[pos-1] == ')' {
			text := s[i+1 : len(s)-1]
			text = strings.ReplaceAll(text, `\`+string(q), string(q))
			text = strings.ReplaceAll(text, `\\`, `\`)
			return pos, text, true
		}
	}
	return -1, "", false
}

func splitTopLevelSpark(s string, sep byte) []string {
	var out []string
	depth, paren := 0, 0
	start := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			}
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case sep:
			if depth == 0 && paren == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func splitTopLevelSparkColon(s string) (left, right string, ok bool) {
	depth, paren := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			}
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case ':':
			if depth == 0 && paren == 0 {
				return s[:i], s[i+1:], true
			}
		}
	}
	return "", "", false
}
