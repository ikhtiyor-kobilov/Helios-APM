package model

// Business impact: the same spans, counted in customers and money.
//
// "Error rate 4%" is an engineer's number. "212 customers could not pay, and
// the orders they tried to place were worth $18,400" is the number the rest of
// the company acts on, and it is already in the telemetry whenever the
// application puts who and how much on its spans. Nothing is inferred: a span
// without those attributes counts as a call and nothing more.

// DefaultValueAttributes are span attributes read as the money a request
// carried, first one present wins.
var DefaultValueAttributes = []string{"business.value", "order.value", "order.amount", "payment.amount", "app.order.amount"}

// DefaultUserAttributes identify the person behind a request. enduser.id is
// OpenTelemetry's own name for it.
var DefaultUserAttributes = []string{"enduser.id", "user.id", "customer.id", "app.user.id"}

// CurrencyAttribute names the currency of the value attribute.
const CurrencyAttribute = "business.currency"

// BusinessFilter selects one service's window and says where to look.
type BusinessFilter struct {
	Range   TimeRange
	Service string
	// Services, when set, reads these services together instead of Service:
	// a person whose requests failed in two of an incident's services is one
	// person, which a sum of per-service counts would not say.
	Services    []string
	Environment string
	// ValueAttributes and UserAttributes are the attribute names to read, in
	// order of preference.
	ValueAttributes []string
	UserAttributes  []string
}

// BusinessImpact is what a set of requests meant to the people who made them.
type BusinessImpact struct {
	Calls  uint64 `json:"calls"`
	Failed uint64 `json:"failed"`
	// Users is how many distinct people made a request; UsersFailed how many
	// of them had at least one fail.
	Users       uint64 `json:"users"`
	UsersFailed uint64 `json:"users_failed"`
	// ValueOK is the value carried by requests that succeeded; ValueFailed by
	// requests that failed — orders not placed, payments not taken.
	ValueOK     float64 `json:"value_ok"`
	ValueFailed float64 `json:"value_failed"`
	Currency    string  `json:"currency,omitempty"`
}

// HasData reports whether any request carried a user or a value.
func (b BusinessImpact) HasData() bool {
	return b.Users > 0 || b.ValueOK != 0 || b.ValueFailed != 0
}

// OperationImpact is one operation's share.
type OperationImpact struct {
	Name string `json:"name"`
	BusinessImpact
}

// BusinessReport is one service's window.
type BusinessReport struct {
	Service    string            `json:"service"`
	Total      BusinessImpact    `json:"total"`
	Operations []OperationImpact `json:"operations"`
	// ValueAttributes and UserAttributes echo what was looked for, so an
	// empty report can say which attributes to add.
	ValueAttributes []string `json:"value_attributes"`
	UserAttributes  []string `json:"user_attributes"`
}
