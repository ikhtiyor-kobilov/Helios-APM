package clickhouse

import (
	"fmt"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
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
		Plain:     playbook.PlainFailure(typ, f.shape, causal.RedactText(f.message), spanTarget(span)),
		Problem:   model.ProblemKey{Operation: f.operation, Type: typ, Message: f.shape},
	}
}

// spanTarget is what a client or producer span called, `host:port`, from its
// attributes as targetExpr reads them for the errors page. Empty for any other
// span: a server span's peer is its caller.
func spanTarget(span model.TraceSpan) string {
	if span.Kind != model.KindClient.String() && span.Kind != model.KindProducer.String() {
		return ""
	}
	first := func(keys ...string) string {
		for _, key := range keys {
			if v := span.Attributes[key]; v != "" {
				return v
			}
		}
		return ""
	}
	host := span.PeerService
	if host == "" {
		host = first("server.address", "net.peer.name", "network.peer.address")
	}
	if host == "" {
		return ""
	}
	if port := first("server.port", "net.peer.port", "network.peer.port"); port != "" {
		return host + ":" + port
	}
	return host
}
