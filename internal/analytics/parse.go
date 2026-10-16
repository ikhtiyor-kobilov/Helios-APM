// Package analytics is a small query language over business transactions.
//
// a classic APM's ADQL answers the question no fixed page does: "the p95 of
// checkout for gold customers on version 2.3, by region". Every page in the
// console is a fixed question; this is the one that is not. It is SQL-shaped
// because the people asking already read SQL, and it is a language of its own
// rather than SQL passed through because the fields, the functions and the
// table are a closed list: a query names transactions and their facts, never
// a table, a column or a function the compiler did not choose. Every value is
// bound as a parameter and every field compiles to an expression written here,
// so there is nothing in a query that reaches ClickHouse as text.
//
//	SELECT transaction, count(*), p95(duration)
//	FROM transactions
//	WHERE service = 'checkout' AND attributes['customer.tier'] = 'gold'
//	GROUP BY transaction
//	ORDER BY p95(duration) DESC
//	LIMIT 20
//
// A transaction is an entry span, as everywhere else in HELIOS; durations are
// in milliseconds. The window, the environment and the caller's scope are the
// request's, not the query's, so a query cannot widen what its caller sees.
package analytics

import (
	"fmt"
	"strconv"
	"strings"
)

// Kind is a field's type, which decides what it may be compared with.
type Kind int

const (
	Text Kind = iota
	Number
)

// Fields are the facts of a transaction a query may name.
var Fields = map[string]Kind{
	"service":     Text,
	"transaction": Text,
	"env":         Text,
	"status":      Text,
	"method":      Text,
	"user":        Text,
	"version":     Text,
	"instance":    Text,
	"trace_id":    Text,
	"duration":    Number,
	"http_status": Number,
	"timestamp":   Text,
}

// Aggregates are the functions a query may call. count takes only *, the
// rest one field; uniq takes any field, the others a number.
var Aggregates = map[string]bool{
	"count": true, "uniq": true,
	"avg": true, "min": true, "max": true, "sum": true,
	"p50": true, "p90": true, "p95": true, "p99": true,
}

const (
	// DefaultLimit is the rows a query without LIMIT returns.
	DefaultLimit = 100
	// MaxLimit bounds a result: a page of rows to read, not an export.
	MaxLimit = 1000
	// maxDepth bounds nesting, so a query cannot be a stack overflow.
	maxDepth = 16
)

// Query is a parsed query.
type Query struct {
	// Select is empty for SELECT *.
	Select  []Item
	Where   Expr
	GroupBy []Item
	OrderBy *Order
	Limit   int
}

// Aggregating reports whether the query returns groups rather than rows.
func (q *Query) Aggregating() bool {
	for _, item := range q.Select {
		if item.Agg != "" {
			return true
		}
	}
	return false
}

// Item is a field, an attribute, or an aggregate over one of them.
type Item struct {
	Agg   string // "" for a plain field
	Star  bool   // count(*)
	Field string // a key of Fields, or "attributes"
	// Attr is the key of attributes['…'].
	Attr string
}

// String is the item as a column heading.
func (i Item) String() string {
	inner := i.Field
	if i.Field == "attributes" {
		inner = "attributes['" + i.Attr + "']"
	}
	if i.Star {
		inner = "*"
	}
	if i.Agg == "" {
		return inner
	}
	return i.Agg + "(" + inner + ")"
}

func (i Item) kind() Kind {
	if i.Field == "attributes" {
		return Text
	}
	return Fields[i.Field]
}

// Order is ORDER BY.
type Order struct {
	Item Item
	Desc bool
}

// Expr is a WHERE condition.
type Expr interface{ expr() }

// Logical is AND or OR over two or more terms.
type Logical struct {
	Op    string
	Terms []Expr
}

// Not negates a term.
type Not struct{ Term Expr }

// Compare is `field op value`; Op is one of = != < <= > >= LIKE.
type Compare struct {
	Item  Item
	Op    string
	Value Value
}

// In is `field IN (values)`.
type In struct {
	Item   Item
	Values []Value
}

func (*Logical) expr() {}
func (*Not) expr()     {}
func (*Compare) expr() {}
func (*In) expr()      {}

// Value is a literal.
type Value struct {
	Kind   Kind
	Text   string
	Number float64
}

// Error is a refusal, with the byte offset it refers to.
type Error struct {
	Pos     int    `json:"pos"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("at %d: %s", e.Pos, e.Message) }

// Parse reads a query.
func Parse(text string) (*Query, error) {
	tokens, err := lex(text)
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens, end: len(text)}
	q, err := p.query()
	if err != nil {
		return nil, err
	}
	if err := check(q); err != nil {
		return nil, err
	}
	return q, nil
}

type parser struct {
	tokens []token
	i      int
	end    int
	depth  int
}

func (p *parser) peek() token {
	if p.i < len(p.tokens) {
		return p.tokens[p.i]
	}
	return token{kind: tEOF, pos: p.end}
}

func (p *parser) next() token {
	t := p.peek()
	if p.i < len(p.tokens) {
		p.i++
	}
	return t
}

func (p *parser) fail(t token, format string, args ...any) error {
	return &Error{Pos: t.pos, Message: fmt.Sprintf(format, args...)}
}

// keyword consumes a keyword if it is next.
func (p *parser) keyword(word string) bool {
	if t := p.peek(); t.kind == tWord && strings.EqualFold(t.text, word) {
		p.i++
		return true
	}
	return false
}

func (p *parser) symbol(s string) bool {
	if t := p.peek(); t.kind == tSymbol && t.text == s {
		p.i++
		return true
	}
	return false
}

func (p *parser) query() (*Query, error) {
	if !p.keyword("SELECT") {
		return nil, p.fail(p.peek(), "a query starts with SELECT")
	}
	q := &Query{Limit: DefaultLimit}
	if !p.symbol("*") {
		for {
			item, err := p.item(true)
			if err != nil {
				return nil, err
			}
			q.Select = append(q.Select, item)
			if !p.symbol(",") {
				break
			}
		}
	}
	if p.keyword("FROM") {
		t := p.next()
		if t.kind != tWord || !strings.EqualFold(t.text, "transactions") {
			return nil, p.fail(t, "the one table is transactions")
		}
	}
	if p.keyword("WHERE") {
		where, err := p.or()
		if err != nil {
			return nil, err
		}
		q.Where = where
	}
	if p.keyword("GROUP") {
		if !p.keyword("BY") {
			return nil, p.fail(p.peek(), "GROUP is followed by BY")
		}
		for {
			item, err := p.item(false)
			if err != nil {
				return nil, err
			}
			q.GroupBy = append(q.GroupBy, item)
			if !p.symbol(",") {
				break
			}
		}
	}
	if p.keyword("ORDER") {
		if !p.keyword("BY") {
			return nil, p.fail(p.peek(), "ORDER is followed by BY")
		}
		item, err := p.item(true)
		if err != nil {
			return nil, err
		}
		q.OrderBy = &Order{Item: item}
		if p.keyword("DESC") {
			q.OrderBy.Desc = true
		} else {
			p.keyword("ASC")
		}
	}
	if p.keyword("LIMIT") {
		t := p.next()
		n, err := strconv.Atoi(t.text)
		if t.kind != tNumber || err != nil || n < 1 || n > MaxLimit {
			return nil, p.fail(t, "LIMIT is a whole number from 1 to %d", MaxLimit)
		}
		q.Limit = n
	}
	p.symbol(";")
	if t := p.peek(); t.kind != tEOF {
		return nil, p.fail(t, "unexpected %q", t.text)
	}
	return q, nil
}

// item reads a field, an attribute, or (when allowed) an aggregate.
func (p *parser) item(aggregates bool) (Item, error) {
	t := p.next()
	if t.kind != tWord {
		return Item{}, p.fail(t, "expected a field, found %q", t.text)
	}
	name := strings.ToLower(t.text)
	if p.peek().kind == tSymbol && p.peek().text == "(" {
		if !Aggregates[name] {
			return Item{}, p.fail(t, "unknown function %s; the functions are count, uniq, avg, min, max, sum, p50, p90, p95 and p99", t.text)
		}
		if !aggregates {
			return Item{}, p.fail(t, "%s cannot be grouped by", t.text)
		}
		p.next()
		var inner Item
		if p.symbol("*") {
			inner.Star = true
		} else {
			var err error
			if inner, err = p.item(false); err != nil {
				return Item{}, err
			}
		}
		if !p.symbol(")") {
			return Item{}, p.fail(p.peek(), "expected )")
		}
		switch {
		case name == "count" && !inner.Star:
			return Item{}, p.fail(t, "count takes *: count(*)")
		case name != "count" && inner.Star:
			return Item{}, p.fail(t, "%s takes a field, not *", name)
		case name != "count" && name != "uniq" && inner.kind() != Number:
			return Item{}, p.fail(t, "%s takes a number: duration or http_status", name)
		}
		inner.Agg = name
		return inner, nil
	}
	if name == "attributes" {
		if !p.symbol("[") {
			return Item{}, p.fail(p.peek(), "an attribute is attributes['key']")
		}
		key := p.next()
		if key.kind != tString || key.text == "" {
			return Item{}, p.fail(key, "an attribute key is quoted text: attributes['key']")
		}
		if !p.symbol("]") {
			return Item{}, p.fail(p.peek(), "expected ]")
		}
		return Item{Field: "attributes", Attr: key.text}, nil
	}
	if _, ok := Fields[name]; !ok {
		return Item{}, p.fail(t, "unknown field %s; the fields are %s and attributes['key']", t.text, fieldList())
	}
	return Item{Field: name}, nil
}

func (p *parser) or() (Expr, error) {
	return p.logical("OR", p.and)
}

func (p *parser) and() (Expr, error) {
	return p.logical("AND", p.not)
}

func (p *parser) logical(op string, term func() (Expr, error)) (Expr, error) {
	first, err := term()
	if err != nil {
		return nil, err
	}
	terms := []Expr{first}
	for p.keyword(op) {
		next, err := term()
		if err != nil {
			return nil, err
		}
		terms = append(terms, next)
	}
	if len(terms) == 1 {
		return first, nil
	}
	return &Logical{Op: op, Terms: terms}, nil
}

func (p *parser) not() (Expr, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, p.fail(p.peek(), "the condition is nested too deep")
	}
	if p.keyword("NOT") {
		term, err := p.not()
		if err != nil {
			return nil, err
		}
		return &Not{Term: term}, nil
	}
	if p.symbol("(") {
		inner, err := p.or()
		if err != nil {
			return nil, err
		}
		if !p.symbol(")") {
			return nil, p.fail(p.peek(), "expected )")
		}
		return inner, nil
	}
	return p.comparison()
}

func (p *parser) comparison() (Expr, error) {
	at := p.peek()
	item, err := p.item(false)
	if err != nil {
		return nil, err
	}
	if p.keyword("IN") {
		if !p.symbol("(") {
			return nil, p.fail(p.peek(), "IN is followed by a list: IN ('a', 'b')")
		}
		var values []Value
		for {
			v, err := p.value(item)
			if err != nil {
				return nil, err
			}
			values = append(values, v)
			if !p.symbol(",") {
				break
			}
		}
		if !p.symbol(")") {
			return nil, p.fail(p.peek(), "expected )")
		}
		return &In{Item: item, Values: values}, nil
	}
	if p.keyword("LIKE") {
		t := p.peek()
		if t.kind != tString || item.kind() != Text {
			return nil, p.fail(t, "LIKE compares text with text, * for any run of characters")
		}
		p.next()
		return &Compare{Item: item, Op: "LIKE", Value: Value{Kind: Text, Text: t.text}}, nil
	}
	op := p.next()
	switch op.text {
	case "=", "!=", "<>", "<", "<=", ">", ">=":
	default:
		return nil, p.fail(op, "expected a comparison after %s (=, !=, <, <=, >, >=, IN, LIKE)", at.text)
	}
	if op.text == "<>" {
		op.text = "!="
	}
	if item.kind() == Text && op.text != "=" && op.text != "!=" {
		return nil, p.fail(op, "%s is text: compare it with = or !=, or LIKE", item)
	}
	v, err := p.value(item)
	if err != nil {
		return nil, err
	}
	return &Compare{Item: item, Op: op.text, Value: v}, nil
}

func (p *parser) value(item Item) (Value, error) {
	t := p.next()
	switch t.kind {
	case tString:
		if item.kind() == Number {
			return Value{}, p.fail(t, "%s is a number", item)
		}
		return Value{Kind: Text, Text: t.text}, nil
	case tNumber:
		if item.kind() == Text {
			return Value{}, p.fail(t, "%s is text: quote the value", item)
		}
		n, err := strconv.ParseFloat(t.text, 64)
		if err != nil {
			return Value{}, p.fail(t, "not a number: %s", t.text)
		}
		return Value{Kind: Number, Number: n}, nil
	}
	return Value{}, p.fail(t, "expected a value: a number or 'quoted text'")
}

// check is what the grammar cannot say: how SELECT, GROUP BY and ORDER BY
// agree with each other.
func check(q *Query) error {
	at := &Error{Pos: 0}
	grouped := map[string]bool{}
	for _, g := range q.GroupBy {
		grouped[g.String()] = true
	}
	if !q.Aggregating() {
		if len(q.GroupBy) > 0 {
			at.Message = "GROUP BY needs an aggregate in SELECT, such as count(*)"
			return at
		}
		if q.OrderBy != nil && q.OrderBy.Item.Agg != "" {
			at.Message = "ORDER BY an aggregate needs that aggregate in SELECT"
			return at
		}
		return nil
	}
	for _, item := range q.Select {
		if item.Agg == "" && !grouped[item.String()] {
			at.Message = fmt.Sprintf("%s is not aggregated: add it to GROUP BY", item)
			return at
		}
	}
	if q.OrderBy != nil && q.OrderBy.Item.Agg == "" && !grouped[q.OrderBy.Item.String()] {
		at.Message = fmt.Sprintf("ORDER BY %s: order groups by a grouped field or an aggregate", q.OrderBy.Item)
		return at
	}
	return nil
}

func fieldList() string {
	return "service, transaction, env, status, method, user, version, instance, trace_id, timestamp, duration, http_status"
}

// Column is one column of a result: its heading and whether it holds text or
// numbers, so a table can align it without guessing.
type Column struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // "text" or "number"
}

// Result is what a query returned.
type Result struct {
	Columns []Column `json:"columns"`
	Rows    [][]any  `json:"rows"`
	// Truncated is true when there were more rows than the LIMIT.
	Truncated bool `json:"truncated"`
}

// Filter is the request's half of a query: the window, the environment and
// the caller's scope, which no query text can change.
type Filter struct {
	From, To    any
	Environment string
	// AllowedServices is the caller's scope; nil is unrestricted.
	AllowedServices []string
	// UserAttributes name the user field (model.DefaultUserAttributes).
	UserAttributes []string
}

// Columns are the result's headings, in SELECT order; SELECT * is the
// fields a row of transactions shows.
func (q *Query) Columns() []Item {
	if len(q.Select) > 0 {
		return q.Select
	}
	return StarColumns
}

// StarColumns is what SELECT * returns: one transaction per row.
var StarColumns = []Item{
	{Field: "timestamp"}, {Field: "service"}, {Field: "transaction"},
	{Field: "duration"}, {Field: "status"}, {Field: "http_status"}, {Field: "trace_id"},
}

// KindOf is the kind an item's values are: an aggregate is a number.
func KindOf(i Item) Kind {
	if i.Agg != "" {
		return Number
	}
	return i.kind()
}
