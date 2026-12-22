// Package bus moves rootline's messages through Kafka.
package bus

import (
	"context"
	"errors"
	"fmt"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/correlate"
)

// The topics. Signals has one partition, because the order of signals decides how they are grouped.
const (
	Signals   = "rootline.signals"
	Objects   = "rootline.objects"
	Incidents = "rootline.incidents"
)

// Connect opens a client. Writes wait for the broker to store them.
func Connect(brokers []string, opts ...kgo.Opt) (*kgo.Client, error) {
	return kgo.NewClient(append([]kgo.Opt{kgo.SeedBrokers(brokers...), kgo.RequiredAcks(kgo.AllISRAcks())}, opts...)...)
}

// EnsureTopics creates any topic that is missing.
func EnsureTopics(ctx context.Context, client *kgo.Client, topics ...string) error {
	done, err := kadm.NewClient(client).CreateTopics(ctx, 1, 1, nil, topics...)
	if err != nil {
		return err
	}
	for _, t := range done.Sorted() {
		if t.Err != nil && !errors.Is(t.Err, kerr.TopicAlreadyExists) {
			return fmt.Errorf("create %s: %w", t.Topic, t.Err)
		}
	}
	return nil
}

// Record encodes a message. The same message always has the same bytes.
func Record(topic, key string, m proto.Message) (*kgo.Record, error) {
	body, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	return &kgo.Record{Topic: topic, Key: []byte(key), Value: body}, err
}

// Send publishes messages in order and waits until they are stored.
func Send[M proto.Message](ctx context.Context, client *kgo.Client, topic string, key func(M) string, messages ...M) error {
	records := make([]*kgo.Record, len(messages))
	for i, m := range messages {
		r, err := Record(topic, key(m), m)
		if err != nil {
			return err
		}
		records[i] = r
	}
	return client.ProduceSync(ctx, records...).FirstErr()
}

// ReadAll returns every message now on a topic, oldest first, and then stops.
func ReadAll[M any, P interface {
	*M
	proto.Message
}](ctx context.Context, brokers []string, topic string) ([]P, error) {
	client, err := Connect(brokers, kgo.ConsumeTopics(topic), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		return nil, err
	}
	defer client.Close()
	ends, err := kadm.NewClient(client).ListEndOffsets(ctx, topic)
	if err != nil {
		return nil, err
	}
	if err := ends.Error(); err != nil {
		return nil, err
	}
	left := int64(0)
	ends.Each(func(o kadm.ListedOffset) { left += o.Offset })
	var out []P
	for left > 0 {
		fetches := client.PollFetches(ctx)
		if err := fetches.Err0(); err != nil {
			return nil, err
		}
		if errs := fetches.Errors(); len(errs) > 0 {
			return nil, errs[0].Err
		}
		for _, r := range fetches.Records() {
			m := P(new(M))
			if err := proto.Unmarshal(r.Value, m); err != nil {
				return nil, fmt.Errorf("%s offset %d: %w", topic, r.Offset, err)
			}
			out = append(out, m)
			left--
		}
	}
	return out, nil
}

// Correlate reads signals and publishes incidents until the context ends, or, if stopAfter is above
// zero, until it has read that many signals.
//
// It keeps no state of its own. After a restart it reads the signals again from the start, rebuilds the
// same incidents, and publishes only the revisions that are not on the output topic yet.
func Correlate(ctx context.Context, brokers []string, signals, incidents string, stopAfter int) error {
	client, err := Connect(brokers, kgo.ConsumeTopics(signals), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		return err
	}
	defer client.Close()
	if err := EnsureTopics(ctx, client, signals, incidents); err != nil {
		return err
	}
	before, err := ReadAll[pb.Incident](ctx, brokers, incidents)
	if err != nil {
		return err
	}
	published := map[string]int32{}
	for _, in := range before {
		published[in.GetId()] = max(published[in.GetId()], in.GetRevision())
	}
	publish := func(found []*pb.Incident) error {
		var fresh []*pb.Incident
		for _, in := range found {
			if in.GetRevision() > published[in.GetId()] {
				published[in.GetId()] = in.GetRevision()
				fresh = append(fresh, in)
			}
		}
		if len(fresh) == 0 {
			return nil
		}
		return Send(ctx, client, incidents, (*pb.Incident).GetId, fresh...)
	}
	var c correlate.Correlator
	for read := 0; stopAfter == 0 || read < stopAfter; {
		fetches := client.PollFetches(ctx)
		if err := ctx.Err(); err != nil {
			return err
		}
		if errs := fetches.Errors(); len(errs) > 0 {
			return errs[0].Err
		}
		var found []*pb.Incident
		for _, r := range fetches.Records() {
			var s pb.Signal
			if err := proto.Unmarshal(r.Value, &s); err != nil {
				return fmt.Errorf("signal at offset %d: %w", r.Offset, err)
			}
			found = append(found, c.Add(&s)...)
			if read++; read == stopAfter {
				break
			}
		}
		if err := publish(found); err != nil {
			return err
		}
	}
	return publish(c.Close())
}
