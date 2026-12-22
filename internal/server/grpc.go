// Package server offers the evidence tools over gRPC, for services, and MCP, for agents.
package server

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/evidence"
)

// GRPC implements rootline.v1.EvidenceService.
type GRPC struct {
	pb.UnimplementedEvidenceServiceServer
	Store *evidence.Store
}

func fail(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, evidence.ErrUnknownIncident):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	default:
		return status.Error(codes.Internal, err.Error())
	}
}

func result(r evidence.Result) *pb.Result {
	return &pb.Result{Items: items(r.Items), Total: int32(min(r.Total, 1<<30)), Hint: r.Hint}
}

func items(in []evidence.Item) []*pb.Item {
	out := make([]*pb.Item, len(in))
	for i, it := range in {
		out[i] = &pb.Item{Id: it.ID, Text: it.Text, Claim: it.Claim}
	}
	return out
}

func (g GRPC) ListIncidents(context.Context, *pb.ListIncidentsRequest) (*pb.ListIncidentsResponse, error) {
	names, err := g.Store.Incidents()
	return &pb.ListIncidentsResponse{Incidents: names}, fail(err)
}

func (g GRPC) Timeline(ctx context.Context, q *pb.TimelineRequest) (*pb.TimelineResponse, error) {
	r, err := g.Store.Timeline(ctx, q.GetIncident())
	return &pb.TimelineResponse{Result: result(r)}, fail(err)
}

func (g GRPC) Alerts(ctx context.Context, q *pb.AlertsRequest) (*pb.AlertsResponse, error) {
	r, err := g.Store.Alerts(ctx, q.GetIncident())
	return &pb.AlertsResponse{Result: result(r)}, fail(err)
}

func (g GRPC) Events(ctx context.Context, q *pb.EventsRequest) (*pb.EventsResponse, error) {
	r, err := g.Store.Events(ctx, q.GetIncident(), evidence.EventsQuery{
		Namespace: q.GetNamespace(), Object: q.GetObject(), Contains: q.GetContains(), WarningsOnly: q.GetWarningsOnly(),
	})
	return &pb.EventsResponse{Result: result(r)}, fail(err)
}

func (g GRPC) Objects(ctx context.Context, q *pb.ObjectsRequest) (*pb.ObjectsResponse, error) {
	r, err := g.Store.Objects(ctx, q.GetIncident(), q.GetKind(), q.GetNamespace(), q.GetName())
	return &pb.ObjectsResponse{Result: result(r)}, fail(err)
}

func (g GRPC) Object(ctx context.Context, q *pb.ObjectRequest) (*pb.ObjectResponse, error) {
	r, err := g.Store.Object(ctx, q.GetIncident(), q.GetKind(), q.GetNamespace(), q.GetName())
	return &pb.ObjectResponse{Result: result(r)}, fail(err)
}

func (g GRPC) Changes(ctx context.Context, q *pb.ChangesRequest) (*pb.ChangesResponse, error) {
	r, err := g.Store.Changes(ctx, q.GetIncident(), q.GetNamespace())
	return &pb.ChangesResponse{Result: result(r)}, fail(err)
}

func (g GRPC) Logs(ctx context.Context, q *pb.LogsRequest) (*pb.LogsResponse, error) {
	r, err := g.Store.Logs(ctx, q.GetIncident(), evidence.LogsQuery{
		Service: q.GetService(), Pod: q.GetPod(), Contains: q.GetContains(), ErrorsOnly: q.GetErrorsOnly(),
	})
	return &pb.LogsResponse{Result: result(r)}, fail(err)
}

func (g GRPC) Traces(ctx context.Context, q *pb.TracesRequest) (*pb.TracesResponse, error) {
	r, err := g.Store.Traces(ctx, q.GetIncident(), q.GetService(), q.GetErrorsOnly())
	return &pb.TracesResponse{Result: result(r)}, fail(err)
}

func (g GRPC) ServiceMap(ctx context.Context, q *pb.ServiceMapRequest) (*pb.ServiceMapResponse, error) {
	r, calls, err := g.Store.ServiceMap(ctx, q.GetIncident())
	out := &pb.ServiceMapResponse{Result: result(r)}
	for _, c := range calls {
		out.Calls = append(out.Calls, &pb.ServiceCall{Caller: c.Caller, Callee: c.Callee, Calls: c.Calls, Errors: c.Errors, P95Ms: c.P95Ms})
	}
	return out, fail(err)
}

func (g GRPC) Metrics(ctx context.Context, q *pb.MetricsRequest) (*pb.MetricsResponse, error) {
	r, err := g.Store.Metrics(ctx, q.GetIncident(), q.GetSubject(), q.GetMetric())
	return &pb.MetricsResponse{Result: result(r)}, fail(err)
}

func (g GRPC) GetEvidence(ctx context.Context, q *pb.GetEvidenceRequest) (*pb.GetEvidenceResponse, error) {
	found, missing, err := g.Store.Lookup(ctx, q.GetIncident(), q.GetIds())
	return &pb.GetEvidenceResponse{Items: items(found), Missing: missing}, fail(err)
}
