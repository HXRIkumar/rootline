package evidence

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/correlate"
	"github.com/HXRIkumar/rootline/internal/kube"
)

// Signals turns a saved incident back into the stream of alerts, warnings and changes that a live
// system would have produced, in time order.
func (s *Store) Signals(ctx context.Context, name string) ([]*pb.Signal, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return nil, err
	}
	var out []*pb.Signal
	collect := func(kind pb.SignalKind, q string) error {
		_, err := in.query(ctx, func(rows *sql.Rows) (string, error) {
			var at time.Time
			sig := &pb.Signal{Kind: kind}
			err := rows.Scan(&at, &sig.Severity, &sig.Namespace, &sig.Object, &sig.Service, &sig.Title, &sig.Detail)
			sig.At = timestamppb.New(at.UTC())
			out = append(out, sig)
			return "", err
		}, q)
		return err
	}
	// Every check of a firing alert is a delivery, as Prometheus would resend it.
	if err := collect(pb.SignalKind_SIGNAL_KIND_ALERT, `
		select active_at::timestamp, coalesce(severity, 'info'), coalesce(namespace, ''),
		       coalesce('Pod/' || (labels::json->>'$.pod'), ''), coalesce(service, ''), coalesce(name, ''), coalesce(description, '')
		from alerts where active_at is not null and severity in ('critical', 'warning', 'error')`); err != nil {
		return nil, err
	}
	if err := collect(pb.SignalKind_SIGNAL_KIND_EVENT, `
		select ts, 'warning', coalesce(namespace, ''), object_kind || '/' || object_name, '', coalesce(reason, ''), left(coalesce(message, ''), 500)
		from events where type = 'Warning' and object_name is not null and ts is not null`); err != nil {
		return nil, err
	}
	edits, _, err := in.changes(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, e := range edits {
		namespace, object := "", ""
		if parts := strings.SplitN(strings.Fields(e.text)[1], "/", 2); len(parts) == 2 {
			namespace, object = parts[0], parts[1]
		}
		if strings.HasPrefix(e.text, "rolled out") {
			parts := strings.SplitN(strings.Fields(e.text)[2], "/", 2)
			namespace, object = parts[0], parts[1]
		}
		out = append(out, &pb.Signal{At: timestamppb.New(e.at.UTC()), Kind: pb.SignalKind_SIGNAL_KIND_CHANGE, Severity: "info",
			Namespace: namespace, Object: object, Title: strings.Fields(e.text)[0], Detail: kube.Clip(e.text, 500)})
	}
	for _, sig := range out {
		sig.Id = correlate.SignalID(sig)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := out[i].GetAt().AsTime(), out[j].GetAt().AsTime(); !a.Equal(b) {
			return a.Before(b)
		}
		return out[i].GetId() < out[j].GetId()
	})
	return out, nil
}
