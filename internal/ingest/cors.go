package ingest

import (
	"net/http"
	"strings"
)

// BrowserCORS lets pages on the listed origins send OTLP to the collector.
//
// Real-user monitoring is a page on somebody's site posting spans here, and a
// browser will not send a JSON POST to another origin without a preflight this
// answers. It is off unless origins are listed, because an OTLP port that any
// page on the internet can write to is a choice an operator should make.
//
// No credentials are ever allowed: the RUM agent sends with credentials
// omitted, and a collector that accepted a visitor's cookies for another site
// would be a strange thing to build. That is also why "*" is safe to answer
// literally rather than echoing the origin.
func BrowserCORS(next http.Handler, origins []string) http.Handler {
	if len(origins) == 0 {
		return next
	}
	allowed := make(map[string]bool, len(origins))
	anyOrigin := false
	for _, o := range origins {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o == "*" {
			anyOrigin = true
		} else if o != "" {
			allowed[o] = true
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" || !(anyOrigin || allowed[origin]) {
			next.ServeHTTP(w, r)
			return
		}
		if anyOrigin {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		} else {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
		}

		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, "+APIKeyHeader)
			w.Header().Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
