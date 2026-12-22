package query

import (
	"strings"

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

// replaceQuestionMarkPlaceholders replaces question-mark placeholders with
// dialect-specific placeholders while skipping question marks inside string
// literals, quoted identifiers, comments, and PostgreSQL dollar-quoted strings.
// It returns the rewritten SQL and the next placeholder index.
func replaceQuestionMarkPlaceholders(sqlText string, placeholderFunc func(int) string, startIndex int) (string, int) {
	if sqlText == "" {
		return sqlText, startIndex
	}

	var out strings.Builder
	out.Grow(len(sqlText))
	placeholderIndex := startIndex

	for i := 0; i < len(sqlText); {
		if isLineCommentStart(sqlText, i) {
			i = copyLineComment(sqlText, i, &out)
			continue
		}
		if isBlockCommentStart(sqlText, i) {
			i = copyBlockComment(sqlText, i, &out)
			continue
		}
		if isQuotedSQLOpen(sqlText[i]) {
			i = copyQuotedSQL(sqlText, i, &out)
			continue
		}
		if sqlText[i] == '$' {
			if tag, ok := dollarQuoteTagAt(sqlText, i); ok {
				i = copyDollarQuotedSQL(sqlText, i, tag, &out)
				continue
			}
		}

		if sqlText[i] == '?' {
			out.WriteString(placeholderFunc(placeholderIndex))
			placeholderIndex++
		} else {
			out.WriteByte(sqlText[i])
		}
		i++
	}

	return out.String(), placeholderIndex
}

func isLineCommentStart(sqlText string, i int) bool {
	return sqlText[i] == '-' && i+1 < len(sqlText) && sqlText[i+1] == '-'
}

func copyLineComment(sqlText string, start int, out *strings.Builder) int {
	for i := start; i < len(sqlText); i++ {
		out.WriteByte(sqlText[i])
		if sqlText[i] == '\n' {
			return i + 1
		}
	}
	return len(sqlText)
}

func isBlockCommentStart(sqlText string, i int) bool {
	return sqlText[i] == '/' && i+1 < len(sqlText) && sqlText[i+1] == '*'
}

func copyBlockComment(sqlText string, start int, out *strings.Builder) int {
	for i := start; i < len(sqlText); i++ {
		out.WriteByte(sqlText[i])
		if sqlText[i] == '*' && i+1 < len(sqlText) && sqlText[i+1] == '/' {
			out.WriteByte(sqlText[i+1])
			return i + 2
		}
	}
	return len(sqlText)
}

func isQuotedSQLOpen(c byte) bool {
	return c == '\'' || c == '"' || c == '`' || c == '['
}

func copyQuotedSQL(sqlText string, start int, out *strings.Builder) int {
	open := sqlText[start]
	close := open
	if open == '[' {
		close = ']'
	}

	backslashEscapes := false
	if open == '\'' && start > 0 && (sqlText[start-1] == 'E' || sqlText[start-1] == 'e') {
		backslashEscapes = start == 1 || !isIdentifierByte(sqlText[start-2])
	}

	out.WriteByte(open)
	for i := start + 1; i < len(sqlText); {
		current := sqlText[i]
		out.WriteByte(current)
		i++

		if backslashEscapes && current == '\\' && i < len(sqlText) {
			out.WriteByte(sqlText[i])
			i++
			continue
		}

		if current == close {
			// SQL escapes quote characters inside quoted text by doubling them.
			if i < len(sqlText) && sqlText[i] == close {
				out.WriteByte(sqlText[i])
				i++
				continue
			}
			return i
		}
	}
	return len(sqlText)
}

func dollarQuoteTagAt(sqlText string, start int) (string, bool) {
	if sqlText[start] != '$' {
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

func copyDollarQuotedSQL(sqlText string, start int, tag string, out *strings.Builder) int {
	contentStart := start + len(tag)
	end := strings.Index(sqlText[contentStart:], tag)
	if end == -1 {
		out.WriteString(sqlText[start:])
		return len(sqlText)
	}
	end += contentStart + len(tag)
	out.WriteString(sqlText[start:end])
	return end
}
