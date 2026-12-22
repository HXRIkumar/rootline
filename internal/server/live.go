package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/bus"
	"github.com/HXRIkumar/rootline/internal/evidence"
	"github.com/HXRIkumar/rootline/internal/fix"
	"github.com/HXRIkumar/rootline/internal/live"
)

// Live implements rootline.v1.LiveService.
type Live struct {
	pb.UnimplementedLiveServiceServer
	Cluster live.Cluster
	Store   *evidence.Store
	Root    string // where frozen incidents go; the same folder the Store serves
}

// WatchIncidents follows the incidents topic. Closed incidents from before the call are skipped.
func (l Live) WatchIncidents(_ *pb.WatchIncidentsRequest, out pb.LiveService_WatchIncidentsServer) error {
	ctx := out.Context()
	before, err := bus.ReadAll[pb.Incident](ctx, l.Cluster.Brokers, bus.Incidents)
	if err != nil {
		return fail(err)
	}
	latest := map[string]*pb.Incident{}
	for _, in := range before {
		latest[in.GetId()] = in
	}
	seen := map[string]int32{}
	for _, in := range before { // in the order they were published
		if last := latest[in.GetId()]; last == in {
			seen[in.GetId()] = in.GetRevision()
			if !in.GetClosed() {
				if err := out.Send(&pb.WatchIncidentsResponse{Incident: in}); err != nil {
					return err
				}
			}
		}
	}
	client, err := bus.Connect(l.Cluster.Brokers, kgo.ConsumeTopics(bus.Incidents), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		return fail(err)
	}
	defer client.Close()
	for {
		fetches := client.PollFetches(ctx)
		if err := ctx.Err(); err != nil {
			return status.FromContextError(err).Err()
		}
		if errs := fetches.Errors(); len(errs) > 0 {
			return fail(errs[0].Err)
		}
		for _, r := range fetches.Records() {
			in := &pb.Incident{}
			if err := proto.Unmarshal(r.Value, in); err != nil {
				return fail(err)
			}
			if in.GetRevision() <= seen[in.GetId()] {
				continue
			}
			seen[in.GetId()] = in.GetRevision()
			if err := out.Send(&pb.WatchIncidentsResponse{Incident: in}); err != nil {
				return err
			}
		}
	}
}

// Freeze copies the evidence and makes the tools forget any older copy.
func (l Live) Freeze(ctx context.Context, q *pb.FreezeRequest) (*pb.FreezeResponse, error) {
	if q.GetIncident() == nil {
		return nil, status.Error(codes.InvalidArgument, "no incident")
	}
	id, err := l.Cluster.Freeze(ctx, q.GetIncident(), l.Root, time.Now())
	if err != nil {
		return nil, fail(err)
	}
	return &pb.FreezeResponse{Incident: id}, fail(l.Store.Forget(id))
}

// ProposeFix writes down how to undo the cause. Having nothing to propose is an answer, not an error.
func (l Live) ProposeFix(ctx context.Context, q *pb.ProposeFixRequest) (*pb.ProposeFixResponse, error) {
	if q.GetIncident() == nil {
		return nil, status.Error(codes.InvalidArgument, "no incident")
	}
	f, err := l.Cluster.ProposeFix(ctx, q.GetIncident(), q.GetCause(), q.GetWhy())
	if errors.Is(err, live.ErrNoFix) {
		return &pb.ProposeFixResponse{NoFix: strings.TrimPrefix(err.Error(), live.ErrNoFix.Error()+": ")}, nil
	}
	if err != nil {
		return nil, fail(err)
	}
	return &pb.ProposeFixResponse{Name: f.Name, Changes: fix.Describe(f.Spec.Changes)}, nil
}
