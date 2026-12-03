// Package metrics defines the gateway's Prometheus series.
package metrics

import "github.com/prometheus/client_golang/prometheus"

// Label cardinality is bounded on purpose: key names and aliases come from config,
// never from request input, so a client cannot blow up the series count.
type Metrics struct {
	Requests      *prometheus.CounterVec   // alias, key, code
	Latency       *prometheus.HistogramVec // alias, stream
	TTFT          *prometheus.HistogramVec // alias
	Upstream      *prometheus.CounterVec   // provider, outcome
	UpstreamLat   *prometheus.HistogramVec // provider
	Fallbacks     *prometheus.CounterVec   // from, to
	Tokens        *prometheus.CounterVec   // key, provider, direction
	CostUSD       *prometheus.CounterVec   // key, provider
	CacheHits     prometheus.Counter
	CacheMisses   prometheus.Counter
	BreakerState  *prometheus.GaugeVec   // provider
	RateLimited   *prometheus.CounterVec // key
	BudgetBlocked *prometheus.CounterVec // key
}

func New(reg prometheus.Registerer) *Metrics {
	buckets := []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60}
	m := &Metrics{
		Requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "switchyard_requests_total", Help: "Client requests by alias, key and HTTP status."}, []string{"alias", "key", "code"}),
		Latency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "switchyard_request_duration_seconds", Help: "End-to-end request latency.", Buckets: buckets}, []string{"alias", "stream"}),
		TTFT: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "switchyard_time_to_first_token_seconds", Help: "Time to first streamed chunk.", Buckets: buckets}, []string{"alias"}),
		Upstream: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "switchyard_upstream_attempts_total", Help: "Attempts against each provider."}, []string{"provider", "outcome"}),
		UpstreamLat: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "switchyard_upstream_duration_seconds", Help: "Latency of each upstream attempt.", Buckets: buckets}, []string{"provider"}),
		Fallbacks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "switchyard_fallbacks_total", Help: "Times routing moved to the next target."}, []string{"from", "to"}),
		Tokens: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "switchyard_tokens_total", Help: "Tokens by key, provider and direction."}, []string{"key", "provider", "direction"}),
		CostUSD: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "switchyard_cost_usd_total", Help: "Estimated spend in USD."}, []string{"key", "provider"}),
		CacheHits:   prometheus.NewCounter(prometheus.CounterOpts{Name: "switchyard_cache_hits_total", Help: "Cache hits."}),
		CacheMisses: prometheus.NewCounter(prometheus.CounterOpts{Name: "switchyard_cache_misses_total", Help: "Cache misses on cacheable requests."}),
		BreakerState: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "switchyard_circuit_state", Help: "0 closed, 1 half-open, 2 open."}, []string{"provider"}),
		RateLimited: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "switchyard_rate_limited_total", Help: "Requests rejected by rate limit."}, []string{"key"}),
		BudgetBlocked: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "switchyard_budget_exceeded_total", Help: "Requests rejected because the key spent its budget."}, []string{"key"}),
	}
	reg.MustRegister(m.Requests, m.Latency, m.TTFT, m.Upstream, m.UpstreamLat, m.Fallbacks,
		m.Tokens, m.CostUSD, m.CacheHits, m.CacheMisses, m.BreakerState, m.RateLimited, m.BudgetBlocked)
	return m
}
