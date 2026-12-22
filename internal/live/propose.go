package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/HXRIkumar/rootline/api/v1alpha1"
	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/bus"
	"github.com/HXRIkumar/rootline/internal/fix"
	"github.com/HXRIkumar/rootline/internal/kube"
)

// ErrNoFix means that a person has to repair this one. The rest of the error says why.
var ErrNoFix = errors.New("no fix to propose")

func noFix(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrNoFix, fmt.Sprintf(format, args...))
}

// ProposeFix creates a Fix that undoes every change this incident saw to the object at fault. The
// incident says when the object changed, and the recorded versions say what it was before.
func (c Cluster) ProposeFix(ctx context.Context, in *pb.Incident, cause, why string) (*v1alpha1.Fix, error) {
	if !safeName.MatchString(in.GetId()) {
		return nil, fmt.Errorf("unsafe incident ID %q", in.GetId())
	}
	parts := strings.Split(cause, "/")
	if len(parts) != 3 || !slices.Contains(in.GetNamespaces(), parts[0]) {
		return nil, noFix("%q is not an object in this incident", cause)
	}
	target := v1alpha1.Target{Namespace: parts[0], Kind: parts[1], Name: parts[2]}
	_, resource, ok := fix.Kind(target.Kind)
	if !ok {
		return nil, noFix("rootline doesn't change objects of kind %s", target.Kind)
	}
	changed, created := firstChange(in, target)
	if changed.IsZero() {
		return nil, noFix("nobody changed %s around the time of the incident", target)
	}
	history, err := bus.ReadAll[pb.ObjectVersion](ctx, c.Brokers, bus.Objects)
	if err != nil {
		return nil, err
	}
	before, err := versionBefore(history, target, changed)
	if err != nil {
		return nil, err
	}
	if before == nil && !created {
		return nil, noFix("there is no record of %s before it changed", target)
	}
	now, err := c.Kube.Resource(resource).Namespace(target.Namespace).Get(ctx, target.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, noFix("%s no longer exists", target)
	}
	if err != nil {
		return nil, err
	}
	changes, err := fix.Plan(target.Kind, before, now.Object)
	if err != nil {
		return nil, noFix("%v", err)
	}
	f := &v1alpha1.Fix{
		TypeMeta:   metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Fix"},
		ObjectMeta: metav1.ObjectMeta{Name: in.GetId(), Namespace: "rootline"},
		Spec:       v1alpha1.FixSpec{Incident: in.GetId(), Target: target, Changes: changes, Why: kube.Clip(why, 1900), ChangedAt: metav1.NewTime(changed)},
	}
	f.Spec.Alerts, f.Spec.Services = alerting(in)
	body, err := runtime.DefaultUnstructuredConverter.ToUnstructured(f)
	if err != nil {
		return nil, err
	}
	fixes := v1alpha1.GroupVersion.WithResource("fixes")
	_, err = c.Kube.Resource(fixes).Namespace(f.Namespace).Create(ctx, &unstructured.Unstructured{Object: body}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil, noFix("this incident already has one, %s", f.Name)
	}
	return f, err
}

// firstChange finds when the object was first changed, and whether that is also when it was made.
func firstChange(in *pb.Incident, t v1alpha1.Target) (at time.Time, created bool) {
	for _, g := range in.GetGroups() {
		s := g.GetFirst()
		if s.GetKind() == pb.SignalKind_SIGNAL_KIND_CHANGE && s.GetNamespace() == t.Namespace && s.GetObject() == t.Kind+"/"+t.Name {
			if when := s.GetAt().AsTime(); at.IsZero() || when.Before(at) {
				at, created = when, s.GetTitle() == "created"
			}
		}
	}
	return at, created
}

// versionBefore returns the last recorded version from before a moment, or nil if it didn't exist.
func versionBefore(history []*pb.ObjectVersion, t v1alpha1.Target, moment time.Time) (map[string]any, error) {
	var last *pb.ObjectVersion
	for _, v := range history {
		if v.GetNamespace() == t.Namespace && v.GetKind() == t.Kind && v.GetName() == t.Name && v.GetAt().AsTime().Before(moment) &&
			(last == nil || !v.GetAt().AsTime().Before(last.GetAt().AsTime())) {
			last = v
		}
	}
	if last == nil || last.GetDeleted() {
		return nil, nil
	}
	var body map[string]any
	return body, json.Unmarshal([]byte(last.GetBody()), &body)
}

// alerting lists the alerts of an incident, and the services they are about.
func alerting(in *pb.Incident) (alerts, services []string) {
	for _, g := range in.GetGroups() {
		if s := g.GetFirst(); s.GetKind() == pb.SignalKind_SIGNAL_KIND_ALERT {
			alerts = append(alerts, s.GetTitle())
			if s.GetService() != "" {
				services = append(services, s.GetService())
			}
		}
	}
	slices.Sort(alerts)
	slices.Sort(services)
	return slices.Compact(alerts), slices.Compact(services)
}
