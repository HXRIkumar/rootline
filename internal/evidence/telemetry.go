package evidence

import (
	"context"
	"database/sql"
)

// Alerts lists each alert once, with how long it was seen.
func (s *Store) Alerts(ctx context.Context, name string) (Result, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return Result{}, err
	}
	lines, err := in.query(ctx, textRow, `
		select format('{} severity={} namespace={}{}{} active since {}{}, seen in {} of {} checks: {}',
		              coalesce(name, 'unnamed alert'), coalesce(severity, '-'), coalesce(namespace, '-'),
		              coalesce(' service=' || service, ''), coalesce(' pod=' || pod, ''),
		              coalesce(strftime(min(active_at)::timestamp, '%H:%M:%S'), '-'),
		              case when count(distinct active_at) < 2 then '' else
		                format(', cleared and fired again {} times, latest from {}', count(distinct active_at) - 1,
		                       strftime(max(active_at)::timestamp, '%H:%M:%S')) end,
		              count(distinct snapshot), (select count(distinct snapshot) from alerts),
		              coalesce(arg_max(description, snapshot), ''))
		from (select *, labels::json->>'$.pod' pod from alerts) group by name, severity, namespace, service, pod
		order by case severity when 'critical' then 0 when 'warning' then 1 else 2 end,
		         max(active_at) desc nulls last, name, namespace, service, pod`)
	if err != nil {
		return Result{}, err
	}
	return in.result("alert", lines, len(lines), "less severe alerts are left out"), nil
}

// EventsQuery filters Kubernetes events. Empty fields match everything.
type EventsQuery struct {
	Namespace, Object, Contains string
	WarningsOnly                bool
}

// Events groups repeated Kubernetes events, warnings first.
func (s *Store) Events(ctx context.Context, name string, q EventsQuery) (Result, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return Result{}, err
	}
	lines, err := in.query(ctx, textRow, `
		with matched as (
			select * from events
			where ($1 = '' or namespace = $1)
			  and ($2 = '' or contains(lower(object_kind || '/' || object_name), lower($2)))
			  and ($3 = '' or contains(lower(coalesce(reason, '') || ' ' || coalesce(message, '')), lower($3)))
			  and (not $4 or type = 'Warning')
			  -- Some exports repeat each event without its object or message. Those copies say nothing.
			  and (object_name is not null or nullif(message, '') is not null)
		)
		select format('{} {} {}/{}/{} x{} {}-{}: {}', coalesce(type, '-'), coalesce(reason, '-'),
		              coalesce(namespace, '-'), coalesce(object_kind, '-'), coalesce(object_name, '-'), greatest(count(*), max(coalesce(count, 1))),
		              coalesce(strftime(min(ts), '%H:%M:%S'), '-'), coalesce(strftime(max(ts), '%H:%M:%S'), '-'),
		              coalesce(arg_max(message, ts), ''))
		from matched
		group by type, reason, namespace, object_kind, object_name,
		         regexp_replace(coalesce(message, ''), '[0-9]+', '#', 'g')
		order by (type = 'Warning') desc, max(ts) desc, count(*) desc, object_kind, object_name, reason`,
		q.Namespace, q.Object, q.Contains, q.WarningsOnly)
	if err != nil {
		return Result{}, err
	}
	return in.result("event", lines, len(lines), "narrow by namespace, object or contains"), nil
}

// LogsQuery filters log lines. Empty fields match everything.
type LogsQuery struct {
	Service, Pod, Contains string
	ErrorsOnly             bool
}

// Logs groups log lines that differ only in numbers and IDs, errors first.
func (s *Store) Logs(ctx context.Context, name string, q LogsQuery) (Result, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return Result{}, err
	}
	lines, err := in.query(ctx, textRow, `
		with matched as (
			select *, (upper(coalesce(severity, '')) in ('ERROR', 'FATAL', 'CRITICAL')
			           or regexp_matches(left(body, 2000), '(?i)\b(error|exception|failed|failure|panic|refused|timed? ?out|unavailable)\b')) bad
			from logs
			where ($1 = '' or contains(lower(service), lower($1)))
			  and ($2 = '' or contains(lower(pod), lower($2)))
			  and ($3 = '' or contains(lower(body), lower($3)))
		)
		select format('{} {} x{} {}-{}, the application says: {}', coalesce(service, pod, '-'), coalesce(nullif(severity, ''), '-'),
		              count(*), coalesce(strftime(min(ts), '%H:%M:%S'), '-'), coalesce(strftime(max(ts), '%H:%M:%S'), '-'),
		              coalesce(arg_min(left(body, 380), ts), any_value(left(body, 380)), ''))
		from matched where bad or not $4
		group by coalesce(service, pod, '-'), severity, bad,
		         regexp_replace(left(body, 160), '[0-9a-fA-F-]{8,}|[0-9]+', '#', 'g')
		order by bad desc, count(*) desc, min(ts), 1`,
		q.Service, q.Pod, q.Contains, q.ErrorsOnly)
	if err != nil {
		return Result{}, err
	}
	lines, err = in.withCoverage(ctx, "logs", lines)
	return in.result("log", lines, len(lines), "narrow by service, pod or contains"), err
}

// operations measures each traced operation early and late in the recording, and says how its failures
// developed. Trouble that was there from the start is background, however high its error rate.
const operations = `
	window_ as (select min(ts) lo, max(ts) hi from traces),
	spans as (
		select t.*, t.ts < lo + (hi - lo) / 3 early, t.ts > hi - (hi - lo) / 3 late, status ilike '%error%' bad
		from traces t, window_ where $1 = '' or contains(lower(service), lower($1))
	),
	slots as (
		select service, span_name, kind, date_trunc('minute', ts) slot, count(*) filter (bad) bad from spans group by all
	),
	surge as ( -- the first minute with at least half as many failures as the worst minute. Failures
		-- while the system started up are skipped when there are later ones to choose from.
		select service, span_name, kind, coalesce(min(slot) filter (settled), min(slot)) surge_at from (
			select *, max(bad) over (partition by service, span_name, kind, settled) worst from (
				select slots.*, slot >= lo + (hi - lo) / 3 settled from slots, window_)
		) where bad > 0 and bad * 2 >= worst group by all
	),
	measured as (
		select service, span_name, kind, count(*) n, count(*) filter (bad) bad,
		       quantile_cont(ms, 0.95) filter (early) p95_early, quantile_cont(ms, 0.95) filter (late) p95_late,
		       100.0 * count(*) filter (bad and early) / nullif(count(*) filter (early), 0) err_early,
		       100.0 * count(*) filter (bad and late) / nullif(count(*) filter (late), 0) err_late,
		       median(ms) filter (bad) ms_bad, min(ts) filter (bad) first_bad,
		       coalesce(mode(nullif(message, '')) filter (bad), any_value(left(exceptions, 300)) filter (bad and length(exceptions) > 4), '') sample
		from spans group by all
	),
	ops as (
		select *, case
			when bad = 0 then 'healthy'
			when ms_bad >= 300000 then 'long-lived' -- a stream open for minutes normally ends at its time limit
			when err_early is null or coalesce(err_late, err_early) - err_early > 0.5 or (err_early = 0 and bad > 0) then 'new'
			else 'steady' end as trend
		from measured left join surge using (service, span_name, kind)
	)`

// Traces summarises each operation: how often it ran, failed, and how slow it was early and late.
func (s *Store) Traces(ctx context.Context, name, service string, errorsOnly bool) (Result, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return Result{}, err
	}
	lines, err := in.query(ctx, textRow, `with `+operations+`
		select format('{} {} [{}] calls={} errors={}{}, error rate {}% -> {}%, p95 {}ms -> {}ms{}',
		              coalesce(service, '-'), coalesce(span_name, '-'), coalesce(kind, '-'), n, bad,
		              case trend
		                when 'new' then coalesce(strftime(first_bad, ' NEW FAILURES, first %H:%M:%S'), '') || coalesce(strftime(surge_at, ', surging from %H:%M'), '')
		                when 'steady' then ' (steady since the recording began, so background)'
		                when 'long-lived' then ' (long-lived streams ending at their time limit, usually normal)'
		                else '' end,
		              coalesce(round(err_early, 1)::varchar, '-'), coalesce(round(err_late, 1)::varchar, '-'),
		              coalesce(round(p95_early, 1)::varchar, '-'), coalesce(round(p95_late, 1)::varchar, '-'),
		              case when sample = '' then '' else ', the application says: ' || left(sample, 260) end)
		from ops where bad > 0 or not $2
		order by case trend when 'new' then 0 when 'steady' then 2 when 'long-lived' then 3 else 1 end, bad desc,
		         coalesce(p95_late, 0) / greatest(coalesce(p95_early, p95_late, 1), 1) desc, n desc, service, span_name, kind`,
		service, errorsOnly)
	if err != nil {
		return Result{}, err
	}
	lines, err = in.withCoverage(ctx, "traces", lines)
	return in.result("trace", lines, len(lines), "narrow by service, or errors only"), err
}

// ServiceCall is one edge of the service map.
type ServiceCall struct {
	Caller, Callee string
	Calls, Errors  int64
	P95Ms          float64
}

// ServiceMap shows which service calls which, from parent and child spans.
func (s *Store) ServiceMap(ctx context.Context, name string) (Result, []ServiceCall, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return Result{}, nil, err
	}
	calls := []ServiceCall{}
	lines, err := in.query(ctx, func(rows *sql.Rows) (string, error) {
		var c ServiceCall
		var line string
		if err := rows.Scan(&c.Caller, &c.Callee, &c.Calls, &c.Errors, &c.P95Ms, &line); err != nil {
			return "", err
		}
		calls = append(calls, c)
		return line, nil
	}, `
		with edges as (
			select p.service caller, c.service callee, count(*) n,
			       count(*) filter (p.status ilike '%error%' or c.status ilike '%error%') bad,
			       coalesce(quantile_cont(p.ms, 0.95), 0) p95,
			       count(*) filter (c.ts < lo + (hi - lo) / 3) early, count(*) filter (c.ts > hi - (hi - lo) / 3) late
			from traces c join traces p on c.parent_id = p.span_id and c.trace_id = p.trace_id,
			     (select min(ts) lo, max(ts) hi from traces)
			where c.service <> p.service group by all
		)
		select caller, callee, n, bad, p95,
		       format('{} -> {} calls={} errors={} p95={}ms, calls early {} late {}', caller, callee, n, bad, round(p95, 1), early, late)
		from edges order by bad desc, n desc, caller, callee`)
	if err != nil {
		return Result{}, nil, err
	}
	lines, err = in.withCoverage(ctx, "traces", lines)
	return in.result("map", lines, len(lines), "quieter calls are left out"), calls, err
}

// Metrics compares the first and last third of the incident and lists the biggest movers.
func (s *Store) Metrics(ctx context.Context, name, subject, metric string) (Result, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return Result{}, err
	}
	lines, err := in.query(ctx, textRow, `
		with matched as (
			select * from metrics
			where ($1 = '' or contains(lower(subject), lower($1))) and ($2 = '' or contains(lower(metric), lower($2)))
			  and value is not null and not isnan(value)
		),
		window_ as (select min(ts) lo, max(ts) hi from matched),
		series as (
			select subject_kind, subject, metric, coalesce(metric_type, '') type, coalesce(status_code, '') status,
			       avg(value) filter (ts < lo + (hi - lo) / 3) early, avg(value) filter (ts > hi - (hi - lo) / 3) late,
			       min(value) low, max(value) high, arg_max(ts, value) peak, count(*) n
			from matched, window_ group by all
		)
		select format('{} {} {}{}{}: early avg {}, late avg {}, min {}, max {} at {}', subject_kind, subject, metric,
		              case when type = '' then '' else ' ' || type end, case when status = '' then '' else ' ' || status end,
		              coalesce(printf('%.4g', early), '-'), coalesce(printf('%.4g', late), '-'),
		              printf('%.4g', low), printf('%.4g', high), strftime(peak, '%H:%M:%S'))
		from series
		order by abs(coalesce(late, 0) - coalesce(early, 0)) / greatest(abs(coalesce(early, 0)), abs(coalesce(late, 0)), 1e-9) desc,
		         n desc, subject, metric, type, status`, subject, metric)
	if err != nil {
		return Result{}, err
	}
	return in.result("metric", lines, len(lines), "narrow by subject or metric"), nil
}
