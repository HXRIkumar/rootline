package graph

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/HXRIkumar/rootline/internal/evidence"
)

var start = time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

func open(t *testing.T) *Map {
	t.Helper()
	uri := os.Getenv("NEO4J_URI")
	if uri == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("CI must run these against Neo4j")
		}
		t.Skip("set NEO4J_URI to run against Neo4j")
	}
	m, err := Open(t.Context(), uri, "", "", fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context()) // the test's own context has ended by now
		if err := errors.Join(m.Clear(ctx), m.Close(ctx)); err != nil {
			t.Error(err)
		}
	})
	return m
}

func observe(t *testing.T, m *Map, minute int, pairs ...string) {
	t.Helper()
	var calls []evidence.ServiceCall
	for i := 0; i < len(pairs); i += 2 {
		calls = append(calls, evidence.ServiceCall{Caller: pairs[i], Callee: pairs[i+1], Calls: 10, Errors: 1, P95Ms: 5})
	}
	if err := m.Observe(t.Context(), start.Add(time.Duration(minute)*time.Minute), calls); err != nil {
		t.Fatal(err)
	}
}

func TestTheMapRemembersWhenEachLinkWasTrue(t *testing.T) {
	m := open(t)
	observe(t, m, 0, "web", "cart", "cart", "redis")
	observe(t, m, 5, "web", "cart", "cart", "redis")
	observe(t, m, 10, "web", "cart", "cart", "valkey") // cart moved to another store
	observe(t, m, 20, "web", "cart", "cart", "valkey")

	before, err := m.At(t.Context(), start.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	after, err := m.At(t.Context(), start.Add(20*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got := names(before); !reflect.DeepEqual(got, []string{"cart>redis", "web>cart"}) {
		t.Errorf("before: %v", got)
	}
	if got := names(after); !reflect.DeepEqual(got, []string{"cart>valkey", "web>cart"}) {
		t.Errorf("after: %v", got)
	}
	history, err := m.History(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range history {
		closed := l.Callee == "redis"
		if l.ValidTo.IsZero() == closed || (closed && !l.ValidTo.Equal(start.Add(5*time.Minute))) {
			t.Errorf("%s>%s valid to %v", l.Caller, l.Callee, l.ValidTo)
		}
	}
}

func TestALinkThatReturnsGetsANewPeriod(t *testing.T) {
	m := open(t)
	observe(t, m, 0, "web", "cart")
	observe(t, m, 30, "web", "cart")
	history, err := m.History(t.Context())
	if err != nil || len(history) != 2 || history[0].ValidTo.IsZero() || !history[1].ValidTo.IsZero() {
		t.Errorf("history %+v, %v", history, err)
	}
	gap, err := m.At(t.Context(), start.Add(15*time.Minute))
	if err != nil || len(gap) != 0 {
		t.Errorf("a link was reported while nobody used it: %v %v", gap, err)
	}
}

func TestObservingTwiceChangesNothing(t *testing.T) {
	m := open(t)
	observe(t, m, 0, "web", "cart")
	observe(t, m, 1, "web", "cart")
	observe(t, m, 1, "web", "cart")
	observe(t, m, 0, "web", "cart")
	history, err := m.History(t.Context())
	if err != nil || len(history) != 1 || history[0].Calls != 20 {
		t.Errorf("history %+v, %v", history, err)
	}
}

func TestAffectedFollowsCallsThroughOtherServices(t *testing.T) {
	m := open(t)
	observe(t, m, 0, "web", "cart", "cart", "redis", "web", "ads", "admin", "web", "web", "admin")
	got, err := m.Affected(t.Context(), "redis", start)
	if err != nil || !reflect.DeepEqual(got, map[string]int64{"cart": 1, "web": 2, "admin": 3}) {
		t.Errorf("got %v, %v", got, err)
	}
}

func names(links []Link) (out []string) {
	for _, l := range links {
		out = append(out, l.Caller+">"+l.Callee)
	}
	return out
}
