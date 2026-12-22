// Package graph keeps the service map in Neo4j, with the period each link was true.
//
// A link that stops being seen is closed, not deleted. So the map can be read as it was at any moment,
// and a fact learned last month can be recognised as out of date.
package graph

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/HXRIkumar/rootline/internal/evidence"
)

// Stale is how long a link may go unseen before it is closed.
const Stale = 10 * time.Minute

// Map is one service map in Neo4j. Different clusters, or recordings, have different scopes and never
// see each other's links.
type Map struct {
	driver neo4j.DriverWithContext
	scope  string
}

// Open connects and makes sure the constraints exist. An empty user means no authentication.
func Open(ctx context.Context, uri, user, password, scope string) (*Map, error) {
	auth := neo4j.NoAuth()
	if user != "" {
		auth = neo4j.BasicAuth(user, password, "")
	}
	driver, err := neo4j.NewDriverWithContext(uri, auth)
	if err != nil {
		return nil, err
	}
	m := &Map{driver, scope}
	_, err = m.run(ctx, `CREATE CONSTRAINT service_name IF NOT EXISTS FOR (s:Service) REQUIRE (s.scope, s.name) IS UNIQUE`, nil)
	if err != nil {
		return nil, errors.Join(err, driver.Close(ctx))
	}
	return m, nil
}

// Close ends the connection.
func (m *Map) Close(ctx context.Context) error { return m.driver.Close(ctx) }

func (m *Map) run(ctx context.Context, query string, params map[string]any) (*neo4j.EagerResult, error) {
	if params == nil {
		params = map[string]any{}
	}
	params["scope"] = m.scope
	return neo4j.ExecuteQuery(ctx, m.driver, query, params, neo4j.EagerResultTransformer)
}

// Observe records the calls seen in the period that ended at the given time. Links seen again are
// extended, new ones open, and links unseen for longer than Stale close at the time they were last
// seen. Observing the same period twice changes nothing.
func (m *Map) Observe(ctx context.Context, at time.Time, calls []evidence.ServiceCall) error {
	rows := make([]map[string]any, len(calls))
	for i, c := range calls {
		rows[i] = map[string]any{"caller": c.Caller, "callee": c.Callee, "calls": c.Calls, "errors": c.Errors, "p95": c.P95Ms}
	}
	at = at.UTC()
	// One statement, so a failure can't leave half an observation behind.
	_, err := m.run(ctx, `
		MERGE (w:Watermark {scope: $scope})
		WITH w WHERE w.at IS NULL OR w.at < $at
		SET w.at = $at
		WITH w
		CALL () {
			UNWIND $calls AS c
			MERGE (a:Service {scope: $scope, name: c.caller})
			MERGE (b:Service {scope: $scope, name: c.callee})
			WITH a, b, c
			OPTIONAL MATCH (a)-[seen:CALLS]->(b) WHERE seen.valid_to IS NULL AND seen.last_seen >= $stale
			WITH a, b, c, collect(seen) AS live
			FOREACH (r IN live | SET r.last_seen = $at, r.calls = r.calls + c.calls, r.errors = r.errors + c.errors, r.p95_ms = c.p95)
			FOREACH (_ IN CASE WHEN size(live) = 0 THEN [1] ELSE [] END |
				CREATE (a)-[:CALLS {valid_from: $at, last_seen: $at, calls: c.calls, errors: c.errors, p95_ms: c.p95}]->(b))
		}
		CALL () {
			MATCH (:Service {scope: $scope})-[r:CALLS]->() WHERE r.valid_to IS NULL AND r.last_seen < $stale
			SET r.valid_to = r.last_seen
		}`,
		map[string]any{"at": at, "stale": at.Add(-Stale), "calls": rows})
	return err
}

// Link is one call from the map. ValidTo is zero while the link is still in use.
type Link struct {
	Caller, Callee     string
	ValidFrom, ValidTo time.Time
	Calls, Errors      int64
}

const linkColumns = `a.name AS caller, b.name AS callee, r.valid_from AS valid_from, r.valid_to AS valid_to, r.calls AS calls, r.errors AS errors`

// At returns the map as it was at a moment.
func (m *Map) At(ctx context.Context, at time.Time) ([]Link, error) {
	return m.links(ctx, `
		MATCH (a:Service {scope: $scope})-[r:CALLS]->(b)
		WHERE r.valid_from <= $at AND (r.valid_to IS NULL OR r.valid_to >= $at)
		RETURN `+linkColumns+` ORDER BY caller, callee`, map[string]any{"at": at.UTC()})
}

// History returns every link there ever was, including closed ones.
func (m *Map) History(ctx context.Context) ([]Link, error) {
	return m.links(ctx, `MATCH (a:Service {scope: $scope})-[r:CALLS]->(b) RETURN `+linkColumns+` ORDER BY valid_from, caller, callee`, nil)
}

func (m *Map) links(ctx context.Context, query string, params map[string]any) ([]Link, error) {
	res, err := m.run(ctx, query, params)
	if err != nil {
		return nil, err
	}
	out := make([]Link, len(res.Records))
	for i, rec := range res.Records {
		row := rec.AsMap()
		l := Link{}
		l.Caller, _ = row["caller"].(string)
		l.Callee, _ = row["callee"].(string)
		l.ValidFrom, _ = row["valid_from"].(time.Time)
		l.ValidTo, _ = row["valid_to"].(time.Time)
		l.Calls, _ = row["calls"].(int64)
		l.Errors, _ = row["errors"].(int64)
		out[i] = l
	}
	return out, nil
}

// Affected lists the services that depend on one, directly or through others, at a moment. The number
// is how many calls away each one is. This is the question a graph answers in one step.
func (m *Map) Affected(ctx context.Context, service string, at time.Time) (map[string]int64, error) {
	res, err := m.run(ctx, `
		MATCH path = (a:Service {scope: $scope})-[:CALLS*1..8]->(:Service {scope: $scope, name: $service})
		WHERE a.name <> $service
		  AND all(r IN relationships(path) WHERE r.valid_from <= $at AND (r.valid_to IS NULL OR r.valid_to >= $at))
		RETURN a.name AS name, min(length(path)) AS hops`, map[string]any{"service": service, "at": at.UTC()})
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, rec := range res.Records {
		row := rec.AsMap()
		name, ok := row["name"].(string)
		hops, ok2 := row["hops"].(int64)
		if !ok || !ok2 {
			return nil, fmt.Errorf("unexpected row %v", row)
		}
		out[name] = hops
	}
	return out, nil
}

// Clear removes this scope's map.
func (m *Map) Clear(ctx context.Context) error {
	_, err := m.run(ctx, `MATCH (n {scope: $scope}) DETACH DELETE n`, nil)
	return err
}
