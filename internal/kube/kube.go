// Package kube compares Kubernetes objects and decides which of their changes matter.
package kube

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Noisy kinds change all the time without anyone changing them.
var Noisy = map[string]bool{"Lease": true, "Event": true, "Endpoints": true, "EndpointSlice": true, "Node": true, "PodMetrics": true, "NodeMetrics": true}

// Derived kinds are created by other objects, so a new one is not a change somebody made.
var Derived = map[string]bool{"Pod": true, "ReplicaSet": true, "ControllerRevision": true, "PersistentVolume": true, "VolumeAttachment": true}

// Restarted is the setting kubectl changes to restart a workload.
const Restarted = "metadata.annotations.kubectl.kubernetes.io/restartedAt"

// Redact hides Secret values. The tools never need them, and a model must never see them.
func Redact(body map[string]any) {
	if body["kind"] != "Secret" {
		return
	}
	for _, field := range []string{"data", "stringData"} {
		if data, ok := body[field].(map[string]any); ok {
			for k := range data {
				data[k] = "(hidden)"
			}
		}
	}
	if meta, ok := body["metadata"].(map[string]any); ok {
		delete(meta, "annotations") // kubectl keeps a copy of the values here
	}
}

// Edit is one setting that differs. An empty value means that it isn't set.
type Edit struct{ Path, Old, New string }

// Edits lists each setting that differs, ignoring bookkeeping and status.
func Edits(before, after map[string]any) []Edit {
	a, b := map[string]string{}, map[string]string{}
	flatten("", Tidy(before), a)
	flatten("", Tidy(after), b)
	paths := map[string]bool{}
	for p := range a {
		paths[p] = true
	}
	for p := range b {
		paths[p] = true
	}
	var out []Edit
	for p := range paths {
		if a[p] != b[p] && !strings.Contains(p, "pod-template-hash") {
			out = append(out, Edit{p, a[p], b[p]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Diff describes each edit in one short line.
func Diff(before, after map[string]any) []string {
	out := []string{}
	for _, e := range Edits(before, after) {
		old, now := e.Old, e.New
		if strings.Contains(old, "\n") && strings.Contains(now, "\n") {
			old, now = changedLines(old, now)
		}
		out = append(out, fmt.Sprintf("%s: %s => %s", e.Path, Clip(orNone(old), 150), Clip(orNone(now), 150)))
	}
	sort.Strings(out)
	return out
}

// changedLines keeps only the lines unique to each side, with a little context from the line order.
func changedLines(old, now string) (string, string) {
	only := func(x, y string) string {
		seen := map[string]int{}
		for _, l := range strings.Split(y, "\n") {
			seen[l]++
		}
		var keep []string
		for _, l := range strings.Split(x, "\n") {
			if seen[l]--; seen[l] < 0 {
				keep = append(keep, strings.TrimSpace(l))
			}
		}
		return strings.Join(keep, " ")
	}
	return only(old, now), only(now, old)
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// Tidy removes bookkeeping and status from an object, leaving what somebody configured.
func Tidy(body map[string]any) map[string]any {
	delete(body, "status")
	meta, _ := body["metadata"].(map[string]any)
	for _, k := range []string{"managedFields", "resourceVersion", "generation", "uid", "creationTimestamp", "selfLink"} {
		delete(meta, k)
	}
	if notes, ok := meta["annotations"].(map[string]any); ok {
		for k := range notes {
			if strings.HasPrefix(k, "kubectl.kubernetes.io/last-applied") || strings.HasPrefix(k, "deployment.kubernetes.io/") {
				delete(notes, k)
			}
		}
	}
	return body
}

func flatten(path string, v any, out map[string]string) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			flatten(strings.TrimPrefix(path+"."+k, "."), x, out)
		}
	case []any:
		for i, x := range t {
			key := strconv.Itoa(i)
			if m, ok := x.(map[string]any); ok && m["name"] != nil {
				key = fmt.Sprint(m["name"]) // a container or variable keeps its identity if the order changes
			}
			flatten(path+"["+key+"]", x, out)
		}
	case string:
		// Config files are often JSON inside a string. Comparing settings instead of text means that
		// reformatting a file doesn't hide the one value that changed.
		var inner any
		if strings.HasPrefix(strings.TrimSpace(t), "{") && json.Unmarshal([]byte(t), &inner) == nil {
			flatten(path, inner, out)
			return
		}
		out[path] = t
	case nil:
	default:
		out[path] = fmt.Sprint(t)
	}
}

// Nested follows a path of keys. A missing step gives an empty map.
func Nested(m map[string]any, path ...string) map[string]any {
	for _, p := range path {
		m, _ = m[p].(map[string]any)
	}
	return m
}

// Text reads a string at a path, or "".
func Text(m map[string]any, path ...string) string {
	s, _ := Nested(m, path[:len(path)-1]...)[path[len(path)-1]].(string)
	return s
}

// Number reads a number at a path, or 0. Kubernetes' own client reads whole numbers as int64.
func Number(m map[string]any, path ...string) float64 {
	switch n := Nested(m, path[:len(path)-1]...)[path[len(path)-1]].(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	}
	return 0
}

// List reads the objects in a list at a path.
func List(m map[string]any, path ...string) []map[string]any {
	raw, _ := Nested(m, path[:len(path)-1]...)[path[len(path)-1]].([]any)
	var out []map[string]any
	for _, x := range raw {
		if item, ok := x.(map[string]any); ok {
			out = append(out, item)
		}
	}
	return out
}

// Clip shortens text to at most n bytes without cutting a character in half.
func Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
