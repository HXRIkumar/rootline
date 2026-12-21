package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/HXRIkumar/rootline/internal/evidence"
)

type (
	none        struct{}
	eventsInput struct {
		Namespace    string `json:"namespace,omitempty" jsonschema:"exact namespace"`
		Object       string `json:"object,omitempty" jsonschema:"part of an object's kind or name, such as pod/cart"`
		Contains     string `json:"contains,omitempty" jsonschema:"part of the reason or message"`
		WarningsOnly bool   `json:"warnings_only,omitempty" jsonschema:"leave out normal events"`
	}
	objectsInput struct {
		Kind      string `json:"kind,omitempty" jsonschema:"exact kind, such as Pod, Deployment or ConfigMap"`
		Namespace string `json:"namespace,omitempty" jsonschema:"exact namespace"`
		Name      string `json:"name,omitempty" jsonschema:"part of the name"`
	}
	objectInput struct {
		Kind      string `json:"kind" jsonschema:"exact kind"`
		Namespace string `json:"namespace,omitempty" jsonschema:"exact namespace"`
		Name      string `json:"name" jsonschema:"exact name"`
	}
	changesInput struct {
		Namespace string `json:"namespace,omitempty" jsonschema:"exact namespace"`
	}
	logsInput struct {
		Service    string `json:"service,omitempty" jsonschema:"part of the service name"`
		Pod        string `json:"pod,omitempty" jsonschema:"part of the pod name"`
		Contains   string `json:"contains,omitempty" jsonschema:"text to look for"`
		ErrorsOnly bool   `json:"errors_only,omitempty" jsonschema:"only lines that look like errors"`
	}
	tracesInput struct {
		Service    string `json:"service,omitempty" jsonschema:"part of the service name"`
		ErrorsOnly bool   `json:"errors_only,omitempty" jsonschema:"only operations that failed"`
	}
	metricsInput struct {
		Subject string `json:"subject,omitempty" jsonschema:"part of a pod or service name"`
		Metric  string `json:"metric,omitempty" jsonschema:"part of a metric name, such as memory, cpu or duration"`
	}
)

// MCP serves the tools at /mcp/{incident}. The incident is fixed by the address, not by the agent,
// so an agent can only ever read the incident it was given.
func MCP(store *evidence.Store) http.Handler {
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return newMCP(store, r.PathValue("incident"))
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	mux := http.NewServeMux()
	mux.Handle("/mcp/{incident}", handler)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, "ok") })
	return mux
}

func newMCP(store *evidence.Store, incident string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "rootline-evidence", Version: "0.1.0"}, nil)
	add(s, "timeline", "Changes, alerts, warnings and new failures in time order, oldest first. Start here.",
		func(ctx context.Context, _ none) (evidence.Result, error) { return store.Timeline(ctx, incident) })
	add(s, "alerts", "Alerts that fired, most severe first. Alerts show symptoms, not causes.",
		func(ctx context.Context, _ none) (evidence.Result, error) { return store.Alerts(ctx, incident) })
	add(s, "events", "Kubernetes events, grouped, warnings first.",
		func(ctx context.Context, q eventsInput) (evidence.Result, error) {
			return store.Events(ctx, incident, evidence.EventsQuery(q))
		})
	add(s, "objects", "Kubernetes objects with a one-line health summary, unhealthy first.",
		func(ctx context.Context, q objectsInput) (evidence.Result, error) {
			return store.Objects(ctx, incident, q.Kind, q.Namespace, q.Name)
		})
	add(s, "object", "The full settings of one Kubernetes object, such as a ConfigMap, Deployment or NetworkPolicy.",
		func(ctx context.Context, q objectInput) (evidence.Result, error) {
			return store.Object(ctx, incident, q.Kind, q.Namespace, q.Name)
		})
	add(s, "changes", "What changed: edited settings, rollouts, and the newest objects.",
		func(ctx context.Context, q changesInput) (evidence.Result, error) {
			return store.Changes(ctx, incident, q.Namespace)
		})
	add(s, "logs", "Log lines grouped by pattern, errors first.",
		func(ctx context.Context, q logsInput) (evidence.Result, error) {
			return store.Logs(ctx, incident, evidence.LogsQuery(q))
		})
	add(s, "traces", "Each operation's error rate and p95 time, early in the incident against late.",
		func(ctx context.Context, q tracesInput) (evidence.Result, error) {
			return store.Traces(ctx, incident, q.Service, q.ErrorsOnly)
		})
	add(s, "service_map", "Which service calls which, with errors and p95 time.",
		func(ctx context.Context, _ none) (evidence.Result, error) {
			r, _, err := store.ServiceMap(ctx, incident)
			return r, err
		})
	add(s, "metrics", "Metrics that moved most between the start and end of the incident.",
		func(ctx context.Context, q metricsInput) (evidence.Result, error) {
			return store.Metrics(ctx, incident, q.Subject, q.Metric)
		})
	return s
}

// add registers a read-only tool whose answer is plain lines of "[id] fact".
func add[In any](s *mcp.Server, name, description string, run func(context.Context, In) (evidence.Result, error)) {
	tool := &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}}
	mcp.AddTool(s, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		r, err := run(ctx, in)
		if err != nil {
			return nil, nil, err // the SDK turns this into a tool error the agent can read
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: Render(r)}}}, nil, nil
	})
}

// Render writes a result the way agents see it.
func Render(r evidence.Result) string {
	if len(r.Items) == 0 {
		return strings.TrimSpace("Nothing matched. " + r.Hint)
	}
	var b strings.Builder
	for _, it := range r.Items {
		fmt.Fprintf(&b, "[%s] %s\n", it.ID, it.Text)
	}
	if r.Hint != "" {
		fmt.Fprintf(&b, "(%s)\n", r.Hint)
	}
	return b.String()
}
