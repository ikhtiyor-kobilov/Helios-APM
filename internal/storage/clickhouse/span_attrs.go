package clickhouse

import "fmt"

// promotedSpanColumns is where ingest keeps each attribute it promotes
// (otlp.promote): such an attribute is a column and not a key of span_attrs,
// so a filter on it has to read the column. Both semantic-convention names map
// to the same column, the way ingest accepts both. Each value is a format
// taking the table prefix ("" or "s.").
var promotedSpanColumns = map[string]string{
	"http.method":               "%shttp_method",
	"http.request.method":       "%shttp_method",
	"http.route":                "%shttp_route",
	"http.url":                  "%shttp_url",
	"url.full":                  "%shttp_url",
	"http.status_code":          "toString(%shttp_status_code)",
	"http.response.status_code": "toString(%shttp_status_code)",
	"rpc.system":                "%srpc_system",
	"rpc.service":               "%srpc_service",
	"rpc.method":                "%srpc_method",
	"db.system":                 "%sdb_system",
	"db.system.name":            "%sdb_system",
	"db.name":                   "%sdb_name",
	"db.namespace":              "%sdb_name",
	"db.operation":              "%sdb_operation",
	"db.operation.name":         "%sdb_operation",
	"db.statement":              "%sdb_statement",
	"db.query.text":             "%sdb_statement",
	"messaging.system":          "%smessaging_system",
	"messaging.operation":       "%smessaging_operation",
	"messaging.operation.type":  "%smessaging_operation",
	"peer.service":              "%speer_service",
	"net.peer.name":             "%snet_peer_name",
	"server.address":            "%snet_peer_name",
}

// addSpanAttribute filters on one span attribute: the column ingest promoted
// it to, or the attribute maps. prefix is the table alias with its dot, or "".
//
// A resource attribute (service.version, host.name, k8s.pod.name,
// container.id) is kept in resource_attrs, not span_attrs: on prod
// service.version=17b8df8c found no trace while every edgeproof span carried
// it. Either map matching is a match: the span's key stays readable by
// the bloom index on span_attrs.
func (p *predicates) addSpanAttribute(prefix, key, value string) {
	if column, ok := promotedSpanColumns[key]; ok {
		p.add(fmt.Sprintf(column, prefix)+" = ?", value)
		return
	}
	p.add(fmt.Sprintf("(%[1]sspan_attrs[?] = ? OR %[1]sresource_attrs[?] = ?)", prefix), key, value, key, value)
}
