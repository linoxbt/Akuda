package gateway

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

var latencyBuckets = []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

// Metrics serves its counters in the Prometheus text format.
type Metrics struct {
	mu       sync.Mutex
	counters map[string]int64 // series, with its labels, to value
	buckets  []int64
	sum      float64
	answers  int64

	// Copies is nil if there is no second bucket. It is set before the first request.
	Copies interface {
		Waiting() int
		Done() (copied, failed int64)
	}
}

func NewMetrics() *Metrics {
	return &Metrics{counters: map[string]int64{}, buckets: make([]int64, len(latencyBuckets))}
}

func (m *Metrics) count(e *entry, decision string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counters[fmt.Sprintf(`akuda_gateway_requests_total{decision=%q,action=%q,code="%d"}`, decision, e.action, e.status)]++
	m.counters[`akuda_gateway_bytes_total{direction="in"}`] += e.in.Load()
	m.counters[`akuda_gateway_bytes_total{direction="out"}`] += e.out
	if decision == "refuse" && e.method != http.MethodGet && e.method != http.MethodHead {
		machine := e.machine
		if machine == "" {
			machine = "unknown"
		}
		m.counters[fmt.Sprintf(`akuda_gateway_refused_writes_total{machine=%q}`, machine)]++
	}
}

func (m *Metrics) bucketAnswered(took time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := took.Seconds()
	for i, limit := range latencyBuckets {
		if s <= limit {
			m.buckets[i]++
		}
	}
	m.sum += s
	m.answers++
}

func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	series := make([]string, 0, len(m.counters))
	for s := range m.counters {
		series = append(series, s)
	}
	sort.Strings(series)
	last := ""
	for _, s := range series {
		if name, _, _ := strings.Cut(s, "{"); name != last {
			fmt.Fprintf(w, "# TYPE %s counter\n", name)
			last = name
		}
		fmt.Fprintf(w, "%s %d\n", s, m.counters[s])
	}
	if m.Copies != nil {
		copied, failed := m.Copies.Done()
		fmt.Fprintf(w, "# TYPE akuda_gateway_copies_waiting gauge\nakuda_gateway_copies_waiting %d\n", m.Copies.Waiting())
		fmt.Fprintf(w, "# TYPE akuda_gateway_copied_total counter\nakuda_gateway_copied_total %d\n", copied)
		fmt.Fprintf(w, "# TYPE akuda_gateway_copy_failures_total counter\nakuda_gateway_copy_failures_total %d\n", failed)
	}
	const h = "akuda_gateway_bucket_latency_seconds"
	fmt.Fprintf(w, "# TYPE %s histogram\n", h)
	for i, limit := range latencyBuckets {
		fmt.Fprintf(w, "%s_bucket{le=\"%g\"} %d\n", h, limit, m.buckets[i])
	}
	fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n%s_sum %g\n%s_count %d\n", h, m.answers, h, m.sum, h, m.answers)
}
