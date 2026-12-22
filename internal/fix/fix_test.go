package fix

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/HXRIkumar/rootline/api/v1alpha1"
)

func object(t *testing.T, text string) map[string]any {
	t.Helper()
	var o map[string]any
	if err := yaml.Unmarshal([]byte(text), &o); err != nil {
		t.Fatal(err)
	}
	return o
}

const web = `
kind: Deployment
metadata: {name: web, namespace: shop, resourceVersion: "7", generation: 3}
spec:
  replicas: 2
  template:
    spec:
      serviceAccountName: web
      containers:
        - {name: proxy, image: "proxy:1"}
        - {name: server, image: "web:1", env: [{name: A, value: "1"}, {name: B, value: "2"}], resources: {limits: {memory: 450Mi}}}
status: {replicas: 2}`

func TestPlanUndoesOrdinaryMistakes(t *testing.T) {
	for name, c := range map[string]struct {
		from, to string // what the mistake replaced
		want     []string
	}{
		"address": {`value: "2"`, `value: "3"`, []string{"/spec/template/spec/containers/server/env[B].value: 3 => 2"}},
		"memory":  {`450Mi`, `30Mi`, []string{"/spec/template/spec/containers/server/resources.limits.memory: 30Mi => 450Mi"}},
		"scale":   {`replicas: 2`, `replicas: 0`, []string{"/spec/replicas: 0 => 2"}},
		"image":   {`web:1`, `web:2`, []string{"/spec/template/spec/containers/server/image: web:2 => web:1"}},
		"removed": {`, {name: B, value: "2"}`, ``, []string{"/spec/template/spec/containers/server/env[B].name: (none) => B", "/spec/template/spec/containers/server/env[B].value: (none) => 2"}},
		"new field": {`image: "proxy:1"`, `image: "proxy:1", command: [sleep]`,
			[]string{"/spec/template/spec/containers/proxy/command[0]: sleep => (none)"}},
	} {
		t.Run(name, func(t *testing.T) {
			before, now := object(t, web), object(t, strings.Replace(web, c.from, c.to, 1))
			changes, err := Plan("Deployment", before, now)
			if err != nil {
				t.Fatal(err)
			}
			if got := Describe(changes); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
			if err := Allowed("Deployment", changes); err != nil {
				t.Errorf("the operator would refuse this plan: %v", err)
			}
			start := encode(now)
			if err := Apply(now, changes); err != nil || !Applied(now, changes) || encode(now["spec"]) != encode(object(t, web)["spec"]) {
				t.Errorf("applying it did not restore the object: %v %v", err, now)
			}
			if err := Apply(now, Undo(changes)); err != nil || encode(now) != start {
				t.Errorf("taking it back did not: %v\n%s\n%s", err, encode(now), start)
			}
		})
	}
}

func TestPlanRefusesWhatItCannotFullyUndo(t *testing.T) {
	account := strings.Replace(strings.Replace(web, "serviceAccountName: web", "serviceAccountName: root", 1), "450Mi", "30Mi", 1)
	for name, c := range map[string]struct {
		kind        string
		before, now map[string]any
		want        string
	}{
		"half an edit":   {"Deployment", object(t, web), object(t, account), "serviceAccountName"},
		"no change":      {"Deployment", object(t, web), object(t, web), "already"},
		"new deployment": {"Deployment", nil, object(t, web), "delete"},
		"unknown kind":   {"Secret", nil, object(t, web), "Secret"},
		"new container":  {"Deployment", object(t, strings.Replace(web, "- {name: proxy, image: \"proxy:1\"}\n", "", 1)), object(t, web), "proxy"},
	} {
		if changes, err := Plan(c.kind, c.before, c.now); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, %v; want an error about %q", name, changes, err, c.want)
		}
	}
}

func TestARestartIsNotPartOfTheMistake(t *testing.T) {
	now := strings.Replace(web, "    spec:\n      serviceAccountName", "    metadata: {annotations: {kubectl.kubernetes.io/restartedAt: now}}\n    spec:\n      serviceAccountName", 1)
	now = strings.Replace(now, "450Mi", "30Mi", 1)
	if changes, err := Plan("Deployment", object(t, web), object(t, now)); err != nil || len(changes) != 1 {
		t.Errorf("%v %v", changes, err)
	}
}

func TestConfigAndPolicies(t *testing.T) {
	before := object(t, `{kind: ConfigMap, metadata: {name: flags}, data: {flags.json: '{"slow":"off"}', gone: "x"}}`)
	now := object(t, `{kind: ConfigMap, metadata: {name: flags}, data: {flags.json: '{"slow":"on"}', added: "y"}}`)
	changes, err := Plan("ConfigMap", before, now)
	want := []string{"/data/added: y => (none)", "/data/flags.json.slow: on => off", "/data/gone: (none) => x"}
	if got := Describe(changes); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	policy := object(t, `{kind: NetworkPolicy, metadata: {name: lock, uid: a}, spec: {podSelector: {}}}`)
	if changes, err = Plan("NetworkPolicy", nil, policy); err != nil || len(changes) != 1 || changes[0].To != "" || !Same(policy, changes[0]) {
		t.Errorf("%v %v", changes, err)
	}
	if body, err := Object(changes[0]); err != nil || body["kind"] != "NetworkPolicy" {
		t.Errorf("the policy could not be put back: %v %v", body, err)
	}
}

func TestApplyIsAllOrNothing(t *testing.T) {
	o := object(t, web)
	start := encode(o)
	err := Apply(o, []v1alpha1.Change{{Path: "/spec/replicas", From: "2", To: "5"}, {Path: "/spec/template/spec/containers/server/image", From: `"other"`, To: `"x"`}})
	if !errors.Is(err, ErrMoved) || encode(o) != start {
		t.Errorf("%v %s", err, encode(o))
	}
}

func TestAllowedStopsEverythingElse(t *testing.T) {
	for _, c := range []struct{ kind, path, to string }{
		{"Deployment", "", ""}, {"ConfigMap", "", ""}, {"Secret", "/data/key", `"x"`}, {"Deployment", "/metadata/labels", "{}"},
		{"Deployment", "/spec/template/spec/serviceAccountName", `"x"`}, {"Deployment", "/spec/template/spec/hostNetwork", "true"},
		{"Deployment", "/spec/template/spec/containers", "[]"}, {"Deployment", "/spec/template/spec/containers/server/securityContext", "{}"},
		{"Deployment", "/spec/template/spec/initContainers/server/image", `"x"`}, {"DaemonSet", "/spec/replicas", "1"},
		{"Service", "/spec/externalIPs", "[]"}, {"NetworkPolicy", "", `{"kind":"NetworkPolicy"}`}, {"ConfigMap", "/data/a/b", `"x"`},
	} {
		if Allowed(c.kind, []v1alpha1.Change{{Path: c.path, To: c.to}}) == nil {
			t.Errorf("%s %q was allowed", c.kind, c.path)
		}
	}
}
