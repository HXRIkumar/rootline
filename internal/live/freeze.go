// Package live copies the evidence about one incident out of a running cluster.
//
// The copy has the same tables as a saved incident. Every tool therefore works on both, the evidence
// can't change while it is being read, and the investigation can be repeated later.
package live

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/duckdb/duckdb-go/v2"
	"google.golang.org/protobuf/types/known/timestamppb"
	"k8s.io/client-go/dynamic"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/bus"
	"github.com/HXRIkumar/rootline/internal/evidence"
)

// Before is how much is copied from before the incident, to show what normal looked like.
const Before = 10 * time.Minute

// patience is how long one source gets to answer. Tests shorten it.
var patience = 45 * time.Second

// Cluster says where to find the evidence.
type Cluster struct {
	Prometheus, Loki, Jaeger string
	Brokers                  []string
	Kube                     dynamic.Interface
}

var safeName = regexp.MustCompile(`^inc-[0-9a-f]{16}$`)

// Freeze copies the evidence for an incident to root/<incident ID> and returns that ID. Freezing again
// replaces the copy, so it can be refreshed while an incident goes on.
func (c Cluster) Freeze(ctx context.Context, in *pb.Incident, root string, now time.Time) (string, error) {
	if !safeName.MatchString(in.GetId()) {
		return "", fmt.Errorf("unsafe incident ID %q", in.GetId())
	}
	from := in.GetOpened().AsTime().Add(-Before)
	for _, g := range in.GetGroups() {
		if at := g.GetFirst().GetAt().AsTime(); at.Before(from) {
			from = at.Add(-time.Minute) // a change that came long before the trouble
		}
	}
	rows := map[string][][]driver.Value{"alerts": alerts(in, now)}
	missing := map[string]string{}
	var failed error
	var mu sync.Mutex
	var wait sync.WaitGroup
	collect := func(table string, essential bool, get func(context.Context) ([][]driver.Value, error)) {
		wait.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, patience)
			defer cancel()
			found, err := get(ctx)
			mu.Lock()
			defer mu.Unlock()
			rows[table] = found
			switch {
			case err != nil && essential:
				failed = errors.Join(failed, fmt.Errorf("%s: %w", table, err))
			case err != nil:
				slog.Warn("carrying on without part of the evidence", "missing", table, "error", err)
				missing[table] = fmt.Sprintf("incomplete, %d rows", len(found))
			}
		})
	}
	// Without the cluster's own records there is nothing to investigate. A slow monitoring system is
	// different: it is often part of the incident, so the rest goes ahead and the gap is reported.
	collect("events", true, func(ctx context.Context) ([][]driver.Value, error) { return c.events(ctx, in.GetNamespaces(), from) })
	collect("objects", true, func(ctx context.Context) ([][]driver.Value, error) { return c.objects(ctx, in.GetNamespaces(), now) })
	collect("logs", false, func(ctx context.Context) ([][]driver.Value, error) { return c.logs(ctx, in.GetNamespaces(), from, now) })
	collect("traces", false, func(ctx context.Context) ([][]driver.Value, error) { return c.traces(ctx, from, now) })
	collect("metrics", false, func(ctx context.Context) ([][]driver.Value, error) {
		return c.metrics(ctx, in.GetNamespaces(), from, now)
	})
	wait.Wait()
	if failed != nil {
		return "", failed
	}
	return in.GetId(), save(ctx, rows, missing, filepath.Join(root, in.GetId()))
}

// save writes the tables to a temporary folder first, so a reader never sees half a copy.
func save(ctx context.Context, rows map[string][][]driver.Value, missing map[string]string, dir string) (err error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".freezing-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	connector, err := duckdb.NewConnector("", nil)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, connector.Close()) }()
	conn, err := connector.Connect(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	exec := func(q string) error {
		_, err := conn.(driver.ExecerContext).ExecContext(ctx, q, nil)
		return err
	}
	for _, table := range evidence.Tables {
		if err := exec(evidence.EmptyTable[table]); err != nil {
			return err
		}
		appender, err := duckdb.NewAppenderFromConn(conn, "", table)
		if err != nil {
			return err
		}
		for _, row := range rows[table] {
			if err := appender.AppendRow(row...); err != nil {
				return errors.Join(fmt.Errorf("%s: %w", table, err), appender.Close())
			}
		}
		if err := appender.Close(); err != nil {
			return fmt.Errorf("%s: %w", table, err)
		}
		if err := exec(fmt.Sprintf("copy %s to '%s' (format parquet, codec zstd)", table, filepath.Join(tmp, table+".parquet"))); err != nil {
			return err
		}
	}
	if len(missing) > 0 {
		text, err := json.Marshal(missing)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(tmp, evidence.MissingFile), text, 0o600); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}

// alerts are taken from the incident itself, because that is what opened it.
func alerts(in *pb.Incident, now time.Time) [][]driver.Value {
	var out [][]driver.Value
	for _, g := range in.GetGroups() {
		s := g.GetFirst()
		if s.GetKind() != pb.SignalKind_SIGNAL_KIND_ALERT {
			continue
		}
		labels := map[string]string{"alertname": s.GetTitle(), "namespace": s.GetNamespace(), "severity": s.GetSeverity()}
		if s.GetService() != "" {
			labels["service_name"] = s.GetService()
		}
		if len(s.GetObject()) > 4 && s.GetObject()[:4] == "Pod/" {
			labels["pod"] = s.GetObject()[4:]
		}
		text, _ := json.Marshal(labels) // a map of strings always encodes
		for _, at := range []*timestamppb.Timestamp{s.GetAt(), g.GetLast()} {
			out = append(out, []driver.Value{now.UTC().Format(time.RFC3339), at.AsTime(), "firing", s.GetTitle(), s.GetSeverity(),
				null(s.GetNamespace()), null(s.GetService()), s.GetDetail(), string(text)})
			if g.GetCount() == 1 {
				break
			}
		}
	}
	return out
}

// objects joins the recorded history from Kafka with the state of the cluster right now.
func (c Cluster) objects(ctx context.Context, namespaces []string, now time.Time) ([][]driver.Value, error) {
	history, err := bus.ReadAll[pb.ObjectVersion](ctx, c.Brokers, bus.Objects)
	if err != nil {
		return nil, err
	}
	var out [][]driver.Value
	for _, v := range history {
		if !contains(namespaces, v.GetNamespace()) {
			continue
		}
		body := v.GetBody()
		if v.GetDeleted() {
			if body, err = markDeleted(body, v.GetAt().AsTime()); err != nil {
				return nil, err
			}
		}
		out = append(out, []driver.Value{v.GetAt().AsTime(), v.GetKind(), v.GetNamespace(), v.GetName(), body})
	}
	current, err := c.current(ctx, namespaces, now)
	return append(out, current...), err
}

// markDeleted records the time of deletion in the object itself, where Kubernetes keeps it too.
func markDeleted(body string, at time.Time) (string, error) {
	var o map[string]any
	if err := json.Unmarshal([]byte(body), &o); err != nil {
		return "", err
	}
	meta, ok := o["metadata"].(map[string]any)
	if !ok {
		return body, nil
	}
	meta["deletionTimestamp"] = at.UTC().Format(time.RFC3339)
	text, err := json.Marshal(o)
	return string(text), err
}

func null(s string) driver.Value {
	if s == "" {
		return nil
	}
	return s
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
