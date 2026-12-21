package evidence

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

type version struct {
	ts, seen              time.Time // first and last time this version was recorded
	kind, namespace, name string
	body                  map[string]any
}

func (v version) ref() string {
	if v.namespace == "" {
		return v.kind + "/" + v.name
	}
	return v.namespace + "/" + v.kind + "/" + v.name
}

func (v version) created() time.Time {
	t, _ := time.Parse(time.RFC3339, text(v.body, "metadata", "creationTimestamp"))
	return t
}

// versions loads the recorded versions of matching objects, oldest first. Identical consecutive
// recordings are one version.
func (in *incident) versions(ctx context.Context, where string, args ...any) ([]version, error) {
	rows, err := in.db.QueryContext(ctx, `
		select ts, kind, coalesce(namespace, '') ns, name, body from objects
		where kind is not null and name is not null and ts is not null and `+where+`
		order by kind, ns, name, ts, body`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []version
	var last string
	for rows.Next() {
		var v version
		var body string
		if err := rows.Scan(&v.ts, &v.kind, &v.namespace, &v.name, &body); err != nil {
			return nil, err
		}
		v.seen = v.ts
		if n := len(out); n > 0 && last == body && out[n-1].ref() == v.ref() {
			out[n-1].seen = v.ts
			continue
		}
		last = body
		if err := json.Unmarshal([]byte(body), &v.body); err != nil {
			return nil, fmt.Errorf("%s: %w", v.ref(), err)
		}
		if inner, ok := v.body["object"].(map[string]any); ok && v.body["kind"] == nil {
			v.body = inner // a watch event wraps the object
		}
		redact(v.body)
		out = append(out, v)
	}
	return out, rows.Err()
}

// redact hides Secret values. The tools never need them, and a model must never see them.
func redact(body map[string]any) {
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

// latest keeps the newest version of each object.
func latest(all []version) []version {
	var out []version
	for i, v := range all {
		if i+1 == len(all) || all[i+1].ref() != v.ref() {
			out = append(out, v)
		}
	}
	return out
}

const matching = `($1 = '' or lower(kind) = lower($1)) and ($2 = '' or namespace = $2) and `

// Objects lists matching objects with a one-line health summary, unhealthy ones first.
func (s *Store) Objects(ctx context.Context, name, kind, namespace, object string) (Result, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return Result{}, err
	}
	all, err := in.versions(ctx, matching+`($3 = '' or contains(lower(name), lower($3)))`, kind, namespace, object)
	if err != nil {
		return Result{}, err
	}
	var bad, good []string
	for _, v := range latest(all) {
		summary, unhealthy := health(v.body)
		line := v.ref() + " created " + v.created().Format("01-02 15:04:05") + summary
		if unhealthy {
			bad = append(bad, line)
		} else {
			good = append(good, line)
		}
	}
	lines := append(bad, good...)
	return in.result("object", lines, len(lines), "narrow by kind, namespace or name"), nil
}

func health(body map[string]any) (string, bool) {
	switch body["kind"] {
	case "Pod":
		out, bad := " phase="+text(body, "status", "phase"), false
		if p := text(body, "status", "phase"); p != "Running" && p != "Succeeded" {
			bad = true
			out += conditionMessage(body, "PodScheduled")
		}
		for _, c := range list(body, "status", "containerStatuses") {
			restarts, _ := c["restartCount"].(float64)
			ready, _ := c["ready"].(bool)
			out += fmt.Sprintf(" [%v ready=%v restarts=%d", c["name"], ready, int(restarts))
			for _, state := range []string{"state", "lastState"} {
				for _, phase := range []string{"waiting", "terminated"} {
					if r := text(c, state, phase, "reason"); r != "" {
						out += " " + state + "=" + r + " " + clip(text(c, state, phase, "message"), 160)
						bad = bad || r != "Completed"
					}
				}
			}
			out += "]"
			bad = bad || (!ready && text(body, "status", "phase") != "Succeeded")
		}
		return out, bad
	case "Deployment", "StatefulSet", "ReplicaSet":
		want, ready := number(body, "spec", "replicas"), number(body, "status", "readyReplicas")
		return fmt.Sprintf(" wanted=%g ready=%g%s", want, ready, conditionMessage(body, "Available")), ready < want
	case "Node":
		return conditionMessage(body, "Ready"), false
	}
	return "", false
}

func conditionMessage(body map[string]any, kind string) string {
	for _, c := range list(body, "status", "conditions") {
		if c["type"] == kind && c["status"] != "True" {
			return fmt.Sprintf(" %s=%v: %v", kind, c["status"], c["message"])
		}
	}
	return ""
}

// Object shows the settings of one object, without bookkeeping fields.
func (s *Store) Object(ctx context.Context, name, kind, namespace, object string) (Result, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return Result{}, err
	}
	all, err := in.versions(ctx, matching+`name = $3`, kind, namespace, object)
	if err != nil {
		return Result{}, err
	}
	found := latest(all)
	if len(found) == 0 {
		return Result{Items: []Item{}, Hint: "no such object; use the objects tool to find its exact name"}, nil
	}
	tidy(found[0].body)
	out, err := yaml.Marshal(found[0].body)
	if err != nil {
		return Result{}, err
	}
	// Each chunk is its own fact, so a citation points at the lines that matter.
	var lines []string
	chunk := ""
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if len(chunk)+len(l) > 330 && chunk != "" {
			lines = append(lines, found[0].ref()+": "+chunk)
			chunk = ""
		}
		chunk += l + "\n"
	}
	lines = append(lines, found[0].ref()+": "+chunk)
	return in.result("spec", lines, len(lines), "the rest of this object is left out"), nil
}

// noisy kinds change all the time without anyone changing them.
var noisy = map[string]bool{"Lease": true, "Event": true, "Endpoints": true, "EndpointSlice": true, "Node": true, "PodMetrics": true, "NodeMetrics": true}

// derived kinds are created by other objects, so a new one is not a change somebody made.
var derived = map[string]bool{"Pod": true, "ReplicaSet": true, "ControllerRevision": true, "PersistentVolume": true, "VolumeAttachment": true}

const restarted = "metadata.annotations.kubectl.kubernetes.io/restartedAt"

// Changes lists edits to settings, rollouts, restarts and the newest objects, latest first.
//
// Objects are recorded every few minutes, so an edit is only known to lie between two recordings. The
// range is always given: a single time would make a cause look later than its symptoms.
func (s *Store) Changes(ctx context.Context, name, namespace string) (Result, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return Result{}, err
	}
	edits, created, err := in.changes(ctx, namespace)
	if err != nil {
		return Result{}, err
	}
	lines := []string{}
	for _, c := range append(edits, created[:min(len(created), 15)]...) {
		lines = append(lines, c.text)
	}
	return in.result("change", lines, len(lines), "narrow by namespace"), nil
}

// moment is something that happened at a time. For an edit, the time is when it was noticed.
type moment struct {
	at   time.Time
	text string
}

// changes returns edits, rollouts and restarts, and separately the created objects, latest first.
func (in *incident) changes(ctx context.Context, namespace string) (edits, created []moment, err error) {
	all, err := in.versions(ctx, `($1 = '' or namespace = $1)`, namespace)
	if err != nil {
		return nil, nil, err
	}
	sets := map[string][]version{}
	for i, v := range all {
		if noisy[v.kind] {
			continue
		}
		if i > 0 && all[i-1].ref() == v.ref() && !derived[v.kind] {
			for _, d := range diff(all[i-1].body, v.body) {
				if strings.Contains(d, restarted) {
					continue // reported once, from the rollout below
				}
				edits = append(edits, moment{v.ts, fmt.Sprintf("edited %s between %s and %s: %s", v.ref(),
					all[i-1].seen.Format("15:04:05"), v.ts.Format("15:04:05"), d)})
			}
		}
		if i+1 < len(all) && all[i+1].ref() == v.ref() {
			continue
		}
		if v.kind == "ReplicaSet" {
			for _, o := range list(v.body, "metadata", "ownerReferences") {
				key := fmt.Sprintf("%s/%v/%v", v.namespace, o["kind"], o["name"])
				sets[key] = append(sets[key], v)
			}
		}
		if !derived[v.kind] && !v.created().IsZero() {
			created = append(created, moment{v.created(), fmt.Sprintf("created %s at %s", v.ref(), v.created().Format("01-02 15:04:05"))})
		}
	}
	for owner, rs := range sets {
		if len(rs) < 2 {
			continue
		}
		sort.Slice(rs, func(i, j int) bool { return rs[i].created().Before(rs[j].created()) })
		before, after := rs[len(rs)-2], rs[len(rs)-1]
		at, plain := after.created(), true
		for _, d := range diff(nested(before.body, "spec", "template"), nested(after.body, "spec", "template")) {
			if strings.HasPrefix(d, restarted) {
				continue
			}
			plain = false
			edits = append(edits, moment{at, fmt.Sprintf("rolled out %s at %s: %s", owner, at.Format("01-02 15:04:05"), d)})
		}
		if plain {
			edits = append(edits, moment{at, fmt.Sprintf("restarted %s at %s without changing its settings", owner, at.Format("01-02 15:04:05"))})
		}
	}
	for _, c := range [][]moment{edits, created} {
		sort.Slice(c, func(i, j int) bool {
			if !c[i].at.Equal(c[j].at) {
				return c[i].at.After(c[j].at)
			}
			return c[i].text < c[j].text
		})
	}
	return edits, created, nil
}

// diff describes each setting that differs, ignoring bookkeeping and status.
func diff(before, after map[string]any) []string {
	a, b := map[string]string{}, map[string]string{}
	flatten("", tidy(before), a)
	flatten("", tidy(after), b)
	paths := map[string]bool{}
	for p := range a {
		paths[p] = true
	}
	for p := range b {
		paths[p] = true
	}
	out := []string{}
	for p := range paths {
		old, now := a[p], b[p]
		if old == now || strings.Contains(p, "pod-template-hash") {
			continue
		}
		if strings.Contains(old, "\n") && strings.Contains(now, "\n") {
			old, now = changedLines(old, now)
		}
		out = append(out, fmt.Sprintf("%s: %s => %s", p, clip(orNone(old), 150), clip(orNone(now), 150)))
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

func tidy(body map[string]any) map[string]any {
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

func nested(m map[string]any, path ...string) map[string]any {
	for _, p := range path {
		m, _ = m[p].(map[string]any)
	}
	return m
}

func text(m map[string]any, path ...string) string {
	s, _ := nested(m, path[:len(path)-1]...)[path[len(path)-1]].(string)
	return s
}

func number(m map[string]any, path ...string) float64 {
	n, _ := nested(m, path[:len(path)-1]...)[path[len(path)-1]].(float64)
	return n
}

func list(m map[string]any, path ...string) []map[string]any {
	raw, _ := nested(m, path[:len(path)-1]...)[path[len(path)-1]].([]any)
	var out []map[string]any
	for _, x := range raw {
		if item, ok := x.(map[string]any); ok {
			out = append(out, item)
		}
	}
	return out
}
