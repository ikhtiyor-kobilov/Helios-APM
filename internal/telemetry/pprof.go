package telemetry

import (
	"log/slog"
	"net/http"
	"net/http/pprof"
	"time"
)

/*
 * The profiling listener.
 *
 * Off unless an address is configured, and on its own listener when it is.
 * Never mounted on the API mux: /debug/pprof hands out a heap dump, the
 * command line the process was started with, and a CPU profile that stalls
 * nothing but costs real time to take. That is an operator's tool, published
 * on a loopback or an internal address, not a route on a surface the internet
 * can reach.
 *
 * The handler is here rather than in main so both binaries get the same one,
 * and so it can be tested without starting a process.
 */

// ProfilingHandler serves the runtime profiles under /debug/pprof/.
func ProfilingHandler() http.Handler {
	mux := http.NewServeMux()

	// Registered explicitly rather than by importing net/http/pprof for its
	// side effect on DefaultServeMux: an init() that mounts debug routes on a
	// mux somebody else might serve is exactly the accident this avoids.
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	return mux
}

// ProfilingServer builds the listener for ProfilingHandler.
//
// It has no write timeout on purpose: `go tool pprof -seconds=60` holds the
// response open for as long as it is sampling, and a timeout would cut every
// long profile off at the knees. The address is the protection here, not the
// deadline.
func ProfilingServer(addr string, logger *slog.Logger) *http.Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &http.Server{
		Addr:              addr,
		Handler:           ProfilingHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
}
