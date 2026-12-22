package bus

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/correlate"
)

func broker(t *testing.T) []string {
	t.Helper()
	c, err := kfake.NewCluster(kfake.NumBrokers(1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c.ListenAddrs()
}

func signals(n int) []*pb.Signal {
	out := make([]*pb.Signal, n)
	for i := range out {
		at := time.Date(2026, 1, 1, 10, 0, i*7, 0, time.UTC)
		out[i] = &pb.Signal{At: timestamppb.New(at), Kind: pb.SignalKind_SIGNAL_KIND_ALERT, Namespace: "ns" + fmt.Sprint(i%2), Title: fmt.Sprint(i % 5)}
		out[i].Id = correlate.SignalID(out[i])
	}
	return out
}

func send(t *testing.T, brokers []string, topic string, in []*pb.Signal) {
	t.Helper()
	client, err := Connect(brokers)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := EnsureTopics(t.Context(), client, topic); err != nil {
		t.Fatal(err)
	}
	if err := Send(t.Context(), client, topic, (*pb.Signal).GetNamespace, in...); err != nil {
		t.Fatal(err)
	}
}

func bytesOf(t *testing.T, brokers []string, topic string) string {
	t.Helper()
	got, err := ReadAll[pb.Incident](t.Context(), brokers, topic)
	if err != nil {
		t.Fatal(err)
	}
	var all []byte
	for _, in := range got {
		b, err := proto.MarshalOptions{Deterministic: true}.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, b...)
	}
	return string(all)
}

func TestReplayThroughKafkaIsExact(t *testing.T) {
	brokers, in := broker(t), signals(200)
	for _, run := range []string{"1", "2"} {
		send(t, brokers, "signals"+run, in)
		if err := Correlate(t.Context(), brokers, "signals"+run, "incidents"+run, len(in)); err != nil {
			t.Fatal(err)
		}
	}
	a, b := bytesOf(t, brokers, "incidents1"), bytesOf(t, brokers, "incidents2")
	if a == "" || a != b {
		t.Errorf("replays differ: %d and %d bytes", len(a), len(b))
	}
}

func TestARestartPublishesNothingTwice(t *testing.T) {
	brokers, in := broker(t), signals(200)
	send(t, brokers, "whole", in)
	if err := Correlate(t.Context(), brokers, "whole", "expected", len(in)); err != nil {
		t.Fatal(err)
	}

	// Stop halfway, as a crash would, then start again on the full topic.
	send(t, brokers, "signals", in[:90])
	half, cancel := context.WithTimeout(t.Context(), 700*time.Millisecond)
	defer cancel()
	if err := Correlate(half, brokers, "signals", "incidents", 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
	if bytesOf(t, brokers, "incidents") == "" {
		t.Fatal("nothing was published before the crash")
	}
	send(t, brokers, "signals", in[90:])
	if err := Correlate(t.Context(), brokers, "signals", "incidents", len(in)); err != nil {
		t.Fatal(err)
	}
	if bytesOf(t, brokers, "incidents") != bytesOf(t, brokers, "expected") {
		t.Error("the restarted correlator published something different")
	}
}
