package evidence_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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
	first(t, r, err, "HighErrors", "since 10:05:00, cleared and fired again 1 times, latest from 10:07:00", "2 of 2", "errors 9%")
	r, err = s.Events(ctx, "inc-1", EventsQuery{})
	first(t, r, err, "Warning BackOff", "Pod/cart-1", "x9") // both messages are one fact
	if strings.Contains(all(r), "-/-/-") {
		t.Errorf("an event with no object and no message was shown:\n%s", all(r))
	}
	r, err = s.Logs(ctx, "inc-1", LogsQuery{Service: "web"})
	if err != nil || !strings.Contains(r.Items[1].Text, "connection refused") {
		t.Errorf("errors don't come first: %v\n%s", err, all(r))
	}
	if !strings.Contains(all(r), "x2 10:02:00-10:02:01") {
		t.Errorf("similar lines were not grouped:\n%s", all(r))
	}
	r, err = s.Objects(ctx, "inc-1", "pod", "", "")
	first(t, r, err, "cart-1", "OOMKilled", "restarts=7")
	r, err = s.Traces(ctx, "inc-1", "cart", true)
	first(t, r, err, "cart.Get", "error rate 0.0% -> 100.0%", "NEW FAILURES", "surging from 10:09", "the application says: no memory")
	r, err = s.Metrics(ctx, "inc-1", "cart", "")
	first(t, r, err, "memory", "early avg 10", "late avg 100")
}

func TestTroubleFromTheStartIsCalledBackground(t *testing.T) {
	r, err := evidencetest.Build(t).Traces(context.Background(), "inc-1", "", true)
	if err != nil {
		t.Fatal(err)
	}
	got := all(r)
	for _, want := range []string{"poller Poll [Client] calls=10 errors=5 (steady", "watcher Watch [Client] calls=2 errors=2 (long-lived"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if !strings.Contains(r.Items[0].Text, "NEW FAILURES") {
		t.Errorf("background trouble came first: %s", r.Items[0].Text)
	}
}

func TestTimelinePutsTheCauseBeforeItsSymptoms(t *testing.T) {
	r, err := evidencetest.Build(t).Timeline(context.Background(), "inc-1")
	if err != nil {
		t.Fatal(err)
	}
	got, last := all(r), -1
	for _, want := range []string{"10:01:00 rolled out shop/Deployment/web", "10:02:00 warning BackOff", "10:04:00 edited shop/ConfigMap/flags",
		"10:07:00 alert HighErrors began", "10:09:00 failures surge: cart cart.Get"} {
		at := strings.Index(got, want)
		if at <= last {
			t.Errorf("%q is missing or out of order in:\n%s", want, got)
		}
		last = at
	}
	if !strings.HasPrefix(got, "recorded: traces 10:00:00 to 10:09:00") {
		t.Errorf("the timeline doesn't start with what was recorded:\n%s", got)
	}
	if !strings.Contains(got, "custom resource ops/Throttle/slow-web-d3e4f active from 10:03:30 to 10:03:40 (2 copies, 2 events)") {
		t.Errorf("custom resource activity is missing:\n%s", got)
	}
	if strings.Contains(got, "poller") || strings.Contains(got, "Chatty") {
		t.Errorf("background trouble is in the timeline:\n%s", got)
	}
}

func TestApplicationsCannotForgeEvidence(t *testing.T) {
	s, ctx := evidencetest.Build(t), context.Background()
	r, err := s.Logs(ctx, "inc-1", LogsQuery{Contains: "refused"})
	if err != nil {
		t.Fatal(err)
	}
	line := r.Items[len(r.Items)-1]
	if strings.Contains(line.Text, "[E100001]") || !strings.Contains(line.Text, "the application says: connection refused") {
		t.Errorf("a forged number got through, or the text isn't marked: %s", line.Text)
	}
	if !line.Claim {
		t.Error("a log line isn't marked as a claim")
	}
	seen, _, err := s.Lookup(ctx, "inc-1", []string{line.ID})
	if err != nil || len(seen) != 1 || !seen[0].Claim {
		t.Errorf("the mark is lost when a citation is checked: %v %v", seen, err)
	}
	if r, err := s.Changes(ctx, "inc-1", ""); err != nil || r.Items[0].Claim {
		t.Errorf("a change recorded by the cluster is marked as a claim: %v", err)
	}
}

func TestDataThatStopsEarlySaysSo(t *testing.T) {
	r, err := evidencetest.Build(t).Logs(context.Background(), "inc-1", LogsQuery{})
	first(t, r, err, "WARNING: logs stop at 10:02:02", "goes on until 10:09:00")
	r, err = evidencetest.Build(t).Traces(context.Background(), "inc-1", "", false)
	if err != nil || strings.Contains(all(r), "WARNING") {
		t.Errorf("complete traces were reported as incomplete: %v\n%s", err, all(r))
	}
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

func TestObjectsMadeAnewOrDeletedAreChanges(t *testing.T) {
	s, ctx := evidencetest.Build(t), context.Background()
	for name, run := range map[string]func() (Result, error){
		"changes":  func() (Result, error) { return s.Changes(ctx, "inc-1", "") },
		"timeline": func() (Result, error) { return s.Timeline(ctx, "inc-1") },
	} {
		r, err := run()
		if err != nil {
			t.Fatal(err)
		}
		// The same settings under the same name as before, but a new object all the same.
		for _, want := range []string{"created shop/NetworkPolicy/deny at 01-01 10:04:30", "deleted shop/Service/gone at 01-01 10:03:30"} {
			if !strings.Contains(all(r), want) {
				t.Errorf("%s: missing %q in:\n%s", name, want, all(r))
			}
		}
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
	items, missing, err := s.Lookup(ctx, "inc-1", []string{r.Items[0].ID, "E000000"})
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

func TestSavedIncidentsBecomeSignalsAgain(t *testing.T) {
	signals, err := evidencetest.Build(t).Signals(context.Background(), "inc-1")
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for i, s := range signals {
		titles = append(titles, s.GetTitle()+" "+s.GetNamespace()+" "+s.GetObject())
		if i > 0 && s.GetAt().AsTime().Before(signals[i-1].GetAt().AsTime()) {
			t.Error("signals are out of order")
		}
	}
	got := strings.Join(titles, "\n")
	for _, want := range []string{"rolled shop Deployment/web", "BackOff shop Pod/cart-1", "edited shop ConfigMap/flags", "HighErrors shop"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestServiceCallsPerPeriod(t *testing.T) {
	windows, err := evidencetest.Build(t).ServiceCalls(context.Background(), "inc-1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 2 || windows[0].End.Format(time.TimeOnly) != "10:01:00" || windows[1].Calls[0].Errors != 1 {
		t.Errorf("got %+v", windows)
	}
}
