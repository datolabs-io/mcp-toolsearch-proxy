package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/catalog"
	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/embed"
	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/metrics"
	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/server"
	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/upstream"
)

const (
	exitFailure = 1
	exitUsage   = 2
	// fetchTimeout bounds downloading the model.
	fetchTimeout = 30 * time.Minute
)

// version is set at build time with -ldflags "-X main.version=...".
var version = ""

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stderr))
}

func run(args []string, getenv func(string) string, stderr io.Writer) int {
	cfg, err := parseConfig(args, getenv, stderr)
	if err != nil {
		return exitUsage
	}
	logger := newLogger(stderr, cfg.logLevel, cfg.logFormat)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.command == cmdFetchModel {
		return fetchModel(ctx, cfg, logger)
	}
	return serve(ctx, cfg, logger)
}

// newLogger returns a logger writing records from level up to w, as JSON
// when format is logJSON and as text otherwise.
func newLogger(w io.Writer, level slog.Level, format string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}
	if format == logJSON {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

// fetchModel downloads the built-in model into cfg.modelDir.
func fetchModel(ctx context.Context, cfg config, logger *slog.Logger) int {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	src := embed.DefaultSource
	logger.InfoContext(ctx, "fetching model", "model", src.Name, "dir", cfg.modelDir)
	if err := embed.Fetch(ctx, &http.Client{}, src, cfg.modelDir); err != nil {
		logger.ErrorContext(ctx, "fetch model", "err", err)
		return exitFailure
	}
	logger.InfoContext(ctx, "model ready", "model", src.Name, "dir", cfg.modelDir)
	return 0
}

// loadEmbedder loads the embedder cfg names, or returns nil for none.
//
//nolint:ireturn // the store takes any embedder
func loadEmbedder(ctx context.Context, cfg config, logger *slog.Logger) (catalog.Embedder, error) {
	if cfg.embedder == embedNone {
		logger.InfoContext(ctx, "semantic search off: searching lexically only")
		return nil, nil //nolint:nilnil // no embedder is a valid choice
	}
	start := time.Now()
	m, err := embed.LoadStatic(cfg.modelDir, embed.DefaultSource.Name)
	if err != nil {
		return nil, errors.New("the built-in model could not be loaded from " + cfg.modelDir +
			": run mcp-toolsearch-proxy fetch-model, or set -embedder none (" + err.Error() + ")")
	}
	logger.InfoContext(ctx, "model loaded", "model", m.Name(), "dim", m.Dim(),
		"took", time.Since(start).Round(time.Millisecond))
	return m, nil
}

// options returns what cfg configures of the upstream client, the catalog
// store and the server, before metrics are wired to them.
func options(
	cfg config, emb catalog.Embedder, logger *slog.Logger,
) (*upstream.Options, *catalog.StoreOptions, *server.Options) {
	upstreamOpts := &upstream.Options{
		Name: server.Name, Version: buildVersion(), CallTimeout: cfg.callTimeout, Host: cfg.upstreamHost,
		ListRetries: listRetries(cfg.listRetries), ListTimeout: cfg.listTimeout,
		ProtocolVersion: cfg.upstreamProtocol, MaxResponseBytes: cfg.maxResponseBytes, MaxListTools: cfg.maxTools,
	}
	storeOpts := &catalog.StoreOptions{
		Embedder: emb, TTL: cfg.catalogTTL, MaxAge: cfg.catalogMaxAge, MaxSize: cfg.maxCatalogs, Logger: logger,
	}
	opts := &server.Options{
		Version: buildVersion(), Path: cfg.path, Logger: logger, MaxInFlight: cfg.maxInFlight,
		AllowedOrigins: cfg.allowedOrigins, AllowedHosts: cfg.allowedHosts,
		MaxInstructions: cfg.maxInstructions, SearchSchemas: cfg.searchSchemas, HandshakeWait: cfg.handshakeWait,
		WriteTools: cfg.writeTools, MaxInFlightBytes: cfg.maxInFlightBytes,
		MaxBatchCalls: batchCalls(cfg.maxBatchCalls), CallTimeout: cfg.callTimeout,
		MaxResponseBytes: cfg.maxResponseBytes, ShutdownGrace: cfg.shutdownGrace,
	}
	return upstreamOpts, storeOpts, opts
}

// batchCalls is the server's MaxBatchCalls for n, where 0 leaves
// call_read_tools out: the server's zero is the default.
func batchCalls(n int) int {
	if n == 0 {
		return -1
	}
	return n
}

// serve serves the proxy over HTTP, or over standard input and output when
// cfg says so, and metrics on their own address when one is set.
func serve(ctx context.Context, cfg config, logger *slog.Logger) int {
	// A frame may be as large as a request over HTTP may.
	return serveOn(ctx, cfg, logger, &mcp.StdioTransport{MaxLineLength: server.MaxRequestBytes})
}

// serveOn is serve, speaking MCP on stdio rather than over HTTP when cfg's
// transport is stdio.
func serveOn(ctx context.Context, cfg config, logger *slog.Logger, stdio mcp.Transport) int {
	emb, err := loadEmbedder(ctx, cfg, logger)
	if err != nil {
		logger.ErrorContext(ctx, "embedder", "err", err)
		return exitFailure
	}
	upstreamOpts, storeOpts, opts := options(cfg, emb, logger)
	var servers []*http.Server
	var m *metrics.Metrics
	if cfg.metricsAddr != "" {
		m = metrics.New(&metrics.Options{TTL: cfg.catalogTTL})
		m.BuildInfo(buildVersion())
		opts.OnRejected, opts.OnInFlight = m.Rejected, m.InFlight
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", m.Handler())
		servers = append(servers, server.HTTPServer(cfg.metricsAddr, mux))
	}
	routes := make([]server.Route, 0, 1+len(cfg.upstreams))
	for _, u := range cfg.routes() {
		routes = append(routes, newRoute(ctx, u, *upstreamOpts, *storeOpts, logger, m))
	}
	if cfg.transport != transportStdio {
		// The proxy's server comes last, after the metrics' when there is one.
		servers = append(servers, server.HTTPServer(cfg.addr, server.RoutesHandler(opts, routes)))
	}

	listeners, err := listen(ctx, servers)
	if err != nil {
		logger.ErrorContext(ctx, "server stopped", "err", err)
		return exitFailure
	}
	errc := start(servers, listeners)
	if cfg.transport == transportStdio {
		// Stdio serves the default upstream alone (see upstreamsFlag).
		r := routes[0]
		opts.OnSearch, opts.OnMissedInstructions, opts.Middleware = r.OnSearch, r.OnMissedInstructions, r.Middleware
		err = serveStdio(ctx, cfg, logger, listeners, errc, func(ctx context.Context) error {
			return server.Serve(ctx, opts, r.Store, r.Caller, stdio)
		})
	} else {
		metricsAddr := ""
		if len(listeners) > 1 {
			metricsAddr = listeners[0].Addr().String()
		}
		logger.InfoContext(ctx, "listening", "addr", listeners[len(listeners)-1].Addr().String(), "path", cfg.path,
			"metrics", metricsAddr, "upstream", redact(cfg.upstream), "upstreams", len(cfg.upstreams),
			"embedder", cfg.embedder)
		for _, u := range cfg.upstreams {
			logger.InfoContext(ctx, "serving upstream", "name", u.name, "path", routePath(cfg.path, u.name),
				"upstream", redact(u.url))
		}
		select {
		case err = <-errc:
		case <-ctx.Done():
		}
	}
	// Requests running get the grace to finish: closing their connections
	// would cancel tool calls upstream, which may still complete there while
	// the client sees no result.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.shutdownGrace)
	defer cancel()
	var wg sync.WaitGroup
	for _, srv := range servers {
		wg.Go(func() {
			if serr := srv.Shutdown(shutdownCtx); serr != nil {
				_ = srv.Close()
			}
		})
	}
	wg.Wait()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.ErrorContext(ctx, "server stopped", "err", err)
		return exitFailure
	}
	return 0
}

// upstreamRoute is an upstream server the proxy serves, and where.
type upstreamRoute struct {
	name, url, host, path string
}

// routes returns the upstream servers cfg configures: the default first,
// at cfg.path, when -upstream sets one, then the named ones below it.
func (cfg *config) routes() []upstreamRoute {
	var out []upstreamRoute
	if cfg.upstream != "" {
		out = append(
			out,
			upstreamRoute{name: defaultUpstream, url: cfg.upstream, host: cfg.upstreamHost, path: cfg.path},
		)
	}
	for _, u := range cfg.upstreams {
		host := u.host
		if host == "" {
			host = cfg.upstreamHost
		}
		out = append(out, upstreamRoute{name: u.name, url: u.url, host: host, path: routePath(cfg.path, u.name)})
	}
	return out
}

// routePath is where the upstream named name is served, below base.
func routePath(base, name string) string {
	return strings.TrimSuffix(base, "/") + "/" + name
}

// newRoute returns the route serving u: its own upstream client and
// catalog store, which shares the embedder in storeOpts, its own log of
// builds, and its own metrics when m is not nil.
func newRoute(
	ctx context.Context, u upstreamRoute, upstreamOpts upstream.Options, storeOpts catalog.StoreOptions,
	logger *slog.Logger, m *metrics.Metrics,
) server.Route {
	if u.name != defaultUpstream {
		// The default's log stays as it was before there were others.
		logger = logger.With("upstream", u.name)
	}
	upstreamOpts.Host = u.host
	storeOpts.Logger = logger
	var store *catalog.Store
	builds := newBuildLog(logger, buildLogWindow, time.Now)
	storeOpts.OnBuild = func(n int, _ time.Duration, err error) { builds.record(ctx, n, err) }
	r := server.Route{Path: u.path}
	if m != nil {
		rec := m.For(u.name, &metrics.Source{
			Catalogs: func() int { return store.Len() }, MaxTools: func() int { return store.MaxTools() },
		})
		storeOpts.OnBuild = func(n int, took time.Duration, err error) {
			builds.record(ctx, n, err)
			rec.Build(n, took, err)
		}
		storeOpts.OnServe, upstreamOpts.OnRequest = rec.Serve, rec.Request
		r.OnSearch, r.OnMissedInstructions = rec.Search, rec.MissedInstructions
		r.Middleware = []mcp.Middleware{rec.Middleware()}
	}
	client := upstream.New(u.url, &upstreamOpts)
	store = catalog.NewStore(func(ctx context.Context, authorization string) (catalog.Listing, error) {
		l, err := client.List(ctx, authorization)
		return catalog.Listing{Tools: l.Tools, Instructions: l.Instructions}, err
	}, &storeOpts)
	r.Store, r.Caller = store, client
	return r
}

// serveStdio runs serveMCP, the proxy on standard input and output, until
// it ends, as when the client closes its input, or ctx is done, or the
// metrics server, the one in listeners if any, stops.
func serveStdio(
	ctx context.Context, cfg config, logger *slog.Logger, listeners []net.Listener, errc <-chan error,
	serveMCP func(context.Context) error,
) error {
	metricsAddr := ""
	if len(listeners) > 0 {
		metricsAddr = listeners[0].Addr().String()
	}
	logger.InfoContext(ctx, "serving on stdio", "metrics", metricsAddr, "upstream", redact(cfg.upstream),
		"embedder", cfg.embedder)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	ended := make(chan error, 1)
	go func() { ended <- serveMCP(ctx) }()
	select {
	case err := <-ended:
		return err
	case err := <-errc:
		stop()
		return errors.Join(err, <-ended)
	}
}

// listen opens a listener for each server's address, in order, so the log
// can name the addresses bound, a port 0 resolved; on an error it closes
// those it opened.
func listen(ctx context.Context, servers []*http.Server) ([]net.Listener, error) {
	listeners := make([]net.Listener, 0, len(servers))
	for _, srv := range servers {
		l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", srv.Addr)
		if err != nil {
			for _, open := range listeners {
				_ = open.Close()
			}
			return nil, fmt.Errorf("listen: %w", err)
		}
		listeners = append(listeners, l)
	}
	return listeners, nil
}

// start serves each server on its listener, and returns the channel each
// sends its error to when it stops.
func start(servers []*http.Server, listeners []net.Listener) <-chan error {
	errc := make(chan error, len(servers))
	for i, srv := range servers {
		go func() { errc <- srv.Serve(listeners[i]) }()
	}
	return errc
}

// buildVersion is the version set at build time, or the module version Go
// recorded, or "devel".
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "devel"
}

// redact returns raw, a URL, without credentials or a query, for the log.
func redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// listRetries is the upstream.Options value for n retries, where 0 is none.
func listRetries(n int) int {
	if n == 0 {
		return -1
	}
	return n
}
