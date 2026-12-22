// Package intake turns what happens in a cluster into signals on Kafka.
package intake

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/bus"
	"github.com/HXRIkumar/rootline/internal/correlate"
	"github.com/HXRIkumar/rootline/internal/kube"
)

// Sink receives what intake finds. Both calls return once the message is stored.
type Sink interface {
	Signal(ctx context.Context, signals ...*pb.Signal) error
	Object(ctx context.Context, version *pb.ObjectVersion) error
}

// Publisher is the Sink that writes to Kafka.
type Publisher struct{ Client *kgo.Client }

// Signal publishes signals in order.
func (p Publisher) Signal(ctx context.Context, signals ...*pb.Signal) error {
	return bus.Send(ctx, p.Client, bus.Signals, (*pb.Signal).GetNamespace, signals...)
}

// Object publishes one version of an object.
func (p Publisher) Object(ctx context.Context, v *pb.ObjectVersion) error {
	return bus.Send(ctx, p.Client, bus.Objects, func(v *pb.ObjectVersion) string {
		return v.GetNamespace() + "/" + v.GetKind() + "/" + v.GetName()
	}, v)
}

// Tick publishes the time at intervals, which lets a quiet incident close. See correlate.Add.
func Tick(ctx context.Context, out Sink, every time.Duration) error {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C:
			if err := out.Signal(ctx, &pb.Signal{At: timestamppb.New(now.UTC())}); err != nil {
				return err
			}
		}
	}
}

// alert is the part of Alertmanager's v2 format that Prometheus sends and rootline uses.
type alert struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	StartsAt    time.Time         `json:"startsAt"`
	EndsAt      time.Time         `json:"endsAt"`
}

// Alerts accepts alerts the way Alertmanager does, so Prometheus can send them here directly.
func Alerts(out Sink) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, "ok") })
	mux.HandleFunc("POST /api/v2/alerts", func(w http.ResponseWriter, r *http.Request) {
		var alerts []alert
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 5<<20)).Decode(&alerts); err != nil {
			http.Error(w, "not a list of alerts: "+err.Error(), http.StatusBadRequest)
			return
		}
		now := time.Now()
		var signals []*pb.Signal
		for _, a := range alerts {
			if a.EndsAt.IsZero() || a.EndsAt.After(now) { // the rest have been resolved
				signals = append(signals, fromAlert(a))
			}
		}
		if len(signals) > 0 {
			// Prometheus sends again if this fails, so nothing is lost while Kafka is away.
			if err := out.Signal(r.Context(), signals...); err != nil {
				http.Error(w, "could not store the alerts", http.StatusServiceUnavailable)
				return
			}
		}
		w.WriteHeader(http.StatusOK)
	})
	return mux
}

func fromAlert(a alert) *pb.Signal {
	object := ""
	for _, kind := range []string{"pod", "deployment", "node"} {
		if name := a.Labels[kind]; name != "" {
			object = strings.ToUpper(kind[:1]) + kind[1:] + "/" + name
			break
		}
	}
	service := a.Labels["service_name"]
	if service == "" && object == "" {
		service = a.Labels["service"]
	}
	detail := a.Annotations["description"]
	if detail == "" {
		detail = a.Annotations["summary"]
	}
	severity := a.Labels["severity"]
	if severity == "" {
		severity = "warning"
	}
	return finish(&pb.Signal{
		At: timestamppb.New(a.StartsAt.UTC()), Kind: pb.SignalKind_SIGNAL_KIND_ALERT, Severity: severity,
		Namespace: a.Labels["namespace"], Object: object, Service: service, Title: a.Labels["alertname"], Detail: kube.Clip(detail, 500),
	})
}

func finish(s *pb.Signal) *pb.Signal {
	s.Id = correlate.SignalID(s)
	return s
}
