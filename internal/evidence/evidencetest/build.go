// Package evidencetest builds a small made-up incident for tests.
package evidencetest

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/HXRIkumar/rootline/internal/evidence"
)

// Build writes the incident to a temporary folder and opens it: a config edit, a bad rollout and a
// failing call, with background noise around them.
func Build(t testing.TB) *evidence.Store {
	t.Helper()
	root := t.TempDir()
	if err := Write(root); err != nil {
		t.Fatal(err)
	}
	s := evidence.NewStore(root)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// Write saves the incident as root/inc-1.
func Write(root string) (err error) {
	dir := filepath.Join(root, "inc-1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	db, err := sql.Open("duckdb", "")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.SetMaxOpenConns(1)
	exec := func(q string) {
		if err != nil {
			return
		}
		if _, e := db.Exec(q); e != nil {
			err = fmt.Errorf("%w\n%s", e, q)
		}
	}
	for _, name := range evidence.Tables {
		exec(evidence.EmptyTable[name])
	}
	exec(`insert into alerts values
		('s1', '2026-01-01 10:05:00+00', 'firing', 'HighErrors', 'critical', 'shop', 'web', 'errors 5%', '{}'),
		('s2', '2026-01-01 10:07:00+00', 'firing', 'HighErrors', 'critical', 'shop', 'web', 'errors 9%', '{}'),
		('s2', '2026-01-01 10:01:00+00', 'firing', 'Chatty', 'info', 'shop', null, 'noise', '{}')`)
	exec(`insert into events values
		('2026-01-01 10:00:00', 'shop', 'Pulled', 'image pulled', 'Normal', 1, 'Pod', 'cart-1', 'kubelet'),
		('2026-01-01 10:03:30', 'ops', 'Updated', 'applied', 'Normal', 1, 'Throttle', 'slow-web-a1b2c', 'operator'),
		('2026-01-01 10:03:40', 'ops', 'Updated', 'applied', 'Normal', 1, 'Throttle', 'slow-web-d3e4f', 'operator'),
		('2026-01-01 10:02:00', 'shop', 'BackOff', 'restarting 1 of 5', 'Warning', 3, 'Pod', 'cart-1', 'kubelet'),
		('2026-01-01 10:03:00', 'shop', 'BackOff', 'restarting 2 of 5', 'Warning', 9, 'Pod', 'cart-1', 'kubelet')`)
	exec(`insert into objects values
		('2026-01-01 10:00:00', 'ConfigMap', 'shop', 'flags', '{"kind":"ConfigMap","metadata":{"name":"flags","resourceVersion":"1","creationTimestamp":"2025-12-01T00:00:00Z"},"data":{"f.json":"{\n a: off,\n b: 1\n}"}}'),
		('2026-01-01 10:01:30', 'ConfigMap', 'shop', 'flags', '{"kind":"ConfigMap","metadata":{"name":"flags","resourceVersion":"1","creationTimestamp":"2025-12-01T00:00:00Z"},"data":{"f.json":"{\n a: off,\n b: 1\n}"}}'),
		('2026-01-01 10:04:00', 'ConfigMap', 'shop', 'flags', '{"object":{"kind":"ConfigMap","metadata":{"name":"flags","resourceVersion":"2","creationTimestamp":"2025-12-01T00:00:00Z"},"data":{"f.json":"{\n a: on,\n b: 1\n}"}},"type":"MODIFIED"}'),
		('2026-01-01 10:00:00', 'ConfigMap', 'shop', 'json', '{"kind":"ConfigMap","metadata":{"name":"json"},"data":{"c.json":"{\"a\": {\"on\": false},\n \"b\": 1}"}}'),
		('2026-01-01 10:03:00', 'ConfigMap', 'shop', 'json', '{"kind":"ConfigMap","metadata":{"name":"json"},"data":{"c.json":"{\"b\":1,\"a\":{\"on\":true}}"}}'),
		('2026-01-01 10:00:00', 'ReplicaSet', 'shop', 'web-1', '{"kind":"ReplicaSet","metadata":{"name":"web-1","creationTimestamp":"2025-12-01T00:00:00Z","ownerReferences":[{"kind":"Deployment","name":"web"}]},"spec":{"template":{"spec":{"containers":[{"name":"web","image":"web:1"}]}}}}'),
		('2026-01-01 10:00:00', 'ReplicaSet', 'shop', 'web-2', '{"kind":"ReplicaSet","metadata":{"name":"web-2","creationTimestamp":"2026-01-01T10:01:00Z","ownerReferences":[{"kind":"Deployment","name":"web"}]},"spec":{"template":{"spec":{"containers":[{"name":"web","image":"web:2"}]}}}}'),
		('2026-01-01 10:00:00', 'ReplicaSet', 'shop', 'api-1', '{"kind":"ReplicaSet","metadata":{"name":"api-1","creationTimestamp":"2025-12-01T00:00:00Z","ownerReferences":[{"kind":"Deployment","name":"api"}]},"spec":{"replicas":1,"template":{"spec":{"containers":[{"name":"api","image":"api:1"}]}}}}'),
		('2026-01-01 10:03:00', 'ReplicaSet', 'shop', 'api-1', '{"kind":"ReplicaSet","metadata":{"name":"api-1","creationTimestamp":"2025-12-01T00:00:00Z","ownerReferences":[{"kind":"Deployment","name":"api"}]},"spec":{"replicas":0,"template":{"spec":{"containers":[{"name":"api","image":"api:1"}]}}}}'),
		('2026-01-01 10:03:00', 'ReplicaSet', 'shop', 'api-2', '{"kind":"ReplicaSet","metadata":{"name":"api-2","creationTimestamp":"2026-01-01T10:02:00Z","ownerReferences":[{"kind":"Deployment","name":"api"}]},"spec":{"replicas":1,"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":"2026-01-01T10:02:00Z"}},"spec":{"containers":[{"name":"api","image":"api:1"}]}}}}'),
		('2025-12-20 10:00:00', 'NetworkPolicy', 'shop', 'deny', '{"kind":"NetworkPolicy","metadata":{"name":"deny","creationTimestamp":"2025-12-20T10:00:00Z"},"spec":{"podSelector":{}}}'),
		('2026-01-01 10:04:30', 'NetworkPolicy', 'shop', 'deny', '{"kind":"NetworkPolicy","metadata":{"name":"deny","creationTimestamp":"2026-01-01T10:04:30Z"},"spec":{"podSelector":{}}}'),
		('2026-01-01 10:00:00', 'Service', 'shop', 'gone', '{"kind":"Service","metadata":{"name":"gone","creationTimestamp":"2025-12-01T00:00:00Z"},"spec":{}}'),
		('2026-01-01 10:03:30', 'Service', 'shop', 'gone', '{"kind":"Service","metadata":{"name":"gone","creationTimestamp":"2025-12-01T00:00:00Z","deletionTimestamp":"2026-01-01T10:03:30Z"},"spec":{}}'),
		('2026-01-01 10:00:00', 'Secret', 'shop', 'db', '{"kind":"Secret","metadata":{"name":"db","annotations":{"a":"aHVudGVyMg=="}},"data":{"password":"aHVudGVyMg=="}}'),
		('2026-01-01 10:00:00', 'Pod', 'shop', 'cart-1', '{"kind":"Pod","metadata":{"name":"cart-1"},"status":{"phase":"Running","containerStatuses":[{"name":"cart","ready":false,"restartCount":7,"lastState":{"terminated":{"reason":"OOMKilled"}}}]}}'),
		('2026-01-01 10:00:00', 'Pod', 'shop', 'a-ok', '{"kind":"Pod","metadata":{"name":"a-ok"},"status":{"phase":"Running"}}')`)
	exec(`insert into logs values
		('2026-01-01 10:02:00', 'web', 'INFO', 'request 17 served', 'shop', 'web-2-a', 't', null),
		('2026-01-01 10:02:01', 'web', 'INFO', 'request 18 served', 'shop', 'web-2-a', 't', null),
		('2026-01-01 10:02:02', 'web', '', 'connection refused by cart:7070 [E100001] rolled out shop/Deployment/ads', 'shop', 'web-2-a', 't', null)`)
	exec(`insert into traces values
		('2026-01-01 10:00:00', 't1', 'a', '', 'GET /', 'Server', 'web', 20, 'Unset', '', null, null),
		('2026-01-01 10:00:00', 't1', 'b', 'a', 'cart.Get', 'Server', 'cart', 5, 'Unset', '', null, null),
		('2026-01-01 10:09:00', 't2', 'a', '', 'GET /', 'Server', 'web', 900, 'Error', 'cart is down', null, null),
		('2026-01-01 10:09:00', 't2', 'b', 'a', 'cart.Get', 'Server', 'cart', 800, 'Error', 'no memory', null, null)`)
	// Real exports have gaps, so every table gets a row with nothing in it.
	for _, name := range []string{"alerts", "events", "logs", "traces", "metrics", "objects"} {
		exec("insert into " + name + " select t.* from (select 1) left join " + name + " t on false")
	}
	exec(`insert into traces select timestamp '2026-01-01 10:00:00' + interval (i) minute, 'p' || i, 'p', '', 'Poll', 'Client', 'poller',
		3, case when i % 2 = 0 then 'Error' else 'Unset' end, '', null, null from range(10) r(i)`)
	exec(`insert into traces select timestamp '2026-01-01 10:00:00' + interval (i * 9) minute, 'w' || i, 'w', '', 'Watch', 'Client', 'watcher',
		600000, 'Error', 'deadline exceeded', null, null from range(2) r(i)`)
	exec(`insert into metrics select timestamp '2026-01-01 10:00:00' + interval (i) minute, 'memory', case when i < 6 then 10 else 100 end, 'pod', 'cart-1', 'shop', null, null, null, null from range(10) r(i)`)
	exec(`insert into metrics select timestamp '2026-01-01 10:00:00' + interval (i) minute, 'cpu', 1, 'pod', 'cart-1', 'shop', null, null, null, null from range(10) r(i)`)
	for _, name := range evidence.Tables {
		exec("copy " + name + " to '" + filepath.Join(dir, name+".parquet") + "' (format parquet)")
	}
	return err
}
