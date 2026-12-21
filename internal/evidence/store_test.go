package evidence_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	. "github.com/HXRIkumar/rootline/internal/evidence"
	"github.com/HXRIkumar/rootline/internal/evidence/evidencetest"
)

func first(t *testing.T, r Result, err error, want ...string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Items) == 0 {
		t.Fatalf("no items, want %q", want)
	}
	for _, w := range want {
		if !strings.Contains(r.Items[0].Text, w) {
			t.Errorf("first item %q does not mention %q", r.Items[0].Text, w)
		}
	}
}

func all(r Result) string {
	var b strings.Builder
	for _, i := range r.Items {
		b.WriteString(i.Text + "\n")
	}
	return b.String()
}

func TestTheMostTellingFactComesFirst(t *testing.T) {
	s, ctx := evidencetest.Build(t), context.Background()
	r, err := s.Alerts(ctx, "inc-1")
	first(t, r, err, "HighErrors", "since 10:05:00", "2 of 2", "errors 9%")
	r, err = s.Events(ctx, "inc-1", EventsQuery{})
	first(t, r, err, "Warning BackOff", "Pod/cart-1", "x9") // both messages are one fact
	if strings.Contains(all(r), "-/-/-") {
		t.Errorf("an event with no object and no message was shown:\n%s", all(r))
	}
	r, err = s.Logs(ctx, "inc-1", LogsQuery{})
	first(t, r, err, "connection refused")
	if !strings.Contains(all(r), "x2 10:02:00-10:02:01") {
		t.Errorf("similar lines were not grouped:\n%s", all(r))
	}
	r, err = s.Objects(ctx, "inc-1", "pod", "", "")
	first(t, r, err, "cart-1", "OOMKilled", "restarts=7")
	r, err = s.Traces(ctx, "inc-1", "cart", true)
	first(t, r, err, "cart.Get", "error rate 0.0% -> 100.0%", "failures surge from 10:09", "no memory")
	r, err = s.Metrics(ctx, "inc-1", "cart", "")
	first(t, r, err, "memory", "early avg 10", "late avg 100")
}

func TestServiceMap(t *testing.T) {
	r, calls, err := evidencetest.Build(t).ServiceMap(context.Background(), "inc-1")
	first(t, r, err, "web -> cart calls=2 errors=1")
	if len(calls) != 1 || calls[0].Caller != "web" || calls[0].Errors != 1 {
		t.Errorf("calls = %+v", calls)
	}
}

func TestChangesShowEditsAndRollouts(t *testing.T) {
	r, err := evidencetest.Build(t).Changes(context.Background(), "inc-1", "shop")
	first(t, r, err, "edited shop/ConfigMap/flags between 10:01:30 and 10:04:00", "a: off, => a: on,")
	got := all(r)
	if !strings.Contains(got, "rolled out shop/Deployment/web") || !strings.Contains(got, "web:1 => web:2") {
		t.Errorf("rollout missing:\n%s", got)
	}
	if !strings.Contains(got, "data.c.json.a.on: false => true") || strings.Contains(got, "c.json.b") {
		t.Errorf("a setting inside a JSON file was not compared by value:\n%s", got)
	}
	if !strings.Contains(got, "restarted shop/Deployment/api at 01-01 10:02:00 without changing its settings") {
		t.Errorf("a plain restart was not reported as one:\n%s", got)
	}
	if strings.Contains(got, "ReplicaSet/api") || strings.Contains(got, "restartedAt") {
		t.Errorf("one restart was reported more than once:\n%s", got)
	}
	if strings.Contains(got, "resourceVersion") || strings.Contains(got, "b: 1") {
		t.Errorf("unchanged or bookkeeping lines reported:\n%s", got)
	}
}

func TestSecretValuesAreNeverReturned(t *testing.T) {
	r, err := evidencetest.Build(t).Object(context.Background(), "inc-1", "Secret", "shop", "db")
	first(t, r, err, "password: (hidden)")
	if strings.Contains(all(r), "aHVudGVyMg") {
		t.Error("a secret value was returned")
	}
}

func TestCitationsCanBeChecked(t *testing.T) {
	s, ctx := evidencetest.Build(t), context.Background()
	r, err := s.Alerts(ctx, "inc-1")
	if err != nil {
		t.Fatal(err)
	}
	items, missing, err := s.Lookup(ctx, "inc-1", []string{r.Items[0].ID, "alert-deadbeef"})
	if err != nil || len(items) != 1 || items[0] != r.Items[0] || len(missing) != 1 {
		t.Errorf("items=%v missing=%v err=%v", items, missing, err)
	}
	again, err := s.Alerts(ctx, "inc-1")
	if err != nil || again.Items[0].ID != r.Items[0].ID {
		t.Error("the same fact got a different ID")
	}
}

func TestNamesCannotEscapeTheEvidenceFolder(t *testing.T) {
	s := evidencetest.Build(t)
	for _, name := range []string{"../answers", "..", "", "inc-1/../../answers", "/etc", "answers", "inc-1'; drop"} {
		if _, err := s.Alerts(context.Background(), name); !errors.Is(err, ErrUnknownIncident) {
			t.Errorf("%q: got %v", name, err)
		}
	}
}

func TestRowsWithMissingFieldsStillReadable(t *testing.T) {
	s, ctx := evidencetest.Build(t), context.Background()
	for name, run := range map[string]func() (Result, error){
		"alerts":  func() (Result, error) { return s.Alerts(ctx, "inc-1") },
		"events":  func() (Result, error) { return s.Events(ctx, "inc-1", EventsQuery{}) },
		"logs":    func() (Result, error) { return s.Logs(ctx, "inc-1", LogsQuery{}) },
		"traces":  func() (Result, error) { return s.Traces(ctx, "inc-1", "", false) },
		"metrics": func() (Result, error) { return s.Metrics(ctx, "inc-1", "", "") },
		"objects": func() (Result, error) { return s.Objects(ctx, "inc-1", "", "", "") },
	} {
		r, err := run()
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for _, i := range r.Items {
			if strings.TrimSpace(i.Text) == "" {
				t.Errorf("%s returned an empty fact", name)
			}
		}
	}
}
