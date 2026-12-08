package metrics

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/catalog"
	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/server"
	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/upstream"
)

// Metrics records into its own registry. Its labels take a fixed set of
// values: never a token, a caller or an upstream tool's name. What is
// recorded of one upstream server is recorded through its Upstream (see
// For), labelled with the upstream's name as configured.
type Metrics struct {
	reg           *prometheus.Registry
	calls         *prometheus.CounterVec
	duration      *prometheus.HistogramVec
	builds        *prometheus.CounterVec
	buildDuration *prometheus.HistogramVec
	searches      *prometheus.CounterVec
	upstream      *prometheus.CounterVec
	upstreamTime  *prometheus.HistogramVec
	rejected      prometheus.Counter
	inFlight      prometheus.Gauge
	stale         *prometheus.CounterVec
	handshakes    *prometheus.CounterVec
	ttl           time.Duration
	now           func() time.Time
}

// Label names.
const (
	labelTool     = "tool"
	labelOutcome  = "outcome"
	labelOp       = "op"
	labelUpstream = "upstream"
)

// Outcomes of a catalog build.
const (
	BuildOK          = "ok"
	BuildLexicalOnly = "lexical_only"
	BuildError       = "error"
)

// Options configures Metrics. A nil *Options is valid.
type Options struct {
	// TTL is the catalogs' TTL: a catalog served older than it is stale.
	// Zero means catalog.DefaultTTL.
	TTL time.Duration
	// Now returns the time; nil means time.Now.
	Now func() time.Time
}

// servedWindow is how long the age of a catalog served is remembered for
// mcp_toolsearch_catalog_served_age_seconds: between one and two of them.
const servedWindow = time.Minute

// Buckets, in seconds: of a tool call or upstream operation, which may take
// as long as the call timeout, and of a catalog build, bounded by the list
// timeout.
//
//nolint:gochecknoglobals // constant bucket bounds
var (
	callBuckets  = []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 120}
	buildBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 15, 20, 30}
)

// New returns metrics in a fresh registry, with the Go runtime and process
// collectors.
func New(opts *Options) *Metrics {
	var o Options
	if opts != nil {
		o = *opts
	}
	if o.TTL <= 0 {
		o.TTL = catalog.DefaultTTL
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	m := &Metrics{
		reg: prometheus.NewRegistry(),
		calls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mcp_toolsearch_tool_calls_total",
			Help: "Tool calls by tool and outcome: ok, tool_error, upstream_error when the upstream failed " +
				"rather than the tool, invalid_arguments when the proxy refused arguments that do not fit the " +
				"tool's input schema, wrong_tool when it refused a tool that may do more than the call tool " +
				"used allows, or error.",
		}, []string{labelUpstream, labelTool, labelOutcome}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "mcp_toolsearch_tool_call_duration_seconds", Help: "How long tool calls take, by tool.",
			Buckets: callBuckets,
		}, []string{labelUpstream, labelTool}),
		builds: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mcp_toolsearch_catalog_builds_total",
			Help: "Catalog builds by outcome: ok, lexical_only when the tools could not be embedded, or error.",
		}, []string{labelUpstream, labelOutcome}),
		buildDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "mcp_toolsearch_catalog_build_duration_seconds",
			Help: "How long catalog builds take, listing included, failed ones too.", Buckets: buildBuckets,
		}, []string{labelUpstream}),
		searches: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mcp_toolsearch_searches_total", Help: "Searches by mode: hybrid or lexical.",
		}, []string{labelUpstream, "mode"}),
		upstream: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mcp_toolsearch_upstream_requests_total",
			Help: "Operations upstream by op (list, call) and outcome: ok, or why no answer came " +
				"(answered, timeout, refused, unauthorized, dropped, too_large).",
		}, []string{labelUpstream, labelOp, labelOutcome}),
		upstreamTime: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "mcp_toolsearch_upstream_request_duration_seconds",
			Help:    "How long operations upstream take, by op, a listing's retries included.",
			Buckets: callBuckets,
		}, []string{labelUpstream, labelOp}),
		rejected: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "mcp_toolsearch_requests_rejected_total",
			Help: "Requests refused with 503 because as many as -max-in-flight, or -max-in-flight-bytes of bodies, were being served.",
		}),
		inFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "mcp_toolsearch_in_flight", Help: "Requests the MCP endpoints are serving.",
		}),
		stale: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mcp_toolsearch_catalog_stale_served_total",
			Help: "Catalogs served older than -catalog-ttl, as while listing them again fails.",
		}, []string{labelUpstream}),
		handshakes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mcp_toolsearch_handshakes_without_instructions_total",
			Help: "Handshakes answered without the upstream's instructions, for want of the caller's catalog.",
		}, []string{labelUpstream}),
		ttl: o.TTL, now: o.Now,
	}
	m.reg.MustRegister(m.calls, m.duration, m.builds, m.buildDuration, m.searches, m.upstream, m.upstreamTime,
		m.rejected, m.inFlight, m.stale, m.handshakes,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

// Source says where an Upstream reads what it does not record itself. A
// nil *Source is valid.
type Source struct {
	// Catalogs reports how many catalogs of the upstream are kept, and
	// MaxTools how many tools the largest one served holds (see
	// catalog.Store.MaxTools); nil reports 0.
	Catalogs, MaxTools func() int
}

// Upstream records what the proxy does for one upstream server.
type Upstream struct {
	m      *Metrics
	name   string
	served window
}

// For returns the recorder of the upstream server configured as name,
// reading the gauges it does not record itself from src. Call it once for
// each name.
func (m *Metrics) For(name string, src *Source) *Upstream {
	var s Source
	if src != nil {
		s = *src
	}
	zero := func() int { return 0 }
	if s.Catalogs == nil {
		s.Catalogs = zero
	}
	if s.MaxTools == nil {
		s.MaxTools = zero
	}
	u := &Upstream{m: m, name: name}
	u.served.start = m.now()
	labels := prometheus.Labels{labelUpstream: name}
	m.reg.MustRegister(
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "mcp_toolsearch_catalogs", Help: "Catalogs kept, one per caller.", ConstLabels: labels,
		}, func() float64 { return float64(s.Catalogs()) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name:        "mcp_toolsearch_catalog_tools",
			Help:        "Tools in the largest catalog that would be served, whichever caller listed last.",
			ConstLabels: labels,
		}, func() float64 { return float64(s.MaxTools()) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name:        "mcp_toolsearch_catalog_served_age_seconds",
			Help:        "Age of the oldest catalog served in the last minute or two; 0 when none was.",
			ConstLabels: labels,
		}, func() float64 { return u.served.value(m.now()).Seconds() }),
	)
	// Every outcome starts at zero, so that rate and increase see the first
	// failure of a kind, and the end of an outage.
	for _, outcome := range []string{BuildOK, BuildLexicalOnly, BuildError} {
		m.builds.WithLabelValues(name, outcome)
	}
	for _, op := range []string{upstream.OpList, upstream.OpCall} {
		for _, outcome := range []string{
			upstream.OutcomeOK, upstream.ClassAnswered, upstream.ClassTimeout, upstream.ClassRefused,
			upstream.ClassUnauthorized, upstream.ClassDropped, upstream.ClassTooLarge,
		} {
			m.upstream.WithLabelValues(name, op, outcome)
		}
	}
	m.stale.WithLabelValues(name)
	m.handshakes.WithLabelValues(name)
	return u
}

// BuildInfo records the version the proxy was built as. Call it once.
func (m *Metrics) BuildInfo(version string) {
	info := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "mcp_toolsearch_build_info", Help: "Always 1, labelled with the proxy's version.",
		ConstLabels: prometheus.Labels{"version": version},
	})
	info.Set(1)
	m.reg.MustRegister(info)
}

// Build records a catalog build of n tools that took took: err, when not
// nil, either failed it (n is 0) or left it lexical only.
func (u *Upstream) Build(n int, took time.Duration, err error) {
	u.m.buildDuration.WithLabelValues(u.name).Observe(took.Seconds())
	switch {
	case err == nil:
		u.m.builds.WithLabelValues(u.name, BuildOK).Inc()
	case n > 0:
		u.m.builds.WithLabelValues(u.name, BuildLexicalOnly).Inc()
	default:
		u.m.builds.WithLabelValues(u.name, BuildError).Inc()
	}
}

// Serve records a catalog served at age.
func (u *Upstream) Serve(age time.Duration) {
	if age >= u.m.ttl {
		u.m.stale.WithLabelValues(u.name).Inc()
	}
	u.served.observe(u.m.now(), age)
}

// Request records an operation upstream, as upstream.Options.OnRequest is
// told of it.
func (u *Upstream) Request(op, outcome string, took time.Duration) {
	u.m.upstream.WithLabelValues(u.name, op, outcome).Inc()
	u.m.upstreamTime.WithLabelValues(u.name, op).Observe(took.Seconds())
}

// Rejected records a request refused for want of a slot.
func (m *Metrics) Rejected() { m.rejected.Inc() }

// InFlight records a request starting (1) or finishing (-1).
func (m *Metrics) InFlight(delta int) { m.inFlight.Add(float64(delta)) }

// MissedInstructions records a handshake answered without the upstream's
// instructions.
func (u *Upstream) MissedInstructions() { u.m.handshakes.WithLabelValues(u.name).Inc() }

// Search records the mode of a search.
func (u *Upstream) Search(mode string) { u.m.searches.WithLabelValues(u.name, mode).Inc() }

// Handler serves the metrics.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{Registry: m.reg})
}

// Middleware records every tools/call the upstream's server receives, by tool for the
// server's own and as server.Unknown for any other name.
func (u *Upstream) Middleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, ok := req.(*mcp.CallToolRequest)
			if method != "tools/call" || !ok || call.Params == nil {
				return next(ctx, method, req)
			}
			name := server.ToolName(call.Params.Name)
			start := time.Now()
			res, err := next(ctx, method, req)
			u.m.calls.WithLabelValues(u.name, name, server.Outcome(ctx, res, err)).Inc()
			u.m.duration.WithLabelValues(u.name, name).Observe(time.Since(start).Seconds())
			return res, err
		}
	}
}

// window keeps the largest age observed in the current servedWindow and in
// the one before it.
type window struct {
	mu        sync.Mutex
	start     time.Time
	cur, prev time.Duration
}

func (w *window) observe(now time.Time, age time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.roll(now)
	w.cur = max(w.cur, age)
}

func (w *window) value(now time.Time) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.roll(now)
	return max(w.cur, w.prev)
}

// roll moves the window on to now.
func (w *window) roll(now time.Time) {
	switch elapsed := now.Sub(w.start); {
	case elapsed >= 2*servedWindow:
		w.start, w.cur, w.prev = now, 0, 0
	case elapsed >= servedWindow:
		w.start, w.cur, w.prev = w.start.Add(servedWindow), 0, w.cur
	}
}
