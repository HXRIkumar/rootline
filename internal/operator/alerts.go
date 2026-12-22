package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

var web = &http.Client{Timeout: 15 * time.Second}

// Prometheus asks a Prometheus server which alerts are firing.
func Prometheus(base string) func(context.Context, string, []string) ([]string, error) {
	return func(ctx context.Context, namespace string, alerts []string) ([]string, error) {
		query := url.Values{"query": {fmt.Sprintf(`ALERTS{alertstate="firing", namespace=%q}`, namespace)}}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/v1/query?"+query.Encode(), nil)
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
				Result []struct {
					Metric map[string]string `json:"metric"`
				} `json:"result"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
			return nil, err
		}
		var firing []string
		for _, r := range reply.Data.Result {
			if name := r.Metric["alertname"]; slices.Contains(alerts, name) && !slices.Contains(firing, name) {
				firing = append(firing, name)
			}
		}
		slices.Sort(firing)
		return firing, nil
	}
}
