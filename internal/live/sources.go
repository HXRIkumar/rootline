package live

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/HXRIkumar/rootline/internal/kube"
)

const (
	maxLogLines = 20_000
	maxTraces   = 120 // per service; Jaeger needs many seconds for more on a busy cluster
)

var client = &http.Client{Timeout: 60 * time.Second}

// get reads JSON from one of the monitoring systems.
func get(ctx context.Context, base, path string, query url.Values, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+path+"?"+query.Encode(), nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("%s: %s: %s", path, res.Status, text)
	}
	return json.NewDecoder(res.Body).Decode(into)
}

// current lists the objects that say how healthy things are. Their settings also come from the history,
// but their status only from here.
func (c Cluster) current(ctx context.Context, namespaces []string, now time.Time) ([][]driver.Value, error) {
	var out [][]driver.Value
	for _, res := range []schema.GroupVersionResource{
		{Version: "v1", Resource: "pods"},
		{Group: "apps", Version: "v1", Resource: "replicasets"},
		{Group: "apps", Version: "v1", Resource: "deployments"},
		{Group: "apps", Version: "v1", Resource: "statefulsets"},
	} {
		for _, ns := range namespaces {
			found, err := c.Kube.Resource(res).Namespace(ns).List(ctx, metav1.ListOptions{})
			if err != nil {
				return nil, err
			}
			for _, o := range found.Items {
				if o.GetKind() == "ReplicaSet" && kube.Number(o.Object, "status", "replicas") == 0 && old(o, now) {
					continue // long retired
				}
				unstructured.RemoveNestedField(o.Object, "metadata", "managedFields")
				body, err := o.MarshalJSON()
				if err != nil {
					return nil, err
				}
				out = append(out, []driver.Value{now.UTC(), o.GetKind(), o.GetNamespace(), o.GetName(), string(body)})
			}
		}
	}
	return out, nil
}

func old(o unstructured.Unstructured, now time.Time) bool {
	return now.Sub(o.GetCreationTimestamp().Time) > 24*time.Hour
}

func (c Cluster) events(ctx context.Context, namespaces []string, from time.Time) ([][]driver.Value, error) {
	var out [][]driver.Value
	for _, ns := range namespaces {
		found, err := c.Kube.Resource(schema.GroupVersionResource{Version: "v1", Resource: "events"}).Namespace(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		for _, o := range found.Items {
			at := o.GetCreationTimestamp().UTC()
			for _, field := range []string{"lastTimestamp", "eventTime"} {
				if t, err := time.Parse(time.RFC3339Nano, kube.Text(o.Object, field)); err == nil {
					at = t.UTC()
					break
				}
			}
			if at.Before(from) {
				continue
			}
			count, _, _ := unstructured.NestedInt64(o.Object, "count")
			out = append(out, []driver.Value{at, ns, kube.Text(o.Object, "reason"), kube.Text(o.Object, "message"), kube.Text(o.Object, "type"),
				int32(max(1, min(count, math.MaxInt32))), kube.Text(o.Object, "involvedObject", "kind"), kube.Text(o.Object, "involvedObject", "name"),
				kube.Text(o.Object, "source", "component")})
		}
	}
	return out, nil
}

func (c Cluster) logs(ctx context.Context, namespaces []string, from, to time.Time) ([][]driver.Value, error) {
	var reply struct {
		Data struct {
			Result []struct {
				Stream map[string]string `json:"stream"`
				Values [][]string        `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	const page = 5000 // Loki's own limit
	var out [][]driver.Value
	end := to
	for len(out) < maxLogLines {
		reply.Data.Result = nil
		if err := get(ctx, c.Loki, "/loki/api/v1/query_range", url.Values{
			"query": {`{namespace=~"` + strings.Join(namespaces, "|") + `"}`}, "limit": {strconv.Itoa(page)}, "direction": {"backward"},
			"start": {strconv.FormatInt(from.UnixNano(), 10)}, "end": {strconv.FormatInt(end.UnixNano(), 10)},
		}, &reply); err != nil {
			return nil, err
		}
		n, oldest := 0, end
		for _, s := range reply.Data.Result {
			for _, v := range s.Values {
				ns, err := strconv.ParseInt(v[0], 10, 64)
				if err != nil {
					return nil, err
				}
				at := time.Unix(0, ns).UTC()
				if at.Before(oldest) {
					oldest = at
				}
				out = append(out, []driver.Value{at, s.Stream["app"], level(v[1], s.Stream["detected_level"]), v[1], s.Stream["namespace"], s.Stream["pod"], nil, nil})
				n++
			}
		}
		if n < page || !oldest.Before(end) {
			break
		}
		end = oldest
	}
	return out, nil
}

// level reads the severity from a JSON log line, or takes Loki's guess.
func level(line, guess string) string {
	var fields map[string]any
	if strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &fields) == nil {
		for _, key := range []string{"severity", "level"} {
			if s, ok := fields[key].(string); ok {
				return strings.ToUpper(s)
			}
		}
	}
	return strings.ToUpper(guess)
}

type attribute struct {
	Key   string `json:"key"`
	Value map[string]any
}

func flat(list []attribute) map[string]string {
	out := map[string]string{}
	for _, a := range list {
		for _, v := range a.Value {
			out[a.Key] = fmt.Sprint(v)
		}
	}
	return out
}

func (c Cluster) traces(ctx context.Context, from, to time.Time) ([][]driver.Value, error) {
	var names struct {
		Services []string `json:"services"`
	}
	if err := get(ctx, c.Jaeger, "/api/v3/services", nil, &names); err != nil {
		return nil, err
	}
	sort.Strings(names.Services)
	seen := map[string]bool{}
	var out [][]driver.Value
	for _, service := range names.Services {
		if service == "jaeger" {
			continue
		}
		var reply struct {
			Result struct {
				ResourceSpans []struct {
					Resource struct {
						Attributes []attribute `json:"attributes"`
					} `json:"resource"`
					ScopeSpans []struct {
						Spans []span `json:"spans"`
					} `json:"scopeSpans"`
				} `json:"resourceSpans"`
			} `json:"result"`
		}
		err := get(ctx, c.Jaeger, "/api/v3/traces", url.Values{
			"query.service_name": {service}, "query.search_depth": {strconv.Itoa(maxTraces)},
			"query.start_time_min": {from.UTC().Format(time.RFC3339Nano)}, "query.start_time_max": {to.UTC().Format(time.RFC3339Nano)},
		}, &reply)
		if err != nil && strings.Contains(err.Error(), "404") {
			continue // no traces from this service in the period
		}
		if err != nil {
			return out, fmt.Errorf("%s: %w", service, err) // with the services that did answer
		}
		for _, rs := range reply.Result.ResourceSpans {
			name := flat(rs.Resource.Attributes)["service.name"]
			for _, ss := range rs.ScopeSpans {
				for _, s := range ss.Spans {
					if key := s.TraceID + s.SpanID; !seen[key] { // a trace is found once for each of its services
						seen[key] = true
						row, err := s.row(name)
						if err != nil {
							return nil, err
						}
						out = append(out, row)
					}
				}
			}
		}
	}
	return out, nil
}

type span struct {
	TraceID      string      `json:"traceId"`
	SpanID       string      `json:"spanId"`
	ParentSpanID string      `json:"parentSpanId"`
	Name         string      `json:"name"`
	Kind         json.Number `json:"kind"`
	Start        string      `json:"startTimeUnixNano"`
	End          string      `json:"endTimeUnixNano"`
	Attributes   []attribute `json:"attributes"`
	Events       []struct {
		Name       string      `json:"name"`
		Attributes []attribute `json:"attributes"`
	} `json:"events"`
	Status struct {
		Code    json.Number `json:"code"`
		Message string      `json:"message"`
	} `json:"status"`
}

var kinds = map[string]string{"1": "Internal", "2": "Server", "3": "Client", "4": "Producer", "5": "Consumer"}

func (s span) row(service string) ([]driver.Value, error) {
	start, err1 := strconv.ParseInt(s.Start, 10, 64)
	end, err2 := strconv.ParseInt(s.End, 10, 64)
	if err := errors.Join(err1, err2); err != nil {
		return nil, fmt.Errorf("span %s: %w", s.SpanID, err)
	}
	status := "Unset"
	switch s.Status.Code.String() {
	case "1":
		status = "Ok"
	case "2":
		status = "Error"
	}
	attributes, _ := json.Marshal(flat(s.Attributes))
	var exceptions driver.Value
	for _, e := range s.Events {
		if e.Name == "exception" {
			text, _ := json.Marshal(flat(e.Attributes))
			exceptions = string(text)
		}
	}
	return []driver.Value{time.Unix(0, start).UTC(), s.TraceID, s.SpanID, s.ParentSpanID, s.Name, kinds[s.Kind.String()], service,
		float64(end-start) / 1e6, status, s.Status.Message, string(attributes), exceptions}, nil
}

// watched are the metrics worth copying: what a workload uses, whether it is healthy, and how its
// requests are doing. %s is the list of namespaces.
var watched = []struct{ name, kind, label, query string }{
	{"container_memory_working_set_bytes", "pod", "pod", `sum by (namespace, pod) (container_memory_working_set_bytes{namespace=~"%s", container!=""})`},
	{"container_memory_limit_bytes", "pod", "pod", `sum by (namespace, pod) (kube_pod_container_resource_limits{namespace=~"%s", resource="memory"})`},
	{"container_cpu_cores", "pod", "pod", `sum by (namespace, pod) (rate(container_cpu_usage_seconds_total{namespace=~"%s", container!=""}[1m]))`},
	{"container_restarts", "pod", "pod", `sum by (namespace, pod) (kube_pod_container_status_restarts_total{namespace=~"%s"})`},
	{"replicas_wanted", "deployment", "deployment", `kube_deployment_spec_replicas{namespace=~"%s"}`},
	{"replicas_available", "deployment", "deployment", `kube_deployment_status_replicas_available{namespace=~"%s"}`},
	{"requests_per_second", "service", "service_name", `sum by (service_name) (rate(traces_span_metrics_calls_total{span_kind="SPAN_KIND_SERVER"}[1m]))`},
	{"failed_requests_per_second", "service", "service_name", `sum by (service_name) (rate(traces_span_metrics_calls_total{status_code="STATUS_CODE_ERROR"}[1m]))`},
	{"request_p95_ms", "service", "service_name", `histogram_quantile(0.95, sum by (service_name, le) (rate(traces_span_metrics_duration_milliseconds_bucket[1m])))`},
}

func (c Cluster) metrics(ctx context.Context, namespaces []string, from, to time.Time) ([][]driver.Value, error) {
	var out [][]driver.Value
	for _, m := range watched {
		query := m.query
		if strings.Contains(query, "%s") {
			query = fmt.Sprintf(query, strings.Join(namespaces, "|"))
		}
		var reply struct {
			Data struct {
				Result []struct {
					Metric map[string]string `json:"metric"`
					Values [][2]any          `json:"values"`
				} `json:"result"`
			} `json:"data"`
		}
		if err := get(ctx, c.Prometheus, "/api/v1/query_range", url.Values{"query": {query}, "step": {"15"},
			"start": {strconv.FormatInt(from.Unix(), 10)}, "end": {strconv.FormatInt(to.Unix(), 10)}}, &reply); err != nil {
			return nil, err
		}
		for _, series := range reply.Data.Result {
			for _, v := range series.Values {
				at, ok := v[0].(float64)
				text, ok2 := v[1].(string)
				value, err := strconv.ParseFloat(text, 64)
				if !ok || !ok2 || err != nil {
					return nil, fmt.Errorf("%s: unexpected value %v", m.name, v)
				}
				if math.IsNaN(value) || math.IsInf(value, 0) {
					continue
				}
				out = append(out, []driver.Value{time.UnixMilli(int64(at * 1000)).UTC(), m.name, value, m.kind, series.Metric[m.label],
					null(series.Metric["namespace"]), nil, nil, nil, nil})
			}
		}
	}
	return out, nil
}
