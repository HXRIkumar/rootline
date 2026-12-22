package server

import (
	"context"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"net"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/bus"
	"github.com/HXRIkumar/rootline/internal/live"
)

func TestWatchSendsOpenIncidentsAndThenNews(t *testing.T) {
	kafka, err := kfake.NewCluster(kfake.NumBrokers(1))
	if err != nil {
		t.Fatal(err)
	}
	defer kafka.Close()
	client, err := bus.Connect(kafka.ListenAddrs())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := bus.EnsureTopics(ctx, client, bus.Incidents); err != nil {
		t.Fatal(err)
	}
	publish := func(in ...*pb.Incident) {
		if err := bus.Send(ctx, client, bus.Incidents, (*pb.Incident).GetId, in...); err != nil {
			t.Fatal(err)
		}
	}
	publish(&pb.Incident{Id: "over", Revision: 1}, &pb.Incident{Id: "open", Revision: 1}, &pb.Incident{Id: "over", Revision: 2, Closed: true}, &pb.Incident{Id: "open", Revision: 2})

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	pb.RegisterLiveServiceServer(srv, Live{Cluster: live.Cluster{Brokers: kafka.ListenAddrs()}})
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	stream, err := pb.NewLiveServiceClient(conn).WatchIncidents(ctx, &pb.WatchIncidentsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	next := func() *pb.Incident {
		got, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		return got.GetIncident()
	}
	if in := next(); in.GetId() != "open" || in.GetRevision() != 2 {
		t.Fatalf("first: %v, want the latest version of the open incident", in)
	}
	publish(&pb.Incident{Id: "new", Revision: 1})
	if in := next(); in.GetId() != "new" {
		t.Errorf("then: %v, want the new incident and no repeats", in)
	}
}
