package clickhouse

import (
	"fmt"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
)

// traceFailureColumns are the four values a failed span's failure is built
// from, selected next to the trace's spans. They are the errors query's own
// expressions (errorClassColumns), so the key a span carries is the key of the
// errors page row it was counted in, and its card opens from the trace.
//
// Empty on a span that did not fail: the trace view asks nothing of it, and
// the expressions would cost a regex per span for nothing.
func traceFailureColumns() string {
	failed := func(expr string) string { return fmt.Sprintf("if(status_code = 'error', %s, '')", expr) }
	message := errorMessageExpr()
	return fmt.Sprintf("%s,\n\t%s,\n\t%s,\n\t%s",
		failed(fmt.Sprintf(transactionNameExpr, "toString(span_name)")),
		failed(errorTypeExpr()),
		failed("trimBoth("+errorShapeExpr(message)+")"),
		failed("trimBoth("+message+")"),
	)
}

// traceFailure holds what traceFailureColumns selected for one span.
type traceFailure struct {
	operation, typ, shape, message string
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
		Problem:   model.ProblemKey{Operation: f.operation, Type: typ, Message: f.shape},
	}
}
