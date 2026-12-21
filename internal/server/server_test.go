package server

import (
	"context"
	"net"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/evidence"
	"github.com/HXRIkumar/rootline/internal/evidence/evidencetest"
)

func dial(t *testing.T, store *evidence.Store) pb.EvidenceServiceClient {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	pb.RegisterEvidenceServiceServer(srv, GRPC{Store: store})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///test", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewEvidenceServiceClient(conn)
}

func connect(t *testing.T, store *evidence.Store, incident string) *mcp.ClientSession {
	t.Helper()
	web := httptest.NewServer(MCP(store))
	t.Cleanup(web.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: web.URL + "/mcp/" + incident}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestAgentsAndServicesSeeTheSameFacts(t *testing.T) {
	store, ctx := evidencetest.Build(t), context.Background()
	rpc := dial(t, store)
	session := connect(t, store, "inc-1")

	got, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "changes", Arguments: map[string]any{"namespace": "shop"}})
	if err != nil || got.IsError {
		t.Fatalf("%v %+v", err, got)
	}
	shown := got.Content[0].(*mcp.TextContent).Text
	want, err := rpc.Changes(ctx, &pb.ChangesRequest{Incident: "inc-1", Namespace: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range want.GetResult().GetItems() {
		if !strings.Contains(shown, "["+item.GetId()+"] "+item.GetText()) {
			t.Errorf("MCP is missing %s", item.GetId())
		}
	}
	id := want.GetResult().GetItems()[0].GetId()
	seen, err := rpc.GetEvidence(ctx, &pb.GetEvidenceRequest{Incident: "inc-1", Ids: []string{id, "made-up"}})
	if err != nil || len(seen.GetItems()) != 1 || len(seen.GetMissing()) != 1 {
		t.Errorf("citation check: %v %v", seen, err)
	}
}

func TestEveryToolIsReadOnlyAndCannotChooseAnIncident(t *testing.T) {
	tools, err := connect(t, evidencetest.Build(t), "inc-1").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 10 {
		t.Errorf("got %d tools", len(tools.Tools))
	}
	for _, tool := range tools.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not marked read-only", tool.Name)
		}
		if props, _ := tool.InputSchema.(map[string]any)["properties"].(map[string]any); props["incident"] != nil {
			t.Errorf("%s lets the agent pick an incident", tool.Name)
		}
	}
}

func TestUnknownIncidents(t *testing.T) {
	store := evidencetest.Build(t)
	_, err := dial(t, store).Alerts(context.Background(), &pb.AlertsRequest{Incident: "../answers"})
	if status.Code(err) != codes.NotFound {
		t.Errorf("got %v", err)
	}
	got, err := connect(t, store, "nope").CallTool(context.Background(), &mcp.CallToolParams{Name: "alerts"})
	if err != nil || !got.IsError {
		t.Errorf("want a tool error, got %+v %v", got, err)
	}
}
