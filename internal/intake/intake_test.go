package intake

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
)

type memory struct {
	mu      sync.Mutex
	signals []*pb.Signal
	objects []*pb.ObjectVersion
	err     error
}

func (m *memory) Signal(_ context.Context, s ...*pb.Signal) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.signals = append(m.signals, s...)
	return m.err
}

func (m *memory) Object(_ context.Context, v *pb.ObjectVersion) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects = append(m.objects, v)
	return m.err
}

func (m *memory) titles() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, s := range m.signals {
		out = append(out, s.GetTitle()+" "+s.GetObject()+": "+s.GetDetail())
	}
	return strings.Join(out, "\n")
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never happened: %s", what)
}

func configMap(value string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "limits", "namespace": "shop", "managedFields": []any{map[string]any{"manager": "x"}}},
		"data":     map[string]any{"max": value},
	}}
}

func post(t *testing.T, sink Sink, body string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	Alerts(sink).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v2/alerts", strings.NewReader(body)))
	return rec.Code
}

func TestAlertsFromPrometheus(t *testing.T) {
	out := &memory{}
	firing := `{"labels":{"alertname":"HighErrors","namespace":"shop","service_name":"cart","severity":"critical"},"annotations":{"description":"5% errors"},"startsAt":"2026-01-01T10:00:00Z","endsAt":"2100-01-01T00:00:00Z"}`
	resolved := `{"labels":{"alertname":"Old","namespace":"shop"},"startsAt":"2026-01-01T09:00:00Z","endsAt":"2026-01-01T09:30:00Z"}`
	if code := post(t, out, "["+firing+","+resolved+"]"); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if len(out.signals) != 1 || out.signals[0].GetService() != "cart" || out.signals[0].GetSeverity() != "critical" {
		t.Fatalf("got %v", out.signals)
	}
	post(t, out, "["+firing+"]") // Prometheus repeats itself every minute
	if out.signals[0].GetId() != out.signals[1].GetId() {
		t.Error("a repeated alert got a new ID, so it would be counted twice")
	}
	if code := post(t, out, "{"); code != http.StatusBadRequest {
		t.Errorf("nonsense: status %d", code)
	}
	if code := post(t, &memory{err: errors.New("kafka is away")}, "["+firing+"]"); code != http.StatusServiceUnavailable {
		t.Errorf("an alert that wasn't stored was accepted: status %d", code)
	}
}

func TestWatch(t *testing.T) {
	kinds := map[schema.GroupVersionResource]string{events: "EventList"}
	for _, r := range Resources {
		kinds[r] = "List"
	}
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), kinds, configMap("10"))
	out := &memory{}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- watch(ctx, client, []string{"shop"}, out) }()
	eventually(t, "the existing object is recorded", func() bool { out.mu.Lock(); defer out.mu.Unlock(); return len(out.objects) == 1 })
	if got := out.titles(); got != "" {
		t.Errorf("an object that was already there was reported as a change: %s", got)
	}

	maps := client.Resource(Resources[0]).Namespace("shop")
	same := configMap("10")
	same.SetResourceVersion("99")
	for _, next := range []*unstructured.Unstructured{same, configMap("0")} {
		if _, err := maps.Update(ctx, next, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the edit is reported", func() bool { return strings.Contains(out.titles(), "edited ConfigMap/limits: data.max: 10 => 0") })

	policy := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy",
		"metadata": map[string]any{"name": "deny", "namespace": "shop"}, "spec": map[string]any{}}}
	policies := client.Resource(schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicies"}).Namespace("shop")
	if _, err := policies.Create(ctx, policy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the new policy is reported", func() bool { return strings.Contains(out.titles(), "created NetworkPolicy/deny") })
	if err := policies.Delete(ctx, "deny", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the deletion is reported", func() bool { return strings.Contains(out.titles(), "deleted NetworkPolicy/deny") })

	event := func(kind, name string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Event", "type": kind, "reason": "BackOff", "message": "restarting",
			"metadata": map[string]any{"name": name, "namespace": "shop"}, "lastTimestamp": time.Now().UTC().Format(time.RFC3339),
			"involvedObject": map[string]any{"kind": "Pod", "name": "cart-1"}}}
	}
	for kind, name := range map[string]string{"Normal": "a", "Warning": "b"} {
		if _, err := client.Resource(events).Namespace("shop").Create(ctx, event(kind, name), metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the warning is reported", func() bool { return strings.Contains(out.titles(), "BackOff Pod/cart-1") })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("stopped with %v", err)
	}

	out.mu.Lock()
	defer out.mu.Unlock()
	if n := strings.Count(strings.Join(func() (s []string) {
		for _, x := range out.signals {
			s = append(s, x.GetTitle())
		}
		return s
	}(), " "), "edited"); n != 1 {
		t.Errorf("%d edits reported, want 1: an update that changed no setting isn't an edit", n)
	}
	for _, v := range out.objects {
		if strings.Contains(v.GetBody(), "managedFields") {
			t.Error("bookkeeping fields were stored")
		}
	}
}

func TestWatchStopsWhenItCannotStore(t *testing.T) {
	kinds := map[schema.GroupVersionResource]string{events: "EventList"}
	for _, r := range Resources {
		kinds[r] = "List"
	}
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), kinds, configMap("10"))
	broken := errors.New("kafka is away")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := watch(ctx, client, []string{"shop"}, &memory{err: broken}); !errors.Is(err, broken) {
		t.Errorf("got %v", err)
	}
}
