package clickhouse

import (
	"fmt"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

// traceFailureColumns are the five values a failed span's failure is built
// from, selected next to the trace's spans. They are the errors query's own
// expressions (errorClassColumns), so the key a span carries is the key of the
// errors page row it was counted in, and its card opens from the trace.
//
// Empty on a span that did not fail: the trace view asks nothing of it, and
// the expressions would cost a regex per span for nothing.
func traceFailureColumns() string {
	failed := func(expr string) string { return fmt.Sprintf("if(status_code = 'error', %s, '')", expr) }
	message := errorMessageExpr()
	return fmt.Sprintf("%s,\n\t%s,\n\t%s,\n\t%s,\n\t%s",
		failed(fmt.Sprintf(transactionNameExpr, "toString(span_name)")),
		failed(errorTypeExpr()),
		failed("trimBoth("+errorShapeExpr(message)+")"),
		failed("trimBoth("+message+")"),
		// The called side's name is a column of its own (net_peer_name), not
		// in the span's attributes: read it as the errors page does, so the
		// trace and the card name the same `api:4000`.
		failed(targetExpr),
	)
}

// traceFailure holds what traceFailureColumns selected for one span.
type traceFailure struct {
	operation, typ, shape, message string
	// target is what the span called, as the errors page reads it.
	target string
}

// spanFailure finishes a failed span's failure the way scanErrorClasses
// finishes an error class: the same type correction, the same place. Nil for a
// span that did not fail.
func spanFailure(span model.TraceSpan, f traceFailure) *model.SpanFailure {
	if span.Status != model.StatusError.String() {
		return nil
	}
	attrs := span.Attributes
	attr := func(current, deprecated string) string {
		if v := attrs[current]; v != "" {
			return v
		}
		return attrs[deprecated]
	}
	stack := attrs["exception.stacktrace"]
	typ := causal.ExceptionType(f.typ, f.message, stack)
	place := errorPlaceOf(stack, attr("code.file.path", "code.filepath"),
		attr("code.function.name", "code.function"), attr("code.line.number", "code.lineno"))
	return &model.SpanFailure{
		Type:      typ,
		Location:  place.location,
		File:      place.file,
		Line:      place.line,
		InLibrary: place.library,
		Plain:     playbook.PlainFailure(typ, f.shape, causal.RedactText(f.message), calledBy(span, f.target)),
		Problem:   model.ProblemKey{Operation: f.operation, Type: typ, Message: f.shape},
	}
}

// calledBy is a client or producer span's target, as the errors page keeps
// it: a server span's peer is its caller, not what it called.
func calledBy(span model.TraceSpan, target string) string {
	if span.Kind != model.KindClient.String() && span.Kind != model.KindProducer.String() {
		return ""
	}
	return target
}
