package warehouse

import (
	"strings"
	"unicode"
)

// readKeywords start a statement that changes nothing: its type is SELECT.
var readKeywords = map[string]bool{
	"SELECT": true, "WITH": true, "VALUES": true, "TABLE": true, "FROM": true,
	"SHOW": true, "DESCRIBE": true, "DESC": true, "EXPLAIN": true, "LIST": true,
}

// objectSkip are the words between CREATE, ALTER or DROP and what it acts
// on: CREATE OR REPLACE TEMPORARY VIEW is CREATE_VIEW.
var objectSkip = map[string]bool{
	"OR": true, "REPLACE": true, "TEMP": true, "TEMPORARY": true, "GLOBAL": true,
	"IF": true, "NOT": true, "EXISTS": true, "EXTERNAL": true, "STREAMING": true,
}

// StatementType guesses a statement's type from its first words, as
// BigQuery names types (SELECT, INSERT, CREATE_TABLE, DROP_VIEW), for a
// warehouse with no dry run to say it. A statement that reads only is
// SELECT; one with no words is "".
func StatementType(sql string) string {
	words := leadingWords(sql, 6)
	if len(words) == 0 {
		return ""
	}
	first := words[0]
	switch {
	case readKeywords[first]:
		return "SELECT"
	case first == "CREATE" || first == "ALTER" || first == "DROP" || first == "REPLACE":
		if first == "REPLACE" { // REPLACE TABLE is Databricks' CREATE OR REPLACE
			first = "CREATE"
		}
		for _, w := range words[1:] {
			if !objectSkip[w] {
				if w == "MATERIALIZED" {
					w = "MATERIALIZED_VIEW"
				}
				return first + "_" + w
			}
		}
	}
	return first
}

// leadingWords are the first n words of sql in upper case, after its
// comments and any opening parentheses.
func leadingWords(sql string, n int) []string {
	var out []string
	s := sql
	for len(out) < n {
		s = strings.TrimLeftFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '(' })
		switch {
		case s == "":
			return out
		case strings.HasPrefix(s, "--"):
			_, rest, ok := strings.Cut(s, "\n")
			if !ok {
				return out
			}
			s = rest
			continue
		case strings.HasPrefix(s, "/*"):
			_, rest, ok := strings.Cut(s[2:], "*/")
			if !ok {
				return out
			}
			s = rest
			continue
		}
		end := strings.IndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && r != '_' })
		if end == 0 {
			return out
		}
		if end < 0 {
			end = len(s)
		}
		out = append(out, strings.ToUpper(s[:end]))
		s = s[end:]
	}
	return out
}

// SplitSQLStatements splits a SQL script into non-empty top-level statements
// separated by semicolons, ignoring semicolons inside comments, quoted
// strings/identifiers, dollar-quoted strings, and SQL Scripting BEGIN...END
// compound blocks.
func SplitSQLStatements(sql string) []string {
	var out []string
	start := 0
	hasCode := false
	beginDepth := 0
	caseDepth := 0
	var prevByte byte
	prevWord := ""
	n := len(sql)

	isIdentChar := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
	}
	readWord := func(pos int) (string, int) {
		end := pos
		for end < n && isIdentChar(sql[end]) {
			end++
		}
		return strings.ToUpper(sql[pos:end]), end
	}
	skipWS := func(pos int) int {
		for pos < n && (sql[pos] == ' ' || sql[pos] == '\t' || sql[pos] == '\n' || sql[pos] == '\r') {
			pos++
		}
		return pos
	}

	for i := 0; i < n; {
		c := sql[i]
		// Line comment --
		if c == '-' && i+1 < n && sql[i+1] == '-' {
			i += 2
			for i < n && sql[i] != '\n' {
				i++
			}
			continue
		}
		// Block comment /* ... */
		if c == '/' && i+1 < n && sql[i+1] == '*' {
			i += 2
			for i+1 < n && !(sql[i] == '*' && sql[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			continue
		}
		// Whitespace
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		// Single or double quoted literal/identifier
		if c == '\'' || c == '"' {
			hasCode = true
			prevByte, prevWord = c, ""
			q := c
			i++
			for i < n {
				if sql[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if sql[i] == q {
					if i+1 < n && sql[i+1] == q {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		// Backtick identifier
		if c == '`' {
			hasCode = true
			prevByte, prevWord = c, ""
			i++
			for i < n {
				if sql[i] == '`' {
					if i+1 < n && sql[i+1] == '`' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		// Dollar-quoted string ($tag$...$tag$ or $$...$$)
		if c == '$' {
			j := i + 1
			for j < n && isIdentChar(sql[j]) {
				j++
			}
			if j < n && sql[j] == '$' {
				hasCode = true
				prevByte, prevWord = '$', ""
				tag := sql[i : j+1]
				i = j + 1
				if end := strings.Index(sql[i:], tag); end >= 0 {
					i += end + len(tag)
				} else {
					i = n
				}
				continue
			}
		}
		// Semicolon at top level
		if c == ';' && beginDepth == 0 {
			if hasCode {
				if s := strings.TrimSpace(sql[start:i]); s != "" {
					out = append(out, s)
				}
			}
			i++
			start = i
			hasCode = false
			prevByte, prevWord = ';', ""
			continue
		}
		// Track SQL Scripting BEGIN ... END blocks (and nested CASE ... END inside them).
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
			wasCode := hasCode
			hasCode = true
			word, next := readWord(i)
			i = next
			if prevByte != '.' && prevWord != "AS" {
				switch word {
				case "BEGIN":
					if !wasCode || prevByte == ':' || prevByte == ';' ||
						prevWord == "THEN" || prevWord == "ELSE" || prevWord == "DO" ||
						prevWord == "BEGIN" || prevWord == "ATOMIC" {
						beginDepth++
					}
				case "CASE":
					if beginDepth > 0 {
						caseDepth++
					}
				case "END":
					if beginDepth > 0 {
						after := skipWS(i)
						if after < n && ((sql[after] >= 'a' && sql[after] <= 'z') || (sql[after] >= 'A' && sql[after] <= 'Z')) {
							kw, kwEnd := readWord(after)
							switch kw {
							case "IF", "LOOP", "WHILE", "FOR", "REPEAT":
								i = kwEnd
								prevByte, prevWord = 0, kw
								continue
							case "CASE":
								i = kwEnd
								if caseDepth > 0 {
									caseDepth--
								}
								prevByte, prevWord = 0, kw
								continue
							}
						}
						if caseDepth > 0 {
							caseDepth--
						} else {
							beginDepth--
						}
					}
				}
			}
			prevByte, prevWord = 0, word
			continue
		}
		hasCode = true
		prevByte, prevWord = c, ""
		i++
	}
	if hasCode {
		if s := strings.TrimSpace(sql[start:]); s != "" {
			out = append(out, s)
		}
	}
	return out
}
