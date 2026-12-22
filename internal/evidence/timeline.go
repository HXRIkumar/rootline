package evidence

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"
)

// Timeline merges changes, alerts, warnings and new failures into one list, oldest first. Seeing them
// in order is the quickest way to find what happened just before things got worse.
func (s *Store) Timeline(ctx context.Context, name string) (Result, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return Result{}, err
	}
	var start sql.NullTime
	err = in.db.QueryRowContext(ctx, `select min(t) from (
		select min(ts) t from traces union all select min(ts) from logs union all select min(ts) from metrics)`).Scan(&start)
	if err != nil {
		return Result{}, err
	}
	collect := func(limit int, q string, args ...any) ([]moment, error) {
		var out []moment
		_, err := in.query(ctx, func(rows *sql.Rows) (string, error) {
			var m moment
			err := rows.Scan(&m.at, &m.text)
			out = append(out, m)
			return "", err
		}, q, args...)
		return out[:min(len(out), limit)], err
	}

	coverage, err := in.coverage(ctx)
	if err != nil {
		return Result{}, err
	}
	edits, created, err := in.changes(ctx, "")
	if err != nil {
		return Result{}, err
	}
	all := []moment{}
	perObject := map[string]int{}
	for _, e := range edits {
		object := strings.Join(strings.Fields(e.text)[:min(2, len(strings.Fields(e.text)))], " ")
		if perObject[object]++; perObject[object] <= 2 && len(all) < 12 { // one busy object must not hide the rest
			all = append(all, e)
		}
	}
	for _, c := range created {
		if c.at.After(start.Time) && len(all) < 24 { // older objects are the system itself
			all = append(all, c)
		}
	}
	alerts, err := collect(14, `
		select max(active_at)::timestamp at_, format('alert {} began ({}){}{}{}{}', name, severity,
		       coalesce(' namespace=' || namespace, ''), coalesce(' service=' || service, ''), coalesce(' pod=' || pod, ''),
		       case when count(distinct active_at) < 2 then '' else
		         strftime(min(active_at)::timestamp, ', and had fired before, first at %H:%M:%S') end)
		from (select *, labels::json->>'$.pod' pod from alerts)
		where severity in ('critical', 'warning', 'error') and active_at is not null
		group by name, severity, namespace, service, pod order by at_ desc`)
	if err != nil {
		return Result{}, err
	}
	failures, err := collect(12, `with `+operations+`
		select coalesce(surge_at, first_bad), format('failures surge: {} {} [{}], {} errors{}', coalesce(service, '-'),
		       coalesce(span_name, '-'), coalesce(kind, '-'), bad, case when sample = '' then '' else ', the application says: ' || left(sample, 160) end)
		from ops where trend = 'new' order by bad desc, service, span_name, kind`, "")
	if err != nil {
		return Result{}, err
	}
	warnings, err := collect(12, `
		select min(ts) at_, format('warning {} on {}/{}/{}: {}', reason, coalesce(namespace, '-'), object_kind, object_name,
		       left(coalesce(arg_min(message, ts), ''), 180))
		from events where type = 'Warning' and object_name is not null and ts is not null
		group by reason, namespace, object_kind, object_name order by at_ desc`)
	if err != nil {
		return Result{}, err
	}
	// Operators and other add-ons act through custom resources. Their activity is easily lost among
	// thousands of routine events, so it is listed by name, without the random suffix of each copy.
	custom, err := in.query(ctx, textRow, `
		select format('custom resource {}/{}/{} active from {} to {} ({} copies, {} events): {}', coalesce(namespace, '-'), object_kind,
		       arg_max(object_name, ts), strftime(min(ts), '%H:%M:%S'), strftime(max(ts), '%H:%M:%S'), count(distinct object_name),
		       count(*), left(coalesce(mode(message), mode(reason), ''), 120))
		from events where object_name is not null and ts is not null and object_kind not in (select unnest($1::varchar[]))
		group by namespace, object_kind, regexp_replace(object_name, '-[a-z0-9]{5}$', '') order by count(*) desc, 1 limit 8`, builtin)
	if err != nil {
		return Result{}, err
	}
	for _, more := range [][]moment{alerts, failures, warnings} {
		all = append(all, more...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
	lines := make([]string, len(all))
	for i, m := range all {
		lines[i] = m.at.UTC().Format(time.TimeOnly) + " " + m.text
	}
	// Keep the latest entries: recordings begin long before an incident does.
	total := len(lines) + 1 + len(custom)
	if extra := total - maxItems; extra > 0 {
		lines = lines[extra:]
	}
	recorded := "recorded: " + describe(coverage)
	for _, table := range slices.Sorted(maps.Keys(in.missing)) {
		recorded += "; NOT FULLY AVAILABLE: " + table + " (" + in.missing[table] + ")"
	}
	lines = append(append([]string{recorded}, custom...), lines...)
	return in.result("time", lines, total, "the earliest entries are left out"), nil
}

// builtin kinds come with Kubernetes. Anything else was added by an operator.
var builtin = []string{"Pod", "ReplicaSet", "Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob", "Node", "Service", "Ingress",
	"Namespace", "ConfigMap", "Secret", "PersistentVolume", "PersistentVolumeClaim", "VolumeAttachment", "HorizontalPodAutoscaler",
	"PodDisruptionBudget", "Lease", "Endpoints", "EndpointSlice", "ServiceAccount", "CertificateSigningRequest", "NetworkPolicy", "ResourceQuota"}

type span struct {
	table    string
	from, to time.Time
}

// coverage says which period each kind of data covers. They often differ, and an incident can't show
// up in data that stops before it.
func (in *incident) coverage(ctx context.Context) ([]span, error) {
	var spans []span
	for _, table := range []string{"traces", "logs", "metrics", "events", "objects"} {
		var from, to sql.NullTime
		if err := in.db.QueryRowContext(ctx, "select min(ts), max(ts) from "+table).Scan(&from, &to); err != nil {
			return nil, err
		}
		if from.Valid {
			spans = append(spans, span{table, from.Time.UTC(), to.Time.UTC()})
		}
	}
	return spans, nil
}

func describe(spans []span) string {
	parts := make([]string, len(spans))
	for i, s := range spans {
		parts[i] = s.table + " " + s.from.Format(time.TimeOnly) + " to " + s.to.Format(time.TimeOnly)
	}
	return strings.Join(parts, ", ")
}

// withCoverage puts a warning first when a table ends well before the rest of the recording.
func (in *incident) withCoverage(ctx context.Context, table string, lines []string) ([]string, error) {
	if why, ok := in.missing[table]; ok {
		return append([]string{"WARNING: " + table + " could not be collected in full (" + why + "). Nothing found here doesn't mean that nothing happened."}, lines...), nil
	}
	spans, err := in.coverage(ctx)
	if err != nil {
		return nil, err
	}
	var own, longest span
	for _, s := range spans {
		if s.table == table {
			own = s
		}
		if s.to.After(longest.to) {
			longest = s
		}
	}
	if own.table == "" || longest.to.Sub(own.to) < 3*time.Minute {
		return lines, nil
	}
	return append([]string{"WARNING: " + table + " stop at " + own.to.Format(time.TimeOnly) + ", but the recording goes on until " +
		longest.to.Format(time.TimeOnly) + ". Anything that went wrong later is missing here; use the timeline, events and metrics for it."}, lines...), nil
}
