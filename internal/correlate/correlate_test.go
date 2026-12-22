package correlate

import (
	"fmt"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
)

var start = time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

func signal(kind pb.SignalKind, after time.Duration, namespace, title string) *pb.Signal {
	s := &pb.Signal{At: timestamppb.New(start.Add(after)), Kind: kind, Namespace: namespace, Title: title, Severity: "warning"}
	s.Id = SignalID(s)
	return s
}

const (
	alert  = pb.SignalKind_SIGNAL_KIND_ALERT
	change = pb.SignalKind_SIGNAL_KIND_CHANGE
)

func run(signals ...*pb.Signal) []*pb.Incident {
	var c Correlator
	last := map[string]*pb.Incident{}
	var order []string
	keep := func(ins []*pb.Incident) {
		for _, in := range ins {
			if last[in.GetId()] == nil {
				order = append(order, in.GetId())
			}
			last[in.GetId()] = in
		}
	}
	for _, s := range signals {
		keep(c.Add(s))
	}
	keep(c.Close())
	out := make([]*pb.Incident, len(order))
	for i, id := range order {
		out[i] = last[id]
	}
	return out
}

func TestAFloodBecomesOneIncident(t *testing.T) {
	var flood []*pb.Signal
	for i := range 1000 {
		flood = append(flood, signal(alert, time.Duration(i)*time.Second/10, "shop", fmt.Sprintf("Alert%d", i%7)))
	}
	got := run(flood...)
	if len(got) != 1 || got[0].GetSignals() != 1000 || len(got[0].GetGroups()) != 7 || !got[0].GetClosed() {
		t.Fatalf("got %d incidents, first: %d signals in %d groups", len(got), got[0].GetSignals(), len(got[0].GetGroups()))
	}
}

func TestAChangeBeforeTheTroubleIsIncluded(t *testing.T) {
	got := run(signal(change, 0, "shop", "edited"), signal(change, time.Second, "other", "edited"), signal(alert, 4*time.Minute, "shop", "Errors"))
	if len(got) != 1 || got[0].GetGroups()[0].GetFirst().GetTitle() != "edited" || got[0].GetSignals() != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestChangesAloneAreNotAnIncident(t *testing.T) {
	if got := run(signal(change, 0, "shop", "edited"), signal(change, time.Hour, "shop", "edited")); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	old := run(signal(change, 0, "shop", "edited"), signal(alert, Lookback+time.Minute, "shop", "Errors"))
	if old[0].GetSignals() != 1 {
		t.Error("a change from long before was blamed")
	}
}

func TestSeparateTroubleStaysSeparate(t *testing.T) {
	got := run(signal(alert, 0, "shop", "Errors"), signal(alert, time.Minute, "billing", "Errors"), signal(alert, 20*time.Minute, "shop", "Errors"))
	if len(got) != 3 {
		t.Fatalf("got %d incidents, want 3", len(got))
	}
}

func TestADuplicateDeliveryChangesNothing(t *testing.T) {
	var c Correlator
	s := signal(alert, 0, "shop", "Errors")
	if len(c.Add(s)) != 1 || len(c.Add(s)) != 0 {
		t.Error("the second delivery was published")
	}
	if got := c.Close(); got[0].GetSignals() != 1 {
		t.Errorf("counted %d times", got[0].GetSignals())
	}
}

func TestAFloodIsNotRepublishedSignalBySignal(t *testing.T) {
	var c Correlator
	published := 0
	for i := range 10_000 {
		published += len(c.Add(signal(alert, time.Duration(i)*time.Millisecond, "shop", "Errors")))
	}
	if published > 20 {
		t.Errorf("published %d updates for one repeating alert", published)
	}
}

func TestAnAlertThatKeepsFiringKeepsItsIncidentOpen(t *testing.T) {
	var c Correlator
	firing := signal(alert, 0, "shop", "Errors")
	c.Add(firing)
	for minute := 1; minute <= 30; minute++ {
		if got := c.Add(&pb.Signal{At: timestamppb.New(start.Add(time.Duration(minute) * time.Minute))}); len(got) != 0 {
			t.Fatalf("closed after %d minutes while the alert was still firing", minute)
		}
		if got := c.Add(firing); len(got) != 0 {
			t.Fatal("a repeat was published as news")
		}
	}
	got := c.Add(&pb.Signal{At: timestamppb.New(start.Add(30*time.Minute + Quiet + time.Minute))})
	if len(got) != 1 || !got[0].GetClosed() || got[0].GetSignals() != 1 {
		t.Errorf("after the alert stopped: %v", got)
	}
}

func TestATickClosesAQuietIncident(t *testing.T) {
	var c Correlator
	c.Add(signal(alert, 0, "shop", "Errors"))
	if got := c.Add(&pb.Signal{At: timestamppb.New(start.Add(time.Minute))}); len(got) != 0 {
		t.Error("closed too early")
	}
	if got := c.Add(&pb.Signal{At: timestamppb.New(start.Add(Quiet + time.Minute))}); len(got) != 1 || !got[0].GetClosed() {
		t.Errorf("got %v", got)
	}
}

func TestReplayIsExact(t *testing.T) {
	var signals []*pb.Signal
	for i := range 300 {
		kind := alert
		if i%5 == 0 {
			kind = change
		}
		signals = append(signals, signal(kind, time.Duration(i*i%977)*time.Second, []string{"a", "b", "c"}[i%3], fmt.Sprint(i%11)))
	}
	encode := func() (out []byte) {
		for _, in := range run(signals...) {
			b, err := proto.MarshalOptions{Deterministic: true}.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, b...)
		}
		return out
	}
	if a, b := encode(), encode(); string(a) != string(b) || len(a) == 0 {
		t.Error("two replays differ")
	}
}

func BenchmarkFlood(b *testing.B) {
	var c Correlator
	for i := 0; b.Loop(); i++ {
		c.Add(signal(alert, time.Duration(i)*time.Millisecond, "shop", "Alert"+fmt.Sprint(i%50)))
	}
}
