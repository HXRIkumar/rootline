// Package correlate groups a flood of signals into incidents.
//
// The result depends only on the signals and their order. No clock is read, so replaying a recording
// always gives the same incidents.
package correlate

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
)

const (
	// Quiet is how long an incident stays open without a new signal.
	Quiet = 5 * time.Minute
	// Lookback is how far before an incident a change can be and still belong to it.
	Lookback = 15 * time.Minute
	// maxGroups bounds the size of one incident. Later kinds of signal are counted but not kept.
	maxGroups = 200
)

// SignalID names a signal by its content. Prometheus resends a firing alert every minute, and Kafka
// may deliver twice; both give the same ID.
func SignalID(s *pb.Signal) string {
	return hash(s.GetAt().AsTime().UTC().Format(time.RFC3339Nano), s.GetKind().String(), s.GetNamespace(),
		s.GetObject(), s.GetService(), s.GetTitle(), s.GetDetail())
}

func hash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:8])
}

type open struct {
	pb     *pb.Incident
	groups map[string]*pb.Incident_Group
	seen   map[string]bool
}

// Correlator holds the incidents that are still open. It is not safe for concurrent use.
type Correlator struct {
	open    []*open
	changes []*pb.Signal // recent changes, waiting to see if trouble follows
	latest  time.Time
}

// Add takes the next signal and returns each incident worth publishing again: one that opened, got a
// new kind of signal, doubled in size, or closed. Repeats in between are counted but not published,
// so a flood of alerts doesn't become a flood of updates.
//
// A signal without a kind is a tick. It only moves time forward, which lets a quiet system close its
// incidents without anyone reading a clock.
//
// An alert or a warning opens an incident in its namespace, or joins the one already open there. A
// change never opens one: most changes are harmless. It is kept, and joins if trouble follows.
func (c *Correlator) Add(s *pb.Signal) []*pb.Incident {
	at := s.GetAt().AsTime()
	if at.After(c.latest) {
		c.latest = at
	}
	out := c.expire()
	if s.GetKind() == pb.SignalKind_SIGNAL_KIND_UNSPECIFIED {
		return out
	}
	in := c.find(s.GetNamespace())
	if in == nil {
		if s.GetKind() == pb.SignalKind_SIGNAL_KIND_CHANGE {
			c.remember(s)
			return out
		}
		in = &open{
			pb:     &pb.Incident{Id: "inc-" + hash(s.GetId(), s.GetNamespace()), Opened: s.GetAt(), Updated: s.GetAt()},
			groups: map[string]*pb.Incident_Group{}, seen: map[string]bool{},
		}
		c.open = append(c.open, in)
		c.changes = slices.DeleteFunc(c.changes, func(ch *pb.Signal) bool {
			if ch.GetNamespace() != s.GetNamespace() {
				return false
			}
			in.add(ch)
			return true
		})
	}
	if s.GetKind() == pb.SignalKind_SIGNAL_KIND_ALERT && in.seen[s.GetId()] && c.latest.After(in.pb.GetUpdated().AsTime()) {
		// Prometheus repeats an alert for as long as it fires. A repeat isn't news, but it does mean that
		// the trouble goes on. The time comes from the log, so replays stay exact.
		in.pb.Updated = timestamppb.New(c.latest)
	}
	groups := len(in.pb.GetGroups())
	if in.add(s) && (len(in.pb.GetGroups()) > groups || in.pb.GetSignals()&(in.pb.GetSignals()-1) == 0) {
		in.pb.Revision++
		out = append(out, proto.CloneOf(in.pb))
	}
	return out
}

// Close ends every open incident. Use it at the end of a recording.
func (c *Correlator) Close() []*pb.Incident {
	var out []*pb.Incident
	for _, in := range c.open {
		out = append(out, in.close())
	}
	c.open = nil
	return out
}

func (c *Correlator) find(namespace string) *open {
	for _, in := range c.open {
		if slices.Contains(in.pb.GetNamespaces(), namespace) {
			return in
		}
	}
	return nil
}

func (c *Correlator) remember(s *pb.Signal) {
	c.changes = slices.DeleteFunc(c.changes, func(ch *pb.Signal) bool {
		return ch.GetId() == s.GetId() || c.latest.Sub(ch.GetAt().AsTime()) > Lookback
	})
	c.changes = append(c.changes, s)
}

func (c *Correlator) expire() []*pb.Incident {
	var out []*pb.Incident
	c.open = slices.DeleteFunc(c.open, func(in *open) bool {
		if c.latest.Sub(in.pb.GetUpdated().AsTime()) <= Quiet {
			return false
		}
		out = append(out, in.close())
		return true
	})
	c.changes = slices.DeleteFunc(c.changes, func(ch *pb.Signal) bool { return c.latest.Sub(ch.GetAt().AsTime()) > Lookback })
	return out
}

func (in *open) close() *pb.Incident {
	in.pb.Closed = true
	in.pb.Revision++
	return proto.CloneOf(in.pb)
}

// add records a signal and reports whether it said anything new.
func (in *open) add(s *pb.Signal) bool {
	if in.seen[s.GetId()] {
		return false
	}
	in.seen[s.GetId()] = true
	in.pb.Signals++
	if s.GetAt().AsTime().After(in.pb.GetUpdated().AsTime()) {
		in.pb.Updated = timestamppb.New(s.GetAt().AsTime())
	}
	insert(&in.pb.Namespaces, s.GetNamespace())
	if s.GetService() != "" {
		insert(&in.pb.Services, s.GetService())
	}
	key := strings.Join([]string{s.GetKind().String(), s.GetSeverity(), s.GetObject(), s.GetService(), s.GetTitle()}, "\x00")
	if g, ok := in.groups[key]; ok {
		g.Count++
		if s.GetAt().AsTime().After(g.GetLast().AsTime()) {
			g.Last = s.GetAt()
		}
		return true
	}
	if len(in.groups) < maxGroups {
		g := &pb.Incident_Group{First: s, Last: s.GetAt(), Count: 1}
		in.groups[key] = g
		in.pb.Groups = append(in.pb.Groups, g)
	}
	return true
}

// insert keeps a small list sorted and without repeats.
func insert(list *[]string, s string) {
	if at, found := slices.BinarySearch(*list, s); !found {
		*list = slices.Insert(*list, at, s)
	}
}
