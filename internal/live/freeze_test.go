package live

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"google.golang.org/protobuf/types/known/timestamppb"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/bus"
	"github.com/HXRIkumar/rootline/internal/evidence"
)

var now = time.Date(2026, 1, 1, 10, 10, 0, 0, time.UTC)

func serve(t *testing.T, replies map[string]string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := replies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, body)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func object(body map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: body}
}

func cluster(t *testing.T) Cluster {
	t.Helper()
	kafka, err := kfake.NewCluster(kfake.NumBrokers(1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(kafka.Close)
	client, err := bus.Connect(kafka.ListenAddrs())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := bus.EnsureTopics(t.Context(), client, bus.Objects); err != nil {
		t.Fatal(err)
	}
	version := func(minute int, value string) *pb.ObjectVersion {
		return &pb.ObjectVersion{At: timestamppb.New(now.Add(time.Duration(minute-10) * time.Minute)), Kind: "ConfigMap", Namespace: "shop", Name: "limits",
			Body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"limits","namespace":"shop"},"data":{"max":"` + value + `"}}`}
	}
	gone := version(5, "1")
	gone.Name, gone.Deleted = "removed", true
	if err := bus.Send(t.Context(), client, bus.Objects, (*pb.ObjectVersion).GetName, version(0, "10"), version(4, "0"), gone); err != nil {
		t.Fatal(err)
	}

	ns := int64(1e9)
	at := now.Add(-3 * time.Minute).Unix()
	span := func(id, parent, name string, kind, status int, ms int64) string {
		return fmt.Sprintf(`{"traceId":"t1","spanId":"%s","parentSpanId":"%s","name":"%s","kind":%d,"startTimeUnixNano":"%d","endTimeUnixNano":"%d","status":{"code":%d,"message":"cart is down"}}`,
			id, parent, name, kind, at*ns, at*ns+ms*1e6, status)
	}
	resource := func(service, spans string) string {
		return `{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"` + service + `"}}]},"scopeSpans":[{"spans":[` + spans + `]}]}`
	}
	jaeger := serve(t, map[string]string{
		"/api/v3/services": `{"services":["web","cart","jaeger"]}`,
		"/api/v3/traces":   `{"result":{"resourceSpans":[` + resource("web", span("a", "", "GET /", 2, 2, 900)) + `,` + resource("cart", span("b", "a", "cart.Get", 2, 2, 800)) + `]}}`,
	})
	loki := serve(t, map[string]string{"/loki/api/v1/query_range": fmt.Sprintf(
		`{"data":{"result":[{"stream":{"app":"cart","pod":"cart-1","namespace":"shop"},"values":[["%d","{\"severity\":\"error\",\"message\":\"limit is 0\"}"]]}]}}`, at*ns)})
	prometheus := serve(t, map[string]string{"/api/v1/query_range": fmt.Sprintf(
		`{"data":{"result":[{"metric":{"pod":"cart-1","namespace":"shop","service_name":"cart","deployment":"cart"},"values":[[%d,"1"],[%d,"NaN"],[%d,"5"]]}]}}`, at-300, at-200, at)})

	kinds := map[schema.GroupVersionResource]string{
		{Version: "v1", Resource: "pods"}: "PodList", {Version: "v1", Resource: "events"}: "EventList",
		{Group: "apps", Version: "v1", Resource: "replicasets"}: "ReplicaSetList", {Group: "apps", Version: "v1", Resource: "deployments"}: "DeploymentList",
		{Group: "apps", Version: "v1", Resource: "statefulsets"}: "StatefulSetList",
	}
	pod := object(map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "cart-1", "namespace": "shop"},
		"status": map[string]any{"phase": "Running", "containerStatuses": []any{map[string]any{"name": "cart", "ready": false, "restartCount": float64(3)}}}})
	event := object(map[string]any{"apiVersion": "v1", "kind": "Event", "metadata": map[string]any{"name": "e", "namespace": "shop"}, "type": "Warning", "reason": "BackOff",
		"message": "restarting", "lastTimestamp": now.Add(-2 * time.Minute).Format(time.RFC3339), "involvedObject": map[string]any{"kind": "Pod", "name": "cart-1"}})
	return Cluster{Prometheus: prometheus, Loki: loki, Jaeger: jaeger, Brokers: kafka.ListenAddrs(),
		Kube: fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), kinds, pod, event)}
}

func incident() *pb.Incident {
	alert := &pb.Signal{At: timestamppb.New(now.Add(-5 * time.Minute)), Kind: pb.SignalKind_SIGNAL_KIND_ALERT, Severity: "critical", Namespace: "shop", Service: "web", Title: "HighErrors", Detail: "5% errors"}
	return &pb.Incident{Id: "inc-0123456789abcdef", Opened: alert.GetAt(), Updated: alert.GetAt(), Namespaces: []string{"shop"},
		Groups: []*pb.Incident_Group{{First: alert, Last: alert.GetAt(), Count: 1}}, Signals: 1}
}

func TestALiveIncidentReadsLikeASavedOne(t *testing.T) {
	root := t.TempDir()
	id, err := cluster(t).Freeze(t.Context(), incident(), root, now)
	if err != nil {
		t.Fatal(err)
	}
	store := evidence.NewStore(root)
	t.Cleanup(func() { _ = store.Close() })
	names, err := store.Incidents()
	if err != nil || len(names) != 1 || names[0] != id {
		t.Fatalf("incidents %v, %v", names, err)
	}
	ctx := context.Background()
	for want, run := range map[string]func() (evidence.Result, error){
		"HighErrors severity=critical namespace=shop service=web":    func() (evidence.Result, error) { return store.Alerts(ctx, id) },
		"Warning BackOff shop/Pod/cart-1":                            func() (evidence.Result, error) { return store.Events(ctx, id, evidence.EventsQuery{}) },
		"deleted shop/ConfigMap/removed at 01-01 10:05:00":           func() (evidence.Result, error) { return store.Changes(ctx, id, "shop") },
		"data.max: 10 => 0":                                          func() (evidence.Result, error) { return store.Changes(ctx, id, "shop") },
		"ready=false restarts=3":                                     func() (evidence.Result, error) { return store.Objects(ctx, id, "Pod", "", "") },
		"limit is 0":                                                 func() (evidence.Result, error) { return store.Logs(ctx, id, evidence.LogsQuery{ErrorsOnly: true}) },
		"cart cart.Get [Server] calls=1 errors=1":                    func() (evidence.Result, error) { return store.Traces(ctx, id, "cart", true) },
		"web -> cart calls=1 errors=1":                               func() (evidence.Result, error) { r, _, err := store.ServiceMap(ctx, id); return r, err },
		"early avg 1, late avg 5":                                    func() (evidence.Result, error) { return store.Metrics(ctx, id, "cart", "memory_working") },
		"edited shop/ConfigMap/limits between 10:00:00 and 10:04:00": func() (evidence.Result, error) { return store.Timeline(ctx, id) },
	} {
		r, err := run()
		if err != nil {
			t.Errorf("%s: %v", want, err)
			continue
		}
		var all strings.Builder
		for _, i := range r.Items {
			all.WriteString(i.Text + "\n")
		}
		if !strings.Contains(all.String(), want) {
			t.Errorf("missing %q in:\n%s", want, all.String())
		}
	}
}

func TestAFailedFreezeKeepsTheOldCopy(t *testing.T) {
	root := t.TempDir()
	c := cluster(t)
	id, err := c.Freeze(t.Context(), incident(), root, now)
	if err != nil {
		t.Fatal(err)
	}
	c.Brokers = []string{"127.0.0.1:1"} // the cluster's own records are out of reach
	patience = 300 * time.Millisecond
	defer func() { patience = 45 * time.Second }()
	if _, err := c.Freeze(t.Context(), incident(), root, now); err == nil || !strings.Contains(err.Error(), "objects") {
		t.Errorf("got %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != id {
		t.Errorf("left behind: %v, %v", entries, err)
	}
}

func TestASlowMonitoringSystemDoesNotStopTheInvestigation(t *testing.T) {
	c, root := cluster(t), t.TempDir()
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(slow.Close)
	c.Jaeger = slow.URL
	patience = 700 * time.Millisecond
	defer func() { patience = 45 * time.Second }()
	id, err := c.Freeze(t.Context(), incident(), root, now)
	if err != nil {
		t.Fatal(err)
	}
	store := evidence.NewStore(root)
	t.Cleanup(func() { _ = store.Close() })
	timeline, err := store.Timeline(t.Context(), id)
	if err != nil || !strings.Contains(timeline.Items[0].Text, "NOT FULLY AVAILABLE: traces") {
		t.Errorf("the timeline hides the gap: %v %v", timeline, err)
	}
	traces, err := store.Traces(t.Context(), id, "", false)
	if err != nil || !strings.Contains(traces.Items[0].Text, "WARNING: traces could not be collected in full") {
		t.Errorf("the traces tool hides the gap: %v %v", traces, err)
	}
	if changes, err := store.Changes(t.Context(), id, ""); err != nil || len(changes.Items) == 0 {
		t.Errorf("the rest of the evidence is gone too: %v", err)
	}
}

func TestAnIncidentIDCannotChooseTheFolder(t *testing.T) {
	bad := incident()
	bad.Id = "../../etc"
	if _, err := (Cluster{}).Freeze(t.Context(), bad, t.TempDir(), now); err == nil {
		t.Error("accepted")
	}
}
