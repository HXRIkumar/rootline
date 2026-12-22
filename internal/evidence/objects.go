package evidence

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/HXRIkumar/rootline/internal/kube"
)

type version struct {
	ts, seen              time.Time // first and last time this version was recorded
	kind, namespace, name string
	body                  map[string]any
	created, deleted      time.Time // zero if unknown, or if it still exists
}

func (v version) ref() string {
	if v.namespace == "" {
		return v.kind + "/" + v.name
	}
	return v.namespace + "/" + v.kind + "/" + v.name
}

func stamp(body map[string]any, field string) time.Time {
	t, _ := time.Parse(time.RFC3339, kube.Text(body, "metadata", field))
	return t.UTC()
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
		kube.Redact(v.body)
		// Read now, because comparing two versions strips these fields.
		v.created, v.deleted = stamp(v.body, "creationTimestamp"), stamp(v.body, "deletionTimestamp")
		out = append(out, v)
	}
	return out, rows.Err()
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
		line := v.ref() + " created " + v.created.Format("01-02 15:04:05") + summary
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
		out, bad := " phase="+kube.Text(body, "status", "phase"), false
		if p := kube.Text(body, "status", "phase"); p != "Running" && p != "Succeeded" {
			bad = true
			out += conditionMessage(body, "PodScheduled")
		}
		for _, c := range kube.List(body, "status", "containerStatuses") {
			restarts, _ := c["restartCount"].(float64)
			ready, _ := c["ready"].(bool)
			out += fmt.Sprintf(" [%v ready=%v restarts=%d", c["name"], ready, int(restarts))
			for _, state := range []string{"state", "lastState"} {
				for _, phase := range []string{"waiting", "terminated"} {
					if r := kube.Text(c, state, phase, "reason"); r != "" {
						out += " " + state + "=" + r + " " + kube.Clip(kube.Text(c, state, phase, "message"), 160)
						bad = bad || r != "Completed"
					}
				}
			}
			out += "]"
			bad = bad || (!ready && kube.Text(body, "status", "phase") != "Succeeded")
		}
		return out, bad
	case "Deployment", "StatefulSet", "ReplicaSet":
		want, ready := kube.Number(body, "spec", "replicas"), kube.Number(body, "status", "readyReplicas")
		return fmt.Sprintf(" wanted=%g ready=%g%s", want, ready, conditionMessage(body, "Available")), ready < want
	case "Node":
		return conditionMessage(body, "Ready"), false
	}
	return "", false
}

func conditionMessage(body map[string]any, kind string) string {
	for _, c := range kube.List(body, "status", "conditions") {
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
	kube.Tidy(found[0].body)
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
		if kube.Noisy[v.kind] {
			continue
		}
		same := i > 0 && all[i-1].ref() == v.ref()
		again := same && !v.created.Equal(all[i-1].created) // deleted, and made anew under the same name
		if same && !again && !kube.Derived[v.kind] {
			for _, d := range kube.Diff(all[i-1].body, v.body) {
				if strings.Contains(d, kube.Restarted) {
					continue // reported once, from the rollout below
				}
				edits = append(edits, moment{v.ts, fmt.Sprintf("edited %s between %s and %s: %s", v.ref(),
					all[i-1].seen.Format("15:04:05"), v.ts.Format("15:04:05"), d)})
			}
		}
		if !v.deleted.IsZero() && !kube.Derived[v.kind] {
			edits = append(edits, moment{v.deleted, fmt.Sprintf("deleted %s at %s", v.ref(), v.deleted.Format("01-02 15:04:05"))})
		}
		if i+1 < len(all) && all[i+1].ref() == v.ref() {
			continue
		}
		if v.kind == "ReplicaSet" {
			for _, o := range kube.List(v.body, "metadata", "ownerReferences") {
				key := fmt.Sprintf("%s/%v/%v", v.namespace, o["kind"], o["name"])
				sets[key] = append(sets[key], v)
			}
		}
		if !kube.Derived[v.kind] && !v.created.IsZero() {
			created = append(created, moment{v.created, fmt.Sprintf("created %s at %s", v.ref(), v.created.Format("01-02 15:04:05"))})
		}
	}
	for owner, rs := range sets {
		if len(rs) < 2 {
			continue
		}
		sort.Slice(rs, func(i, j int) bool { return rs[i].created.Before(rs[j].created) })
		before, after := rs[len(rs)-2], rs[len(rs)-1]
		at, plain := after.created, true
		for _, d := range kube.Diff(kube.Nested(before.body, "spec", "template"), kube.Nested(after.body, "spec", "template")) {
			if strings.HasPrefix(d, kube.Restarted) {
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
