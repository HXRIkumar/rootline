// Package fix works out how to undo a recorded change, and carries it out on a copy of an object.
//
// A model names the object at fault. It never writes the fix: that comes from the object's own history,
// and only settings on the short list below can be touched.
package fix

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/json"

	"github.com/HXRIkumar/rootline/api/v1alpha1"
	"github.com/HXRIkumar/rootline/internal/kube"
)

// ErrMoved means that the object is no longer as it was when the fix was proposed.
var ErrMoved = errors.New("it has changed since the fix was proposed")

// kind says what may be done to one kind of object.
type kind struct {
	schema.GroupVersionKind
	Resource string
	workload bool     // replicas, and the settings of its containers
	settings []string // fields under spec, or "data" for a ConfigMap
	remove   bool     // only holds others back, so one that somebody added may be removed again
}

var kinds = map[string]kind{
	"Deployment":              {gvk("apps", "v1", "Deployment"), "deployments", true, nil, false},
	"StatefulSet":             {gvk("apps", "v1", "StatefulSet"), "statefulsets", true, nil, false},
	"DaemonSet":               {gvk("apps", "v1", "DaemonSet"), "daemonsets", true, nil, false},
	"ConfigMap":               {gvk("", "v1", "ConfigMap"), "configmaps", false, []string{"data"}, false},
	"Service":                 {gvk("", "v1", "Service"), "services", false, []string{"ports", "selector"}, false},
	"NetworkPolicy":           {gvk("networking.k8s.io", "v1", "NetworkPolicy"), "networkpolicies", false, []string{"podSelector", "policyTypes", "ingress", "egress"}, true},
	"ResourceQuota":           {gvk("", "v1", "ResourceQuota"), "resourcequotas", false, []string{"hard"}, true},
	"LimitRange":              {gvk("", "v1", "LimitRange"), "limitranges", false, []string{"limits"}, true},
	"HorizontalPodAutoscaler": {gvk("autoscaling", "v2", "HorizontalPodAutoscaler"), "horizontalpodautoscalers", false, []string{"minReplicas", "maxReplicas", "metrics", "behavior"}, true},
}

// Not here on purpose: accounts, security settings, volumes, labels and init containers.
var container = []string{"image", "command", "args", "env", "envFrom", "resources", "ports", "livenessProbe", "readinessProbe", "startupProbe"}

func gvk(group, version, name string) schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: group, Version: version, Kind: name}
}

// Kind returns the API behind a kind that rootline can fix.
func Kind(name string) (schema.GroupVersionKind, schema.GroupVersionResource, bool) {
	k, ok := kinds[name]
	return k.GroupVersionKind, k.GroupVersion().WithResource(k.Resource), ok
}

// Plan returns the changes that turn an object back into what it was. A nil "before" means that the
// object didn't exist. It returns an error when that needs more than rootline is allowed to do.
func Plan(name string, before, now map[string]any) ([]v1alpha1.Change, error) {
	k, ok := kinds[name]
	if !ok {
		return nil, fmt.Errorf("rootline doesn't change objects of kind %s", name)
	}
	now, err := normal(now)
	if err != nil {
		return nil, err
	}
	if before == nil {
		if !k.remove {
			return nil, fmt.Errorf("the only way to undo a new %s is to delete it, which rootline doesn't do", name)
		}
		return []v1alpha1.Change{{From: encode(now)}}, nil
	}
	if before, err = normal(before); err != nil {
		return nil, err
	}
	var changes []v1alpha1.Change
	for _, path := range paths(k, before, now) {
		if from, to := encode(get(now, path)), encode(get(before, path)); from != to {
			changes = append(changes, v1alpha1.Change{Path: path, From: from, To: to})
		}
	}
	// Undoing only part of an edit could be worse than either version, so check that nothing is left.
	if err := Apply(now, changes); err != nil {
		return nil, err
	}
	for _, e := range kube.Edits(now, before) {
		if !strings.HasSuffix(e.Path, kube.Restarted) {
			return nil, fmt.Errorf("the edit also touched %s, which rootline doesn't change", e.Path)
		}
	}
	if len(changes) == 0 {
		return nil, errors.New("its settings are already what they were before the incident")
	}
	return changes, nil
}

// Allowed checks changes against the list above. The operator calls it too, because it doesn't trust
// whoever wrote the proposal.
func Allowed(name string, changes []v1alpha1.Change) error {
	k, ok := kinds[name]
	if !ok {
		return fmt.Errorf("rootline doesn't change objects of kind %s", name)
	}
	for _, c := range changes {
		switch parts := strings.Split(c.Path, "/"); {
		case c.Path == "":
			if !k.remove || c.To != "" || len(changes) != 1 {
				return fmt.Errorf("rootline doesn't replace or delete a %s", name)
			}
		case k.workload && c.Path == "/spec/replicas" && name != "DaemonSet":
		case k.workload && len(parts) == 7 && strings.HasPrefix(c.Path, "/spec/template/spec/containers/") && slices.Contains(container, parts[6]):
		case name == "ConfigMap" && len(parts) == 3 && parts[1] == "data":
		case !k.workload && name != "ConfigMap" && len(parts) == 3 && parts[1] == "spec" && slices.Contains(k.settings, parts[2]):
		default:
			return fmt.Errorf("rootline doesn't change %s of a %s", c.Path, name)
		}
	}
	return nil
}

// paths lists the settings of an object that may be changed.
func paths(k kind, versions ...map[string]any) []string {
	var out []string
	add := func(p string) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	for _, o := range versions {
		switch {
		case k.workload:
			if k.Kind != "DaemonSet" {
				add("/spec/replicas")
			}
			for _, c := range kube.List(o, "spec", "template", "spec", "containers") {
				for _, field := range container {
					add(fmt.Sprintf("/spec/template/spec/containers/%v/%s", c["name"], field))
				}
			}
		case k.Kind == "ConfigMap":
			for key := range kube.Nested(o, "data") {
				add("/data/" + key)
			}
		default:
			for _, field := range k.settings {
				add("/spec/" + field)
			}
		}
	}
	slices.Sort(out)
	return out
}

// Apply makes the changes to an object, or none of them if any part is not as expected.
func Apply(o map[string]any, changes []v1alpha1.Change) error {
	for _, c := range changes {
		if encode(get(o, c.Path)) != c.From {
			return fmt.Errorf("%w: %s", ErrMoved, c.Path)
		}
	}
	for _, c := range changes {
		var value any
		if c.To != "" {
			if err := json.Unmarshal([]byte(c.To), &value); err != nil {
				return fmt.Errorf("%s: %w", c.Path, err)
			}
		}
		if err := set(o, c.Path, value); err != nil {
			return err
		}
	}
	return nil
}

// Applied reports whether every change has already been made.
func Applied(o map[string]any, changes []v1alpha1.Change) bool {
	return !slices.ContainsFunc(changes, func(c v1alpha1.Change) bool { return encode(get(o, c.Path)) != c.To })
}

// Undo returns the changes that take the given ones back.
func Undo(changes []v1alpha1.Change) []v1alpha1.Change {
	out := make([]v1alpha1.Change, len(changes))
	for i, c := range changes {
		out[i] = v1alpha1.Change{Path: c.Path, From: c.To, To: c.From}
	}
	return out
}

// Describe spells out every setting that will change. Nothing is shortened, because a person decides
// by reading this.
func Describe(changes []v1alpha1.Change) []string {
	var out []string
	for _, c := range changes {
		if c.Path == "" {
			out = append(out, "delete the whole object: "+c.From)
			continue
		}
		var from, to any
		_ = json.Unmarshal([]byte(c.From), &from) // empty means not set, which stays nil
		_ = json.Unmarshal([]byte(c.To), &to)
		edits := kube.Edits(map[string]any{c.Path: from}, map[string]any{c.Path: to})
		for _, e := range edits {
			out = append(out, fmt.Sprintf("%s: %s => %s", e.Path, orNone(e.Old), orNone(e.New)))
		}
		if len(edits) == 0 {
			out = append(out, fmt.Sprintf("%s: %s => %s", c.Path, orNone(c.From), orNone(c.To))) // only the order differs
		}
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// normal copies an object without its bookkeeping, and with every number in the same form.
func normal(o map[string]any) (map[string]any, error) {
	text, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(text, &out); err != nil {
		return nil, err
	}
	return kube.Tidy(out), nil
}

// Same reports whether an object is still the one a deletion was approved for.
func Same(o map[string]any, change v1alpha1.Change) bool {
	now, err := normal(o)
	return err == nil && encode(now) == change.From
}

// Object reads the whole object that a deletion recorded, so that it can be put back.
func Object(change v1alpha1.Change) (map[string]any, error) {
	var out map[string]any
	return out, json.Unmarshal([]byte(change.From), &out)
}

func encode(v any) string {
	if v == nil {
		return ""
	}
	text, _ := json.Marshal(v) // came from JSON, so it always encodes; keys are sorted
	return string(text)
}

// step goes one level down. In a list, items go by their name.
func step(v any, key string) any {
	switch t := v.(type) {
	case map[string]any:
		return t[key]
	case []any:
		for _, item := range t {
			if m, ok := item.(map[string]any); ok && m["name"] == key {
				return m
			}
		}
	}
	return nil
}

func get(o map[string]any, path string) any {
	var v any = o
	for _, key := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		v = step(v, key)
	}
	return v
}

func set(o map[string]any, path string, value any) error {
	keys := strings.Split(strings.TrimPrefix(path, "/"), "/")
	var v any = o
	for _, key := range keys[:len(keys)-1] {
		next := step(v, key)
		if m, ok := v.(map[string]any); ok && next == nil && value != nil {
			next = map[string]any{} // such as the data of a ConfigMap that was emptied
			m[key] = next
		}
		v = next
	}
	parent, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%w: %s", ErrMoved, path)
	}
	if last := keys[len(keys)-1]; value == nil {
		delete(parent, last)
	} else {
		parent[last] = value
	}
	return nil
}
