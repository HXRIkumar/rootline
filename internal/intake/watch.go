package intake

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/kube"
)

// Resources are the objects whose settings are recorded. Secrets are left out on purpose, and the
// deployed account isn't allowed to read them either.
var Resources = []schema.GroupVersionResource{
	{Version: "v1", Resource: "configmaps"},
	{Version: "v1", Resource: "services"},
	{Version: "v1", Resource: "resourcequotas"},
	{Version: "v1", Resource: "limitranges"},
	{Group: "apps", Version: "v1", Resource: "deployments"},
	{Group: "apps", Version: "v1", Resource: "statefulsets"},
	{Group: "apps", Version: "v1", Resource: "daemonsets"},
	{Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicies"},
	{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"},
	{Group: "autoscaling", Version: "v2", Resource: "horizontalpodautoscalers"},
}

var events = schema.GroupVersionResource{Version: "v1", Resource: "events"}

// Watch follows the namespaces until the context ends.
func Watch(ctx context.Context, config *rest.Config, namespaces []string, out Sink) error {
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	return watch(ctx, client, namespaces, out)
}

func watch(ctx context.Context, client dynamic.Interface, namespaces []string, out Sink) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	r := &recorder{ctx: ctx, out: out, last: map[string]map[string]any{}, fail: cancel, started: time.Now()}
	for _, ns := range namespaces {
		factory := dynamicinformer.NewFilteredDynamicSharedInformerFactory(client, 0, ns, nil)
		for _, res := range Resources {
			if _, err := factory.ForResource(res).Informer().AddEventHandler(cache.ResourceEventHandlerDetailedFuncs{
				AddFunc:    func(o any, initial bool) { r.changed(o, initial) },
				UpdateFunc: func(_, o any) { r.changed(o, false) },
				DeleteFunc: r.deleted,
			}); err != nil {
				return err
			}
		}
		if _, err := factory.ForResource(events).Informer().AddEventHandler(cache.ResourceEventHandlerDetailedFuncs{
			AddFunc:    func(o any, _ bool) { r.event(o) },
			UpdateFunc: func(_, o any) { r.event(o) },
		}); err != nil {
			return err
		}
		factory.Start(ctx.Done())
		for res, ok := range factory.WaitForCacheSync(ctx.Done()) {
			if err := context.Cause(ctx); err != nil {
				return err // the real reason, such as Kafka being away, and not that a list was cut short
			}
			if !ok {
				return fmt.Errorf("could not list %s in %s", res.Resource, ns)
			}
		}
	}
	<-ctx.Done()
	return context.Cause(ctx)
}

// recorder publishes a version of an object when its settings differ from the last one published.
type recorder struct {
	ctx     context.Context
	out     Sink
	fail    context.CancelCauseFunc
	started time.Time

	mu   sync.Mutex
	last map[string]map[string]any
}

func (r *recorder) changed(o any, initial bool) {
	obj, ok := o.(*unstructured.Unstructured)
	if !ok {
		return
	}
	body := obj.DeepCopy().Object
	kube.Redact(body)
	settings := kube.Tidy(copyOf(body))
	ref := obj.GetKind() + "/" + obj.GetName()
	key := obj.GetNamespace() + "/" + ref

	r.mu.Lock()
	defer r.mu.Unlock() // held while publishing, so versions of one object stay in order
	before, known := r.last[key]
	var edits []string
	if known {
		if edits = kube.Diff(copyOf(before), copyOf(settings)); len(edits) == 0 {
			return // only the status changed
		}
	}
	r.last[key] = settings
	now := time.Now().UTC()
	r.record(now, obj, body, false)
	if initial && !known {
		return // it was there before we started watching
	}
	title, detail := "edited", strings.Join(edits, "; ")
	if !known {
		title, detail = "created", ref+" was created"
	}
	r.signal(obj, now, title, detail)
}

func (r *recorder) deleted(o any) {
	if gone, ok := o.(cache.DeletedFinalStateUnknown); ok {
		o = gone.Obj
	}
	obj, ok := o.(*unstructured.Unstructured)
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.last, obj.GetNamespace()+"/"+obj.GetKind()+"/"+obj.GetName())
	body := obj.DeepCopy().Object
	kube.Redact(body)
	now := time.Now().UTC()
	r.record(now, obj, body, true)
	r.signal(obj, now, "deleted", obj.GetKind()+"/"+obj.GetName()+" was deleted")
}

func (r *recorder) record(now time.Time, obj *unstructured.Unstructured, body map[string]any, deleted bool) {
	if meta, ok := body["metadata"].(map[string]any); ok {
		delete(meta, "managedFields")
	}
	text, err := json.Marshal(body)
	if err == nil {
		err = r.out.Object(r.ctx, &pb.ObjectVersion{At: timestamppb.New(now), Kind: obj.GetKind(), Namespace: obj.GetNamespace(),
			Name: obj.GetName(), Body: string(text), Deleted: deleted})
	}
	r.check(err)
}

func (r *recorder) signal(obj *unstructured.Unstructured, now time.Time, title, detail string) {
	r.check(r.out.Signal(r.ctx, finish(&pb.Signal{At: timestamppb.New(now), Kind: pb.SignalKind_SIGNAL_KIND_CHANGE, Severity: "info",
		Namespace: obj.GetNamespace(), Object: obj.GetKind() + "/" + obj.GetName(), Title: title, Detail: kube.Clip(detail, 500)})))
}

func (r *recorder) event(o any) {
	obj, ok := o.(*unstructured.Unstructured)
	if !ok || kube.Text(obj.Object, "type") != "Warning" {
		return
	}
	at := eventTime(obj)
	if at.Before(r.started.Add(-time.Minute)) {
		return // from before we started watching
	}
	r.check(r.out.Signal(r.ctx, finish(&pb.Signal{At: timestamppb.New(at), Kind: pb.SignalKind_SIGNAL_KIND_EVENT, Severity: "warning",
		Namespace: obj.GetNamespace(), Object: kube.Text(obj.Object, "involvedObject", "kind") + "/" + kube.Text(obj.Object, "involvedObject", "name"),
		Title: kube.Text(obj.Object, "reason"), Detail: kube.Clip(kube.Text(obj.Object, "message"), 500)})))
}

func eventTime(obj *unstructured.Unstructured) time.Time {
	for _, field := range [][]string{{"series", "lastObservedTime"}, {"lastTimestamp"}, {"eventTime"}, {"firstTimestamp"}} {
		if t, err := time.Parse(time.RFC3339Nano, kube.Text(obj.Object, field...)); err == nil {
			return t.UTC()
		}
	}
	return obj.GetCreationTimestamp().UTC()
}

// check stops the watch when something can't be stored. The process then restarts and lists everything
// again, which is safer than carrying on with a hole in the record.
func (r *recorder) check(err error) {
	if err != nil && r.ctx.Err() == nil {
		slog.Error("could not publish", "error", err)
		r.fail(err)
	}
}

func copyOf(m map[string]any) map[string]any {
	return (&unstructured.Unstructured{Object: m}).DeepCopy().Object
}
