package query

import (
	"strings"
	"unicode/utf8"

	"github.com/dracory/neat/database/driver"
)

type questionMarkPlaceholderDriver struct {
	driver.Driver
}

func (d questionMarkPlaceholderDriver) Placeholder(int) string {
	return "?"
}

// buildEmbeddedSelect compiles a nested SELECT with question-mark placeholders
// while preserving the dialect's other behavior. The outer compiler can then
// number every embedded placeholder in final SQL order for numbered dialects.
func buildEmbeddedSelect(q *Query) (string, []any) {
	originalDriver := q.driver
	if originalDriver != nil {
		q.driver = questionMarkPlaceholderDriver{Driver: originalDriver}
	}
	defer func() { q.driver = originalDriver }()
	return NewBuilder(q).BuildSelect()
}

func scanDialect(q *Query) string {
	if q == nil || q.driver == nil {
		return ""
	}
	return q.driver.Dialect()
}

// replaceQuestionMarkPlaceholders replaces question-mark placeholders with
// dialect-specific placeholders while skipping question marks inside string
// literals, quoted identifiers, comments, and dialect-specific quoted forms.
// It returns the rewritten SQL and the next placeholder index.
func replaceQuestionMarkPlaceholders(sqlText string, placeholderFunc func(int) string, startIndex int, dialect string) (string, int) {
	positions := findQuestionMarkPlaceholders(sqlText, dialect)
	if len(positions) == 0 {
		return sqlText, startIndex
	}

	var out strings.Builder
	out.Grow(len(sqlText) + len(positions)*3)
	last := 0
	for i, position := range positions {
		out.WriteString(sqlText[last:position])
		out.WriteString(placeholderFunc(startIndex + i))
		last = position + 1
	}
	out.WriteString(sqlText[last:])
	return out.String(), startIndex + len(positions)
}

// findQuestionMarkPlaceholders returns positions of question marks that are
// outside quoted text and comments. The dialect controls square-bracket
// identifiers, nested comments, Oracle alternative quoting, and PostgreSQL
// dollar quoting.
func findQuestionMarkPlaceholders(sqlText, dialect string) []int {
	var positions []int
	for i := 0; i < len(sqlText); {
		if isLineCommentStart(sqlText, i) {
			i = skipLineComment(sqlText, i)
			continue
		}
		if isBlockCommentStart(sqlText, i) {
			i = skipBlockComment(sqlText, i, dialect)
			continue
		}
		if dialect == "oracle" {
			if end, ok := oracleQQuoteEnd(sqlText, i); ok {
				i = end
				continue
			}
		}
		if isQuotedSQLOpen(sqlText[i], dialect) {
			i = skipQuotedSQL(sqlText, i, dialect)
			continue
		}
		if dialect == "postgres" && sqlText[i] == '$' {
			if tag, ok := dollarQuoteTagAt(sqlText, i); ok {
				i = skipDollarQuotedSQL(sqlText, i, tag)
				continue
			}
		}

		if sqlText[i] == '?' {
			if dialect != "postgres" || !isPostgresJSONQuestionOperator(sqlText, i) {
				positions = append(positions, i)
			}
		}
		i++
	}
	return positions
}

func isLineCommentStart(sqlText string, i int) bool {
	return sqlText[i] == '-' && i+1 < len(sqlText) && sqlText[i+1] == '-'
}

func skipLineComment(sqlText string, start int) int {
	for i := start; i < len(sqlText); i++ {
		if sqlText[i] == '\n' {
			return i + 1
		}
	}
	return len(sqlText)
}

func isBlockCommentStart(sqlText string, i int) bool {
	return sqlText[i] == '/' && i+1 < len(sqlText) && sqlText[i+1] == '*'
}

func skipBlockComment(sqlText string, start int, dialect string) int {
	nested := dialect == "postgres" || dialect == "sqlserver"
	depth := 1
	for i := start + 2; i < len(sqlText); {
		if nested && i+1 < len(sqlText) && sqlText[i] == '/' && sqlText[i+1] == '*' {
			depth++
			i += 2
			continue
		}
		if sqlText[i] == '*' && i+1 < len(sqlText) && sqlText[i+1] == '/' {
			depth--
			i += 2
			if depth == 0 {
				return i
			}
			continue
		}
		i++
	}
	return len(sqlText)
}

func isQuotedSQLOpen(c byte, dialect string) bool {
	if c == '\'' || c == '"' || c == '`' {
		return true
	}
	return c == '[' && (dialect == "sqlserver" || dialect == "sqlite" || dialect == "turso" || dialect == "array")
}

func skipQuotedSQL(sqlText string, start int, dialect string) int {
	open := sqlText[start]
	close := open
	if open == '[' {
		close = ']'
	}

	backslashEscapes := dialect == "mysql" && (open == '\'' || open == '"')
	if open == '\'' && start > 0 && (sqlText[start-1] == 'E' || sqlText[start-1] == 'e') {
		backslashEscapes = start == 1 || !isIdentifierByte(sqlText[start-2])
	}

	for i := start + 1; i < len(sqlText); {
		current := sqlText[i]
		i++

		if backslashEscapes && current == '\\' && i < len(sqlText) {
			i++
			continue
		}

		if current == close {
			// SQL escapes quote characters inside quoted text by doubling them.
			if i < len(sqlText) && sqlText[i] == close {
				i++
				continue
			}
			return i
		}
	}
	return len(sqlText)
}

// PostgreSQL uses bare ? as a JSONB key-existence operator, while this builder
// also uses ? as its bind-marker convention. A bare ? in unambiguous infix
// operand position is an operator; ?| and ?& are lexed by PostgreSQL as
// operators whenever written without intervening whitespace.
func isPostgresJSONQuestionOperator(sqlText string, position int) bool {
	if position+1 < len(sqlText) && (sqlText[position+1] == '|' || sqlText[position+1] == '&') {
		return true
	}
	return isPostgresOperandEnd(sqlText, position) && isPostgresOperandStart(sqlText, position+1)
}

func isPostgresOperandEnd(sqlText string, position int) bool {
	previous := position - 1
	for previous >= 0 && isSQLSpace(sqlText[previous]) {
		previous--
	}
	if previous < 0 {
		return false
	}
	if sqlText[previous] == ')' || sqlText[previous] == ']' || sqlText[previous] == '\'' || sqlText[previous] == '"' {
		return true
	}
	if !isPostgresIdentifierByte(sqlText[previous]) {
		return false
	}

	end := previous + 1
	for previous >= 0 && isPostgresIdentifierByte(sqlText[previous]) {
		previous--
	}
	keyword := strings.ToLower(sqlText[previous+1 : end])
	switch keyword {
	case "all", "and", "array", "as", "asc", "between", "by", "case", "cast", "cross", "delete", "desc", "distinct", "else", "except", "exists", "from", "full", "group", "having", "ilike", "in", "inner", "insert", "intersect", "is", "join", "left", "like", "limit", "not", "offset", "on", "or", "order", "outer", "returning", "right", "select", "set", "then", "union", "update", "using", "values", "when", "where":
		return false
	default:
		return true
	}
}

func isPostgresOperandStart(sqlText string, position int) bool {
	for position < len(sqlText) && isSQLSpace(sqlText[position]) {
		position++
	}
	if position >= len(sqlText) {
		return false
	}

	current := sqlText[position]
	if current == '\'' || current == '"' || current == '(' || current == '$' || current == '?' || current == '+' || current == '-' {
		return true
	}
	if !isPostgresIdentifierByte(current) {
		return false
	}

	end := position
	for end < len(sqlText) && isPostgresIdentifierByte(sqlText[end]) {
		end++
	}
	keyword := strings.ToLower(sqlText[position:end])
	switch keyword {
	case "all", "and", "any", "as", "asc", "between", "by", "cross", "delete", "desc", "distinct", "else", "end", "except", "from", "full", "group", "having", "ilike", "in", "inner", "insert", "intersect", "into", "is", "join", "left", "like", "limit", "offset", "on", "or", "order", "outer", "returning", "right", "select", "set", "some", "then", "union", "update", "using", "values", "when", "where":
		return false
	default:
		return true
	}
}

func isSQLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// oracleQQuoteEnd recognizes Oracle's alternative q'[...]' string syntax,
// including the nq'...' national-character form. Paired delimiters [], {},
// (), and <> use their closing pair; any other single- or multibyte delimiter
// closes with that same sequence followed by an apostrophe.
func oracleQQuoteEnd(sqlText string, start int) (int, bool) {
	if start > 0 && isIdentifierByte(sqlText[start-1]) {
		return 0, false
	}

	quoteStart := start
	if sqlText[start] == 'n' || sqlText[start] == 'N' {
		quoteStart++
	}
	if quoteStart+2 >= len(sqlText) {
		return 0, false
	}
	if (sqlText[quoteStart] != 'q' && sqlText[quoteStart] != 'Q') || sqlText[quoteStart+1] != '\'' {
		return 0, false
	}

	delimiterStart := quoteStart + 2
	_, delimiterSize := utf8.DecodeRuneInString(sqlText[delimiterStart:])
	openDelimiter := sqlText[delimiterStart : delimiterStart+delimiterSize]
	closeDelimiter := openDelimiter
	if delimiterSize == 1 {
		switch openDelimiter[0] {
		case '[':
			closeDelimiter = "]"
		case '{':
			closeDelimiter = "}"
		case '(':
			closeDelimiter = ")"
		case '<':
			closeDelimiter = ">"
		}
	}

	contentStart := delimiterStart + delimiterSize
	closer := closeDelimiter + "'"
	end := strings.Index(sqlText[contentStart:], closer)
	if end == -1 {
		return len(sqlText), true
	}
	return contentStart + end + len(closer), true
}

func isPostgresIdentifierByte(c byte) bool {
	return isIdentifierByte(c) || c == '$'
}

func dollarQuoteTagAt(sqlText string, start int) (string, bool) {
	if sqlText[start] != '$' {
		return "", false
	}
	// PostgreSQL permits dollar signs inside unquoted identifiers, but a
	// dollar-quoted literal cannot begin in the middle of one.
	if start > 0 && isPostgresIdentifierByte(sqlText[start-1]) {
		return "", false
	}
	i := start + 1
	if i < len(sqlText) && sqlText[i] >= '0' && sqlText[i] <= '9' {
		return "", false
	}
	for i < len(sqlText) && isIdentifierByte(sqlText[i]) {
		i++
	}
	if i < len(sqlText) && sqlText[i] == '$' {
		return sqlText[start : i+1], true
	}
	return "", false
}

func skipDollarQuotedSQL(sqlText string, start int, tag string) int {
	contentStart := start + len(tag)
	end := strings.Index(sqlText[contentStart:], tag)
	if end == -1 {
		return len(sqlText)
	}
	return contentStart + end + len(tag)
}
