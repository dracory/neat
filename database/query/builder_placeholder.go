package query

import (
	"sort"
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
// It returns the rewritten SQL and the next placeholder index. When supplied,
// expectedBinds is the number of arguments the caller expects the SQL fragment
// to bind; PostgreSQL uses that arity to distinguish JSON operators from binds.
func replaceQuestionMarkPlaceholders(sqlText string, placeholderFunc func(int) string, startIndex int, dialect string, expectedBinds ...int) (string, int) {
	positions := findQuestionMarkPlaceholders(sqlText, dialect, expectedBinds...)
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
func findQuestionMarkPlaceholders(sqlText, dialect string, expectedBinds ...int) []int {
	if dialect == "postgres" {
		return findPostgresQuestionMarkPlaceholders(sqlText, expectedBinds...)
	}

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

		if sqlText[i] == '?' {
			positions = append(positions, i)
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

type postgresSQLTokenKind int

const (
	postgresTokenOperator postgresSQLTokenKind = iota
	postgresTokenIdentifier
	postgresTokenNumber
	postgresTokenString
	postgresTokenQuotedIdentifier
	postgresTokenDollarString
	postgresTokenQuestion
	postgresTokenPunctuation
)

type postgresSQLToken struct {
	kind  postgresSQLTokenKind
	start int
	end   int
	text  string
}

type postgresQuestionMark struct {
	position int
	score    int
}

// PostgreSQL uses bare ? as a JSONB key-existence operator, while this builder
// also uses ? as its bind-marker convention. The builder knows how many values
// a clause must bind, so use that arity as the primary disambiguator and use
// significant-token shape only to choose which question marks are operators.
func findPostgresQuestionMarkPlaceholders(sqlText string, expectedBinds ...int) []int {
	marks := analyzePostgresQuestionMarks(sqlText)
	if len(marks) == 0 {
		return nil
	}

	if len(expectedBinds) == 0 {
		positions := make([]int, 0, len(marks))
		for _, mark := range marks {
			if mark.score == 0 {
				positions = append(positions, mark.position)
			}
		}
		return positions
	}

	bindCount := expectedBinds[0]
	if bindCount < 0 {
		bindCount = 0
	}
	operatorCount := len(marks) - bindCount
	if operatorCount <= 0 {
		positions := make([]int, len(marks))
		for i, mark := range marks {
			positions[i] = mark.position
		}
		return positions
	}
	if operatorCount >= len(marks) {
		return nil
	}

	operatorOrder := make([]int, len(marks))
	for i := range marks {
		operatorOrder[i] = i
	}
	sort.SliceStable(operatorOrder, func(i, j int) bool {
		return marks[operatorOrder[i]].score > marks[operatorOrder[j]].score
	})
	operators := make(map[int]bool, operatorCount)
	for i := 0; i < operatorCount; i++ {
		operators[operatorOrder[i]] = true
	}

	positions := make([]int, 0, bindCount)
	for i, mark := range marks {
		if !operators[i] {
			positions = append(positions, mark.position)
		}
	}
	return positions
}

func analyzePostgresQuestionMarks(sqlText string) []postgresQuestionMark {
	tokens := tokenizePostgresSQL(sqlText)
	marks := make([]postgresQuestionMark, 0)
	for i, token := range tokens {
		if token.kind != postgresTokenQuestion {
			continue
		}
		marks = append(marks, postgresQuestionMark{
			position: token.start,
			score:    postgresQuestionOperatorScore(tokens, i),
		})
	}
	return marks
}

func tokenizePostgresSQL(sqlText string) []postgresSQLToken {
	tokens := make([]postgresSQLToken, 0, len(sqlText)/4+1)
	for i := 0; i < len(sqlText); {
		current := sqlText[i]
		if isSQLSpace(current) {
			i++
			continue
		}
		if isLineCommentStart(sqlText, i) {
			i = skipLineComment(sqlText, i)
			continue
		}
		if isBlockCommentStart(sqlText, i) {
			i = skipBlockComment(sqlText, i, "postgres")
			continue
		}
		if current == '$' {
			if tag, ok := dollarQuoteTagAt(sqlText, i); ok {
				end := skipDollarQuotedSQL(sqlText, i, tag)
				tokens = append(tokens, postgresSQLToken{kind: postgresTokenDollarString, start: i, end: end, text: sqlText[i:end]})
				i = end
				continue
			}
			if i+1 < len(sqlText) && sqlText[i+1] >= '0' && sqlText[i+1] <= '9' {
				end := i + 2
				for end < len(sqlText) && sqlText[end] >= '0' && sqlText[end] <= '9' {
					end++
				}
				tokens = append(tokens, postgresSQLToken{kind: postgresTokenNumber, start: i, end: end, text: sqlText[i:end]})
				i = end
				continue
			}
		}
		if isQuotedSQLOpen(current, "postgres") {
			end := skipQuotedSQL(sqlText, i, "postgres")
			kind := postgresTokenString
			if current != '\'' {
				kind = postgresTokenQuotedIdentifier
			}
			tokens = append(tokens, postgresSQLToken{kind: kind, start: i, end: end, text: sqlText[i:end]})
			i = end
			continue
		}
		if isPostgresIdentifierStartByte(current) {
			end := i + 1
			for end < len(sqlText) && isPostgresIdentifierByte(sqlText[end]) {
				end++
			}
			tokens = append(tokens, postgresSQLToken{kind: postgresTokenIdentifier, start: i, end: end, text: strings.ToLower(sqlText[i:end])})
			i = end
			continue
		}
		if current >= '0' && current <= '9' {
			end := i + 1
			for end < len(sqlText) && sqlText[end] >= '0' && sqlText[end] <= '9' {
				end++
			}
			tokens = append(tokens, postgresSQLToken{kind: postgresTokenNumber, start: i, end: end, text: sqlText[i:end]})
			i = end
			continue
		}
		if current == '?' {
			end := i + 1
			if end < len(sqlText) && (sqlText[end] == '|' || sqlText[end] == '&') {
				end++
			}
			tokens = append(tokens, postgresSQLToken{kind: postgresTokenQuestion, start: i, end: end, text: sqlText[i:end]})
			i = end
			continue
		}
		if strings.ContainsRune("()[]{},.;", rune(current)) {
			tokens = append(tokens, postgresSQLToken{kind: postgresTokenPunctuation, start: i, end: i + 1, text: sqlText[i : i+1]})
			i++
			continue
		}

		end := i + 1
		for end < len(sqlText) && isPostgresOperatorByte(sqlText[end]) {
			end++
		}
		tokens = append(tokens, postgresSQLToken{kind: postgresTokenOperator, start: i, end: end, text: sqlText[i:end]})
		i = end
	}
	return tokens
}

func postgresQuestionOperatorScore(tokens []postgresSQLToken, index int) int {
	if index == 0 || index+1 >= len(tokens) {
		return 0
	}
	if !postgresTokenIsOperandEnd(tokens, index-1) || !postgresTokenIsOperandStart(tokens, index+1) {
		return 0
	}

	if len(tokens[index].text) > 1 {
		return 4
	}

	right := tokens[index+1]
	switch right.kind {
	case postgresTokenString, postgresTokenDollarString, postgresTokenNumber, postgresTokenQuestion:
		return 3
	case postgresTokenPunctuation:
		if right.text == "(" {
			return 3
		}
	case postgresTokenIdentifier:
		if postgresTokenIsEscapeStringPrefix(tokens, index+1) {
			return 3
		}
		return 2
	}
	return 1
}

func postgresTokenIsEscapeStringPrefix(tokens []postgresSQLToken, index int) bool {
	return tokens[index].text == "e" &&
		index+1 < len(tokens) &&
		tokens[index+1].kind == postgresTokenString &&
		tokens[index+1].start == tokens[index].end
}

func postgresTokenIsOperandEnd(tokens []postgresSQLToken, index int) bool {
	token := tokens[index]
	switch token.kind {
	case postgresTokenNumber, postgresTokenString, postgresTokenQuotedIdentifier, postgresTokenDollarString:
		return true
	case postgresTokenPunctuation:
		return token.text == ")" || token.text == "]"
	case postgresTokenIdentifier:
		if postgresTokenIsQualifiedIdentifier(tokens, index) || isPostgresValueEndKeyword(token.text) {
			return true
		}
		return !isPostgresNonOperandEndKeyword(tokens, index)
	default:
		return false
	}
}

func postgresTokenIsOperandStart(tokens []postgresSQLToken, index int) bool {
	token := tokens[index]
	switch token.kind {
	case postgresTokenNumber, postgresTokenString, postgresTokenQuotedIdentifier, postgresTokenDollarString, postgresTokenQuestion:
		return true
	case postgresTokenPunctuation:
		return token.text == "("
	case postgresTokenOperator:
		return token.text == "+" || token.text == "-"
	case postgresTokenIdentifier:
		if isPostgresExpressionStartKeyword(token.text) {
			return true
		}
		return !isPostgresNonOperandStartKeyword(tokens, index)
	default:
		return false
	}
}

func postgresTokenIsQualifiedIdentifier(tokens []postgresSQLToken, index int) bool {
	return index >= 2 &&
		tokens[index-1].kind == postgresTokenPunctuation &&
		tokens[index-1].text == "." &&
		(tokens[index-2].kind == postgresTokenIdentifier || tokens[index-2].kind == postgresTokenQuotedIdentifier)
}

func isPostgresValueEndKeyword(keyword string) bool {
	switch keyword {
	case "current_catalog", "current_date", "current_role", "current_schema", "current_time", "current_timestamp", "current_user", "end", "false", "localtime", "localtimestamp", "null", "session_user", "true", "user":
		return true
	default:
		return false
	}
}

func isPostgresExpressionStartKeyword(keyword string) bool {
	switch keyword {
	case "array", "case", "cast", "exists", "false", "not", "null", "row", "true":
		return true
	default:
		return false
	}
}

func isPostgresNonOperandEndKeyword(tokens []postgresSQLToken, index int) bool {
	if isPostgresContextualClauseKeyword(tokens, index) {
		return true
	}
	switch tokens[index].text {
	case "all", "and", "array", "as", "asc", "at", "between", "both", "by", "case", "cast", "collate", "cross", "delete", "desc", "distinct", "else", "escape", "except", "exists", "for", "from", "full", "group", "having", "ilike", "in", "inner", "insert", "intersect", "is", "isnull", "join", "lateral", "leading", "left", "like", "limit", "natural", "not", "notnull", "nulls", "offset", "on", "only", "or", "order", "outer", "over", "overlaps", "partition", "placing", "references", "returning", "right", "row", "select", "set", "similar", "table", "tablesample", "then", "to", "trailing", "union", "update", "using", "values", "when", "where", "window", "with", "within", "without":
		return true
	default:
		return false
	}
}

func isPostgresNonOperandStartKeyword(tokens []postgresSQLToken, index int) bool {
	if isPostgresContextualClauseKeyword(tokens, index) {
		return true
	}
	switch tokens[index].text {
	case "all", "and", "any", "as", "asc", "at", "between", "both", "by", "collate", "cross", "delete", "desc", "distinct", "else", "end", "escape", "except", "fetch", "for", "from", "full", "group", "having", "ilike", "in", "inner", "insert", "intersect", "into", "is", "isnull", "join", "lateral", "leading", "left", "like", "limit", "natural", "notnull", "nulls", "offset", "on", "only", "or", "order", "outer", "over", "overlaps", "partition", "placing", "references", "returning", "right", "select", "set", "similar", "some", "table", "tablesample", "then", "to", "trailing", "union", "update", "using", "values", "when", "where", "window", "with", "within", "without":
		return true
	default:
		return false
	}
}

func isPostgresContextualClauseKeyword(tokens []postgresSQLToken, index int) bool {
	switch tokens[index].text {
	case "filter":
		return index+1 < len(tokens) && tokens[index+1].kind == postgresTokenPunctuation && tokens[index+1].text == "("
	case "zone":
		return index >= 2 && tokens[index-1].text == "time" && tokens[index-2].text == "at"
	case "time":
		return index >= 1 && tokens[index-1].text == "at"
	case "first", "next":
		return index >= 1 && tokens[index-1].text == "fetch"
	case "rows":
		previous := index - 1
		if previous >= 0 && tokens[previous].kind == postgresTokenQuestion {
			previous--
		}
		return previous >= 0 && (tokens[previous].text == "first" || tokens[previous].text == "next")
	default:
		return false
	}
}

func isPostgresIdentifierStartByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isPostgresOperatorByte(c byte) bool {
	switch c {
	case '+', '-', '*', '/', '<', '>', '=', '~', '!', '@', '#', '%', '^', '&', '|', ':':
		return true
	default:
		return false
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
