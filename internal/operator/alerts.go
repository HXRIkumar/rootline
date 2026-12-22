package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

var web = &http.Client{Timeout: 15 * time.Second}

// Prometheus is the address of a Prometheus server.
type Prometheus string

type sample struct {
	Metric map[string]string `json:"metric"`
	Value  [2]any            `json:"value"`
}

func (p Prometheus) query(ctx context.Context, query string, at time.Time) ([]sample, error) {
	values := url.Values{"query": {query}, "time": {strconv.FormatInt(at.Unix(), 10)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(string(p), "/")+"/api/v1/query?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := web.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus: %s", res.Status)
	}
	var reply struct {
		Data struct {
			Result []sample `json:"result"`
		} `json:"data"`
	}
	err = json.NewDecoder(res.Body).Decode(&reply)
	return reply.Data.Result, err
}

// Firing returns which of these alerts are firing in a namespace.
func (p Prometheus) Firing(ctx context.Context, namespace string, alerts []string) ([]string, error) {
	found, err := p.query(ctx, fmt.Sprintf(`ALERTS{alertstate="firing", namespace=%q}`, namespace), time.Now())
	if err != nil {
		return nil, err
	}
	var firing []string
	for _, s := range found {
		if name := s.Metric["alertname"]; slices.Contains(alerts, name) && !slices.Contains(firing, name) {
			firing = append(firing, name)
		}
	}
	slices.Sort(firing)
	return firing, nil
}

// Requests counts what a service answered in the period that ends at a moment.
func (p Prometheus) Requests(ctx context.Context, service string, end time.Time, period time.Duration) (all, failed float64, err error) {
	count := func(more string) (float64, error) {
		found, err := p.query(ctx, fmt.Sprintf(`sum(increase(traces_span_metrics_calls_total{span_kind="SPAN_KIND_SERVER", service_name=%q%s}[%ds]))`,
			service, more, int(period.Seconds())), end)
		if err != nil || len(found) == 0 {
			return 0, err // a service without requests has no series
		}
		text, _ := found[0].Value[1].(string)
		return strconv.ParseFloat(text, 64)
	}
	if all, err = count(""); err != nil {
		return 0, 0, err
	}
	failed, err = count(`, status_code="STATUS_CODE_ERROR"`)
	return all, failed, err
}
