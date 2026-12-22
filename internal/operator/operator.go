// Package operator carries out a fix once a person has approved it, checks that the trouble stops, and
// puts everything back if it doesn't.
package operator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	"github.com/HXRIkumar/rootline/api/v1alpha1"
	"github.com/HXRIkumar/rootline/internal/fix"
	"github.com/HXRIkumar/rootline/internal/kube"
)

// Monitoring says whether the trouble has stopped.
type Monitoring interface {
	// Firing returns which of these alerts are firing in a namespace.
	Firing(ctx context.Context, namespace string, alerts []string) ([]string, error)
	// Requests counts what a service answered in the period that ends at a moment.
	Requests(ctx context.Context, service string, end time.Time, period time.Duration) (all, failed float64, err error)
}

// An alert that went quiet proves little: with few requests it can pause while the fault is still there.
// So the services must also be seen answering again. Hanging requests never finish and never count as
// failed, which is why the number of answers matters as much as the share that failed.
const (
	normally = 5 * time.Minute // the period before the change that shows what is normal
	enough   = 0.5             // of the normal number of good answers
	tooMany  = 0.05            // share of failed requests; the same as the shop's alert
	tooFew   = 5               // requests normally answered while settling, or there is nothing to compare
)

// Reconciler moves each fix one step at a time. Every step is stored before the next one begins, so a
// restart at any point carries on where it was.
type Reconciler struct {
	client.Client
	Monitoring Monitoring
	Now        func() time.Time

	Expire   time.Duration // how long a proposal can wait for a decision
	Settle   time.Duration // how long it must stay quiet to count as fixed
	Patience time.Duration // how long it gets to become quiet before it is taken back
	Every    time.Duration // how often to look
}

// Setup starts the reconciler whenever a fix or a decision about it appears.
func (r *Reconciler) Setup(m ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(m).For(&v1alpha1.Fix{}).
		Watches(&v1alpha1.Approval{}, &handler.EnqueueRequestForObject{}). // an approval has its fix's name
		Complete(r)
}

// Reconcile takes the next step for one fix.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	f := &v1alpha1.Fix{}
	if err := r.Get(ctx, req.NamespacedName, f); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if f.Status.Phase.Done() {
		return ctrl.Result{}, nil
	}
	before := f.DeepCopy()
	if err := r.step(ctx, f); err != nil {
		return ctrl.Result{}, err // tried again, with growing pauses
	}
	if f.Status.Phase != before.Status.Phase {
		slog.Info("fix", "name", f.Name, "phase", f.Status.Phase, "message", f.Status.Message)
		if f.Status.Phase.Done() {
			f.Status.FinishedAt = r.now()
		}
	}
	if !equality.Semantic.DeepEqual(f.Status, before.Status) {
		if err := r.Status().Update(ctx, f); err != nil {
			return ctrl.Result{}, err
		}
	}
	if f.Status.Phase != before.Status.Phase && !f.Status.Phase.Done() {
		return ctrl.Result{RequeueAfter: time.Millisecond}, nil
	}
	return ctrl.Result{RequeueAfter: r.Every}, nil
}

func (r *Reconciler) now() *metav1.Time { t := metav1.NewTime(r.Now()); return &t }

func (r *Reconciler) step(ctx context.Context, f *v1alpha1.Fix) error {
	s := &f.Status
	to := func(p v1alpha1.Phase, format string, args ...any) error {
		s.Phase, s.Message = p, fmt.Sprintf(format, args...)
		return nil
	}
	switch s.Phase {
	case "":
		if err := fix.Allowed(f.Spec.Target.Kind, f.Spec.Changes); err != nil {
			return to(v1alpha1.Refused, "%v", err)
		}
		return to(v1alpha1.Proposed, "waiting for a person to approve")

	case v1alpha1.Proposed:
		if r.Now().Sub(f.CreationTimestamp.Time) > r.Expire {
			return to(v1alpha1.Expired, "nobody decided within %s", r.Expire)
		}
		a := &v1alpha1.Approval{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: f.Namespace, Name: f.Name}, a); err != nil {
			return client.IgnoreNotFound(err)
		}
		if a.Spec.FixUID != string(f.UID) {
			s.Message = "there is a decision with this name, but it is about an earlier fix"
			return nil
		}
		s.ApprovedBy = a.Spec.By
		if a.Spec.Decision != v1alpha1.Approve {
			s.ApprovedBy = ""
			return to(v1alpha1.Rejected, "rejected by %s", a.Spec.By)
		}
		return to(v1alpha1.Applying, "approved by %s", a.Spec.By)

	case v1alpha1.Applying:
		switch err := r.change(ctx, f.Spec.Target, f.Spec.Changes); {
		case errors.Is(err, fix.ErrMoved):
			return to(v1alpha1.Refused, "nothing was done: %v", err)
		case permanent(err):
			return to(v1alpha1.Failed, "nothing was done: %v", err)
		case err != nil:
			return err
		}
		s.AppliedAt = r.now()
		return to(v1alpha1.Checking, "applied; waiting for the trouble to stop")

	case v1alpha1.Checking:
		wrong, err := r.wrong(ctx, f)
		late := r.Now().Sub(s.AppliedAt.Time) > r.Patience
		switch {
		case err != nil && late:
			return to(v1alpha1.Unverified, "applied, but its effect can't be checked: %v", err)
		case err != nil:
			s.QuietSince, s.Message = nil, fmt.Sprintf("can't check yet: %v", err)
		case wrong != "" && late:
			return to(v1alpha1.RollingBack, "it didn't help: %s", wrong)
		case wrong != "":
			s.QuietSince, s.Message = nil, "not yet: "+wrong
		case s.QuietSince == nil:
			s.QuietSince, s.Message = r.now(), "quiet so far"
		case r.Now().Sub(s.QuietSince.Time) >= r.Settle:
			return r.judge(ctx, f, late, to)
		}
		return nil

	case v1alpha1.RollingBack:
		switch err := r.change(ctx, f.Spec.Target, fix.Undo(f.Spec.Changes)); {
		case errors.Is(err, fix.ErrMoved) || permanent(err):
			return to(v1alpha1.Failed, "%s; it could not be taken back: %v", s.Message, err)
		case err != nil:
			return err
		}
		return to(v1alpha1.RolledBack, "%s; everything is as it was before", s.Message)
	}
	return fmt.Errorf("unknown phase %q", s.Phase)
}

// judge decides once the alerts have stayed quiet, by looking at real requests.
func (r *Reconciler) judge(ctx context.Context, f *v1alpha1.Fix, late bool, to func(v1alpha1.Phase, string, ...any) error) error {
	var good, bad, unknown []string
	for _, service := range f.Spec.Services {
		before, failedBefore, err := r.Monitoring.Requests(ctx, service, f.Spec.ChangedAt.Time, normally)
		if err != nil {
			return err
		}
		all, failed, err := r.Monitoring.Requests(ctx, service, r.Now(), r.Settle)
		if err != nil {
			return err
		}
		normal := (before - failedBefore) * float64(r.Settle) / float64(normally)
		text := fmt.Sprintf("%s answered %.0f requests, %.0f of them failed, and normally answers %.0f", service, all, failed, normal)
		switch {
		case normal < tooFew:
			unknown = append(unknown, service)
		case failed > all*tooMany || all-failed < normal*enough:
			bad = append(bad, text)
		default:
			good = append(good, text)
		}
	}
	s := &f.Status
	switch {
	case len(bad) > 0 && late:
		return to(v1alpha1.RollingBack, "it didn't help: %s", strings.Join(bad, "; "))
	case len(bad) > 0:
		s.Message = "no alerts, but not right yet: " + strings.Join(bad, "; ")
	case len(unknown) > 0:
		return to(v1alpha1.Unverified, "no alerts for %s, but too few requests to be sure about %s", r.Settle, strings.Join(unknown, ", "))
	case len(good) > 0:
		return to(v1alpha1.Fixed, "no alerts for %s; %s", r.Settle, strings.Join(good, "; "))
	default:
		return to(v1alpha1.Fixed, "no alerts for %s, and everything is running", r.Settle)
	}
	return nil
}

// permanent errors stay the same however often they are tried.
func permanent(err error) bool {
	return apierrors.IsForbidden(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err)
}

// change makes the changes to the real object. It is safe to repeat: changes that are already in place
// are left alone. The API server refuses the update if anyone else edited the object in between.
func (r *Reconciler) change(ctx context.Context, t v1alpha1.Target, changes []v1alpha1.Change) error {
	gvk, _, ok := fix.Kind(t.Kind)
	if !ok {
		return fmt.Errorf("%w: unknown kind %s", fix.ErrMoved, t.Kind)
	}
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(gvk)
	err := r.Get(ctx, types.NamespacedName{Namespace: t.Namespace, Name: t.Name}, o)
	gone := apierrors.IsNotFound(err)
	if err != nil && !gone {
		return err
	}
	whole := changes[0]
	switch {
	case whole.Path == "" && whole.To == "": // delete it
		if gone {
			return nil
		}
		if !fix.Same(o.DeepCopy().Object, whole) {
			return fix.ErrMoved
		}
		uid, version := o.GetUID(), o.GetResourceVersion()
		return r.Delete(ctx, o, client.Preconditions{UID: &uid, ResourceVersion: &version})
	case whole.Path == "": // put a deleted object back
		if !gone {
			if fix.Same(o.DeepCopy().Object, v1alpha1.Change{From: whole.To}) {
				return nil
			}
			return fix.ErrMoved
		}
		body, err := fix.Object(v1alpha1.Change{From: whole.To})
		if err != nil {
			return err
		}
		return r.Create(ctx, &unstructured.Unstructured{Object: body})
	case gone:
		return fmt.Errorf("%w: it no longer exists", fix.ErrMoved)
	case fix.Applied(o.Object, changes):
		return nil
	}
	if err := fix.Apply(o.Object, changes); err != nil {
		return err
	}
	return r.Update(ctx, o)
}

// wrong says what is still not right, or "" when all is well.
func (r *Reconciler) wrong(ctx context.Context, f *v1alpha1.Fix) (string, error) {
	t := f.Spec.Target
	if f.Spec.Changes[0].Path != "" {
		gvk, _, _ := fix.Kind(t.Kind)
		o := &unstructured.Unstructured{}
		o.SetGroupVersionKind(gvk)
		if err := r.Get(ctx, types.NamespacedName{Namespace: t.Namespace, Name: t.Name}, o); err != nil {
			return "", err
		}
		if !fix.Applied(o.Object, f.Spec.Changes) {
			return "somebody changed the object again", nil
		}
		if !ready(o.Object) {
			return t.Kind + "/" + t.Name + " isn't fully running", nil
		}
	}
	firing, err := r.Monitoring.Firing(ctx, t.Namespace, f.Spec.Alerts)
	if err != nil || len(firing) == 0 {
		return "", err
	}
	return "still firing: " + strings.Join(firing, ", "), nil
}

// ready reports whether a workload runs its latest settings on every replica.
func ready(o map[string]any) bool {
	status := func(field string) float64 { return kube.Number(o, "status", field) }
	seen := status("observedGeneration") >= kube.Number(o, "metadata", "generation")
	switch o["kind"] {
	case "Deployment", "StatefulSet":
		want := kube.Number(o, "spec", "replicas")
		return seen && status("updatedReplicas") >= want && status("readyReplicas") >= want && status("replicas") == want
	case "DaemonSet":
		want := status("desiredNumberScheduled")
		return seen && status("updatedNumberScheduled") >= want && status("numberReady") >= want
	}
	return true
}
