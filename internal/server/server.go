// Package server exposes the OpenAI-compatible HTTP API.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/ftzparadevs/switchyard/internal/api"
	"github.com/ftzparadevs/switchyard/internal/cache"
	"github.com/ftzparadevs/switchyard/internal/config"
	"github.com/ftzparadevs/switchyard/internal/metrics"
	"github.com/ftzparadevs/switchyard/internal/provider"
	"github.com/ftzparadevs/switchyard/internal/ratelimit"
	"github.com/ftzparadevs/switchyard/internal/router"
)

const maxBody = 4 << 20 // 4 MiB of chat is far beyond any context window

type Server struct {
	cfg     *config.Config
	router  *router.Router
	keys    map[[32]byte]config.Key
	limiter *ratelimit.Limiter
	cache   *cache.LRU
	m       *metrics.Metrics
	reg     *prometheus.Registry
	log     *slog.Logger

	mu    sync.Mutex
	spent map[string]float64 // ponytail: in-memory spend, resets on restart; persist when budgets must survive deploys (ADR 0004)
}

// New wires providers, routes and middleware from cfg.
func New(cfg *config.Config, log *slog.Logger) (*Server, error) {
	reg := prometheus.NewRegistry()
	reg.MustRegister(prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	m := metrics.New(reg)

	client := &http.Client{Transport: &http.Transport{
		MaxIdleConnsPerHost: 100, // the default of 2 serializes a busy gateway on TLS handshakes
		IdleConnTimeout:     90 * time.Second,
		ForceAttemptHTTP2:   true,
	}}
	provs := map[string]provider.Provider{}
	breakers := map[string]*router.Breaker{}
	for _, p := range cfg.Providers {
		switch p.Type {
		case "openai":
			provs[p.Name] = &provider.OpenAI{ProviderName: p.Name, BaseURL: p.BaseURL, APIKey: p.APIKey, Client: client}
		case "anthropic":
			mt := p.DefaultMaxTokens
			if mt == 0 {
				mt = 1024
			}
			provs[p.Name] = &provider.Anthropic{ProviderName: p.Name, BaseURL: p.BaseURL, APIKey: p.APIKey, DefaultMaxTokens: mt, Client: client}
		case "mock":
			provs[p.Name] = &provider.Mock{ProviderName: p.Name, Latency: p.Latency, FailStatus: p.FailStatus}
		}
		breakers[p.Name] = router.NewBreaker(cfg.Breaker.Threshold, cfg.Breaker.Cooldown)
		m.BreakerState.WithLabelValues(p.Name).Set(0)
	}
	routes := map[string][]router.Target{}
	for alias, rs := range cfg.Routes {
		for _, r := range rs {
			for name, p := range provs {
				if len(r.Target) > len(name) && r.Target[:len(name)+1] == name+"/" {
					routes[alias] = append(routes[alias], router.Target{Provider: p, Model: r.Target[len(name)+1:]})
				}
			}
		}
	}
	rt := &router.Router{
		Routes: routes, Providers: provs, Breakers: breakers, Log: log,
		MaxAttempts: cfg.Retry.MaxAttempts, BaseBackoff: cfg.Retry.BaseBackoff, MaxBackoff: cfg.Retry.MaxBackoff,
		Hooks: router.Hooks{
			Attempt: func(t router.Target, err error, d time.Duration) {
				outcome := "ok"
				if err != nil {
					outcome = "error"
					var ue *provider.UpstreamError
					if errors.As(err, &ue) {
						outcome = strconv.Itoa(ue.Status)
					}
				}
				m.Upstream.WithLabelValues(t.Provider.Name(), outcome).Inc()
				m.UpstreamLat.WithLabelValues(t.Provider.Name()).Observe(d.Seconds())
			},
			Fallback: func(from, to router.Target) { m.Fallbacks.WithLabelValues(from.String(), to.String()).Inc() },
			Breaker:  func(p string, s router.BreakerState) { m.BreakerState.WithLabelValues(p).Set(float64(s)) },
		},
	}
	keys := map[[32]byte]config.Key{}
	for _, k := range cfg.Keys {
		keys[sha256.Sum256([]byte(k.Key))] = k
	}
	return &Server{
		cfg: cfg, router: rt, keys: keys, limiter: ratelimit.New(),
		cache: cache.New(cfg.Cache.MaxEntries, cfg.Cache.TTL), m: m, reg: reg, log: log,
		spent: map[string]float64{},
	}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", s.auth(s.chat))
	mux.HandleFunc("GET /v1/models", s.auth(s.models))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.Handle("GET /metrics", promhttp.HandlerFor(s.reg, promhttp.HandlerOpts{}))
	return s.requestID(mux)
}

type ctxKey int

const keyCtx ctxKey = iota

func (s *Server) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" || len(id) > 128 {
			id = fmt.Sprintf("sy-%x", time.Now().UnixNano())
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r)
	})
}

// auth looks keys up by SHA-256, so comparison time does not depend on how many
// leading bytes of a guessed key are right.
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("Authorization")
		if len(tok) > 7 && tok[:7] == "Bearer " {
			tok = tok[7:]
		} else {
			tok = r.Header.Get("x-api-key")
		}
		k, ok := s.keys[sha256.Sum256([]byte(tok))]
		if tok == "" || !ok {
			writeError(w, http.StatusUnauthorized, "invalid_api_key", "missing or invalid API key")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), keyCtx, k)))
	}
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	k := r.Context().Value(keyCtx).(config.Key)
	type model struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		OwnedBy string `json:"owned_by"`
	}
	out := struct {
		Object string  `json:"object"`
		Data   []model `json:"data"`
	}{Object: "list", Data: []model{}}
	for alias := range s.cfg.Routes {
		if len(k.Models) == 0 || slices.Contains(k.Models, alias) {
			out.Data = append(out.Data, model{ID: alias, Object: "model", OwnedBy: "switchyard"})
		}
	}
	slices.SortFunc(out.Data, func(a, b model) int { return cmpStr(a.ID, b.ID) })
	writeJSON(w, http.StatusOK, out)
}

func cmpStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	k := r.Context().Value(keyCtx).(config.Key)
	code := http.StatusOK
	alias := "invalid"
	defer func() { s.m.Requests.WithLabelValues(alias, k.Name, strconv.Itoa(code)).Inc() }()

	var req api.ChatRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	if err := dec.Decode(&req); err != nil {
		code = http.StatusBadRequest
		writeError(w, code, "invalid_request_error", "invalid JSON body: "+err.Error())
		return
	}
	if len(req.Messages) == 0 {
		code = http.StatusBadRequest
		writeError(w, code, "invalid_request_error", "messages must not be empty")
		return
	}
	targets, err := s.router.Resolve(req.Model)
	if err != nil {
		code = http.StatusNotFound
		writeError(w, code, "model_not_found", err.Error())
		return
	}
	if _, isAlias := s.cfg.Routes[req.Model]; isAlias {
		alias = req.Model
	} else {
		alias = "direct" // provider/model passthrough: keep it out of label values
	}
	if len(k.Models) > 0 && !slices.Contains(k.Models, req.Model) {
		code = http.StatusForbidden
		writeError(w, code, "model_not_allowed", fmt.Sprintf("key %q may not use model %q", k.Name, req.Model))
		return
	}
	if ok, wait := s.limiter.Allow(k.Name, k.RPM); !ok {
		code = http.StatusTooManyRequests
		s.m.RateLimited.WithLabelValues(k.Name).Inc()
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		writeError(w, code, "rate_limit_exceeded", "rate limit exceeded for key "+k.Name)
		return
	}
	if k.BudgetUSD > 0 && s.spentBy(k.Name) >= k.BudgetUSD {
		code = http.StatusPaymentRequired
		s.m.BudgetBlocked.WithLabelValues(k.Name).Inc()
		writeError(w, code, "budget_exceeded", fmt.Sprintf("key %q spent its USD %.2f budget", k.Name, k.BudgetUSD))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeouts.Upstream)
	defer cancel()

	if req.Stream {
		code = s.stream(ctx, w, k, alias, targets, &req, start)
		return
	}

	cacheKey := ""
	if cache.Cacheable(&req) {
		cacheKey = cache.Key(req.Model, &req)
		if hit, ok := s.cache.Get(cacheKey); ok {
			s.m.CacheHits.Inc()
			w.Header().Set("X-Switchyard-Cache", "hit")
			writeJSON(w, http.StatusOK, hit)
			s.m.Latency.WithLabelValues(alias, "false").Observe(time.Since(start).Seconds())
			return
		}
		s.m.CacheMisses.Inc()
	}

	resp, res, err := s.router.Chat(ctx, targets, &req)
	if err != nil {
		code = s.writeUpstreamError(w, err)
		s.log.Error("chat failed", "key", k.Name, "model", req.Model, "attempts", res.Attempts, "err", err)
		return
	}
	s.account(k.Name, res.Target, resp.Usage)
	if cacheKey != "" {
		s.cache.Put(cacheKey, resp)
	}
	w.Header().Set("X-Switchyard-Target", res.Target.String())
	w.Header().Set("X-Switchyard-Attempts", strconv.Itoa(res.Attempts))
	writeJSON(w, http.StatusOK, resp)
	s.m.Latency.WithLabelValues(alias, "false").Observe(time.Since(start).Seconds())
	s.log.Info("chat", "key", k.Name, "model", req.Model, "target", res.Target.String(),
		"attempts", res.Attempts, "tokens", resp.Usage.TotalTokens, "ms", time.Since(start).Milliseconds())
}

// stream relays SSE. Fallback is possible only until the first byte reaches the
// client; after that a failure ends the stream with an error event (ADR 0003).
func (s *Server) stream(ctx context.Context, w http.ResponseWriter, k config.Key, alias string,
	targets []router.Target, req *api.ChatRequest, start time.Time) int {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "server_error", "streaming unsupported")
		return http.StatusInternalServerError
	}
	started := false
	var usage api.Usage
	res, err := s.router.Do(ctx, targets, func(ctx context.Context, t router.Target) error {
		err := t.Provider.Stream(ctx, t.Model, req, func(c api.Chunk) error {
			if !started {
				started = true
				h := w.Header()
				h.Set("Content-Type", "text/event-stream")
				h.Set("Cache-Control", "no-cache")
				h.Set("X-Accel-Buffering", "no") // stop nginx-style proxies from buffering the stream
				h.Set("X-Switchyard-Target", t.String())
				w.WriteHeader(http.StatusOK)
				s.m.TTFT.WithLabelValues(alias).Observe(time.Since(start).Seconds())
			}
			if c.Usage != nil {
				usage = *c.Usage
			}
			b, _ := json.Marshal(c)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return err
			}
			flusher.Flush()
			return nil
		})
		if err != nil && started {
			return fmt.Errorf("%w: %w", provider.ErrStreamStarted, err)
		}
		return err
	})
	if res.Target.Provider != nil {
		s.account(k.Name, res.Target, usage)
	}
	s.m.Latency.WithLabelValues(alias, "true").Observe(time.Since(start).Seconds())
	if err != nil {
		s.log.Error("stream failed", "key", k.Name, "model", req.Model, "started", started, "err", err)
		if !started {
			return s.writeUpstreamError(w, err)
		}
		b, _ := json.Marshal(api.Error{Error: api.ErrorBody{Message: err.Error(), Type: "upstream_error"}})
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
		return http.StatusBadGateway
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	flusher.Flush()
	return http.StatusOK
}

func (s *Server) account(key string, t router.Target, u api.Usage) {
	name := t.Provider.Name()
	s.m.Tokens.WithLabelValues(key, name, "input").Add(float64(u.PromptTokens))
	s.m.Tokens.WithLabelValues(key, name, "output").Add(float64(u.CompletionTokens))
	p, ok := s.cfg.Pricing[t.Model]
	if !ok {
		return
	}
	cost := (float64(u.PromptTokens)*p.Input + float64(u.CompletionTokens)*p.Output) / 1e6
	s.m.CostUSD.WithLabelValues(key, name).Add(cost)
	s.mu.Lock()
	s.spent[key] += cost
	s.mu.Unlock()
}

func (s *Server) spentBy(key string) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spent[key]
}

// writeUpstreamError maps the final routing error to what the client should see:
// the upstream's own 4xx when it was the caller's fault, 504 on timeout, else 502.
func (s *Server) writeUpstreamError(w http.ResponseWriter, err error) int {
	var ue *provider.UpstreamError
	switch {
	case errors.As(err, &ue) && ue.Status >= 400 && ue.Status < 500 && !provider.Retryable(err):
		writeError(w, ue.Status, "upstream_error", ue.Error())
		return ue.Status
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "timeout", "upstream timed out")
		return http.StatusGatewayTimeout
	case errors.Is(err, context.Canceled):
		return 499 // client went away; nobody is listening
	default:
		writeError(w, http.StatusBadGateway, "upstream_error", err.Error())
		return http.StatusBadGateway
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, typ, msg string) {
	writeJSON(w, code, api.Error{Error: api.ErrorBody{Message: msg, Type: typ}})
}
