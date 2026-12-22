package live

import (
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/HXRIkumar/rootline/api/v1alpha1"
	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/fix"
)

// changedIncident is an incident in which the ConfigMap "limits" went from 10 to 0. See cluster.
func changedIncident(t *testing.T, value string) (Cluster, *pb.Incident) {
	t.Helper()
	c, in := cluster(t), incident()
	settings := object(map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "limits", "namespace": "shop"}, "data": map[string]any{"max": value}})
	if _, err := c.Kube.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace("shop").Create(t.Context(), settings, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	edit := &pb.Signal{At: timestamppb.New(now.Add(-6 * time.Minute)), Kind: pb.SignalKind_SIGNAL_KIND_CHANGE, Namespace: "shop", Object: "ConfigMap/limits", Title: "edited"}
	in.Groups = append(in.Groups, &pb.Incident_Group{First: edit, Last: edit.GetAt(), Count: 1})
	return c, in
}

func TestTheFixComesFromTheRecordedHistory(t *testing.T) {
	c, in := changedIncident(t, "0")
	f, err := c.ProposeFix(t.Context(), in, "shop/ConfigMap/limits", "the limit is 0")
	if err != nil {
		t.Fatal(err)
	}
	if got := fix.Describe(f.Spec.Changes); len(got) != 1 || got[0] != "/data/max: 0 => 10" {
		t.Errorf("changes %q", got)
	}
	stored, err := c.Kube.Resource(v1alpha1.GroupVersion.WithResource("fixes")).Namespace("rootline").Get(t.Context(), in.GetId(), metav1.GetOptions{})
	if err != nil || stored.GetKind() != "Fix" {
		t.Errorf("the fix was not stored: %v", err)
	}
	if s := f.Spec; len(s.Alerts) != 1 || s.Alerts[0] != "HighErrors" || len(s.Services) != 1 || s.Services[0] != "web" || !s.ChangedAt.Time.Equal(now.Add(-6*time.Minute)) {
		t.Errorf("alerts %v, services %v, changed %v", s.Alerts, s.Services, s.ChangedAt)
	}
	if _, err := c.ProposeFix(t.Context(), in, "shop/ConfigMap/limits", ""); !errors.Is(err, ErrNoFix) {
		t.Errorf("a second proposal for one incident: %v", err)
	}
}

func TestNoFixIsBetterThanAGuess(t *testing.T) {
	for cause, want := range map[string]string{
		"shop/Deployment/web":     "nobody changed",
		"shop/Pod/cart-1":         "kind Pod",
		"other/ConfigMap/limits":  "not an object in this incident",
		"limits":                  "not an object in this incident",
		"shop/ConfigMap/limits":   "already what they were",
		"shop/Secret/credentials": "kind Secret",
	} {
		c, in := changedIncident(t, "10") // somebody has already put it right
		if _, err := c.ProposeFix(t.Context(), in, cause, ""); !errors.Is(err, ErrNoFix) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", cause, err, want)
		}
	}
}

func TestADeletedAndRemadeObjectCountsAsNew(t *testing.T) {
	at := func(minute int) *timestamppb.Timestamp {
		return timestamppb.New(now.Add(time.Duration(minute) * time.Minute))
	}
	version := func(minute int, deleted bool) *pb.ObjectVersion {
		return &pb.ObjectVersion{At: at(minute), Kind: "NetworkPolicy", Namespace: "shop", Name: "lock", Body: `{"kind":"NetworkPolicy"}`, Deleted: deleted}
	}
	target := v1alpha1.Target{Kind: "NetworkPolicy", Namespace: "shop", Name: "lock"}
	history := []*pb.ObjectVersion{version(1, false), version(2, true), version(5, false)}
	if body, err := versionBefore(history, target, at(5).AsTime()); body != nil || err != nil {
		t.Errorf("got %v, %v; it did not exist just before", body, err)
	}
	if body, err := versionBefore(history, target, at(6).AsTime()); body == nil || err != nil {
		t.Errorf("got %v, %v; want the version from minute 5", body, err)
	}
}
