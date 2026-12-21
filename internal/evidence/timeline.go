package evidence

import (
	"context"
	"database/sql"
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
		select min(active_at)::timestamp at_, format('alert {} began ({}){}{}', name, severity,
		       coalesce(' namespace=' || namespace, ''), coalesce(' service=' || service, ''))
		from alerts where severity in ('critical', 'warning', 'error') and active_at is not null
		group by name, severity, namespace, service order by at_ desc`)
	if err != nil {
		return Result{}, err
	}
	failures, err := collect(12, `with `+operations+`
		select coalesce(surge_at, first_bad), format('failures surge: {} {} [{}], {} errors{}', coalesce(service, '-'),
		       coalesce(span_name, '-'), coalesce(kind, '-'), bad, case when sample = '' then '' else ': ' || left(sample, 160) end)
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
	for _, more := range [][]moment{alerts, failures, warnings} {
		all = append(all, more...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
	lines := make([]string, len(all))
	for i, m := range all {
		lines[i] = m.at.UTC().Format(time.TimeOnly) + " " + m.text
	}
	// Keep the latest entries: recordings begin long before an incident does.
	if extra := len(lines) - maxItems; extra > 0 {
		lines = lines[extra:]
	}
	return in.result("time", lines, len(all), "the earliest entries are left out"), nil
}
