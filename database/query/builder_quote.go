package query

import (
	"fmt"
	"strings"
)

// identifierQuoteChar returns the character this dialect uses to quote
// identifiers: '`' on MySQL, '"' everywhere else.
func (b *Builder) identifierQuoteChar() byte {
	if b.query.driver != nil && b.query.driver.Dialect() == "mysql" {
		return '`'
	}
	return '"'
}

// quoteIdentifier wraps an identifier in the appropriate quotes for the dialect.
func (b *Builder) quoteIdentifier(name string) string {
	if b.query.driver == nil || name == "*" || name == "" {
		return name
	}

	dialect := b.query.driver.Dialect()
	quoteChar := string(b.identifierQuoteChar())

	// aztablessql parser only accepts [A-Za-z0-9_]+ identifiers — no quotes.
	if dialect == "aztables" {
		return name
	}

	// For Oracle, uppercase identifiers to match default behavior
	// Oracle stores unquoted identifiers in uppercase
	// Do this BEFORE the quoted check to ensure even explicitly quoted identifiers are uppercased
	if dialect == "oracle" {
		name = strings.ToUpper(name)
	}

	// If already quoted, pass through — but only when the name is a
	// complete quoted identifier whose inner text holds no unescaped
	// quote characters. A string that merely starts and ends with a
	// quote (e.g. `"a" = 1, "b"`) is a crafted fragment, not an
	// identifier, and falls through to be quoted as a whole.
	if isSafelyPreQuoted(name, b.identifierQuoteChar()) {
		return name
	}

	// Handle dotted names (e.g., table.column)
	if strings.Contains(name, ".") {
		parts := strings.Split(name, ".")
		for i, part := range parts {
			parts[i] = b.quoteIdentifier(part)
		}
		return strings.Join(parts, ".")
	}

	// Handle " AS " alias (case insensitive)
	upperName := strings.ToUpper(name)
	if idx := strings.Index(upperName, " AS "); idx != -1 {
		identifier := strings.TrimSpace(name[:idx])
		alias := strings.TrimSpace(name[idx+4:])
		return fmt.Sprintf("%s AS %s", b.quoteIdentifier(identifier), b.quoteIdentifier(alias))
	}

	// Handle space alias (e.g., "users u")
	if idx := strings.Index(name, " "); idx != -1 {
		identifier := strings.TrimSpace(name[:idx])
		alias := strings.TrimSpace(name[idx+1:])
		return fmt.Sprintf("%s %s", b.quoteIdentifier(identifier), b.quoteIdentifier(alias))
	}

	escaped := strings.ReplaceAll(name, quoteChar, quoteChar+quoteChar)
	return fmt.Sprintf("%s%s%s", quoteChar, escaped, quoteChar)
}

// shouldQuoteWhereColumn decides whether a column-like token found before a
// WHERE operator should be quoted. Simple identifiers (including reserved
// keywords such as "group") are quoted. Dotted references ("users.id") pass
// through unquoted unless one of their parts is a reserved keyword
// ("orders.group"), in which case the whole reference is quoted.
func shouldQuoteWhereColumn(colName string) bool {
	if !strings.Contains(colName, ".") {
		return isTableIdentifier(colName)
	}
	for _, part := range strings.Split(colName, ".") {
		if isTableIdentifier(part) && !isSimpleIdentifier(part) {
			return true
		}
	}
	return false
}

func indexASCIIFold(text, pattern string, start int) int {
	for i := start; i+len(pattern) <= len(text); i++ {
		matched := true
		for j := 0; j < len(pattern); j++ {
			if lowerASCIIByte(text[i+j]) != lowerASCIIByte(pattern[j]) {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

func lowerASCIIByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// quoteWhereIdentifiers quotes column names in WHERE clauses.
// It uses a conservative approach that only quotes valid column
// references to avoid breaking complex expressions, function calls,
// or subqueries. Reserved SQL keywords used as column names (e.g. a
// column named "group") are quoted too — a real keyword can never
// legally appear immediately before a comparison operator.
func (b *Builder) quoteWhereIdentifiers(query string) string {

	// Collect all replacements first, then apply them in reverse order
	type replacement struct {
		start int
		end   int
		value string
	}
	var replacements []replacement

	// Tokenize the query to identify potential column names
	// We look for simple identifiers that appear before operators
	// Only use operators with leading space to avoid matching inside quoted identifiers
	// Longest operators first so e.g. " NOT IN " claims its span before
	// " IN " can match inside it (which would quote the keyword NOT).
	operators := []string{" != ", " <> ", " >= ", " <= ", " NOT BETWEEN ", " NOT LIKE ", " NOT IN ", " IS NOT ", " BETWEEN ", " LIKE ", " IN ", " IS ", " = ", " > ", " < "}

	// claimed spans of already-matched operators; shorter operators must not
	// match inside a longer operator (e.g. " IN " inside " NOT IN ")
	var claimed [][2]int

	for _, op := range operators {
		start := 0
		for {
			idx := indexASCIIFold(query, op, start)
			if idx == -1 {
				break
			}

			// Skip matches that overlap an already-claimed operator span
			overlaps := false
			for _, c := range claimed {
				if idx < c[1] && idx+len(op) > c[0] {
					overlaps = true
					break
				}
			}
			if overlaps {
				start = idx + len(op)
				continue
			}
			claimed = append(claimed, [2]int{idx, idx + len(op)})

			// Get text before operator
			beforeOp := query[:idx]
			trimmed := strings.TrimSpace(beforeOp)

			// Get last word (potential column name)
			lastSpace := strings.LastIndex(trimmed, " ")
			var colName string
			if lastSpace == -1 {
				colName = trimmed
			} else {
				colName = trimmed[lastSpace+1:]
			}

			// Only quote if it's a simple identifier:
			// - Not already quoted
			// - Contains only alphanumeric characters and underscores
			// - Doesn't contain dots (table.column references are left
			//   untouched — quoteIdentifier handles them separately)
			// - Doesn't contain parentheses (function calls)
			// - Doesn't start with a number
			// Reserved words like "group" or "order" ARE quoted here —
			// they are legitimate column names once quoted.
			if colName != "" &&
				!strings.HasPrefix(colName, "\"") && !strings.HasPrefix(colName, "`") &&
				shouldQuoteWhereColumn(colName) {
				quotedCol := b.quoteIdentifier(colName)
				// Find the last occurrence of colName in beforeOp
				colIdx := strings.LastIndex(beforeOp, colName)
				if colIdx != -1 {
					replacements = append(replacements, replacement{
						start: colIdx,
						end:   colIdx + len(colName),
						value: quotedCol,
					})
				}
			}
			start = idx + len(op)
		}
	}

	// Sort replacements by start position descending
	for i := 0; i < len(replacements); i++ {
		for j := i + 1; j < len(replacements); j++ {
			if replacements[i].start < replacements[j].start {
				replacements[i], replacements[j] = replacements[j], replacements[i]
			}
		}
	}

	// Apply replacements from end to start
	result := query
	for _, r := range replacements {
		result = result[:r.start] + r.value + result[r.end:]
	}

	return result
}

// quoteAggregateColumn quotes the aggregate column when it is a plain
// identifier (e.g. a reserved word like "group"), leaving "*", numeric
// literals like "1", and raw expressions untouched.
func (b *Builder) quoteAggregateColumn() string {
	if isTableIdentifier(b.query.aggregateCol) {
		return b.quoteIdentifier(b.query.aggregateCol)
	}
	return b.query.aggregateCol
}

// stripTableAliasAS removes the AS keyword from table aliases for Oracle.
// Oracle doesn't support the AS keyword for table aliases (e.g., "users AS u" should be "users u").
// This function only strips AS from table aliases, not from column aliases in ON conditions or SELECT clauses.
func (b *Builder) stripTableAliasAS(name string) string {
	upperName := strings.ToUpper(name)

	// SQL keywords that indicate we've moved past the table alias part
	// If AS appears after these keywords, it's a column alias, not a table alias
	afterTableKeywords := []string{" ON ", " WHERE ", " JOIN ", " LEFT JOIN ", " RIGHT JOIN ", " CROSS JOIN ", " INNER JOIN "}

	// Find the first occurrence of AS
	asIdx := strings.Index(upperName, " AS ")
	if asIdx == -1 {
		return name
	}

	// Check if this AS appears after any of the keywords that indicate column alias context
	for _, keyword := range afterTableKeywords {
		keywordIdx := strings.Index(upperName, keyword)
		if keywordIdx != -1 && keywordIdx < asIdx {
			// AS appears after a keyword like ON, so it's a column alias - don't strip
			return name
		}
	}

	// Check if the identifier part is quoted (e.g., "my AS table" AS alias)
	// If quoted, don't strip to avoid breaking unusual table names
	identifier := strings.TrimSpace(name[:asIdx])
	if (strings.HasPrefix(identifier, "\"") && strings.HasSuffix(identifier, "\"")) ||
		(strings.HasPrefix(identifier, "`") && strings.HasSuffix(identifier, "`")) {
		return name
	}

	// This is a table alias, strip the AS keyword
	alias := strings.TrimSpace(name[asIdx+4:])
	return fmt.Sprintf("%s %s", identifier, alias)
}
