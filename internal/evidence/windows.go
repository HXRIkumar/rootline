package evidence

import (
	"context"
	"database/sql"
	"time"
)

// Window is the calls between services seen in the period that ended at End.
type Window struct {
	End   time.Time
	Calls []ServiceCall
}

// ServiceCalls splits a recording into equal periods and lists the calls in each, oldest first.
func (s *Store) ServiceCalls(ctx context.Context, name string, step time.Duration) ([]Window, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return nil, err
	}
	var out []Window
	_, err = in.query(ctx, func(rows *sql.Rows) (string, error) {
		var end time.Time
		var c ServiceCall
		if err := rows.Scan(&end, &c.Caller, &c.Callee, &c.Calls, &c.Errors, &c.P95Ms); err != nil {
			return "", err
		}
		if len(out) == 0 || !out[len(out)-1].End.Equal(end) {
			out = append(out, Window{End: end.UTC()})
		}
		last := &out[len(out)-1]
		last.Calls = append(last.Calls, c)
		return "", nil
	}, `
		select time_bucket(to_seconds($1::int), c.ts) + to_seconds($1::int) as ends, p.service, c.service, count(*),
		       count(*) filter (p.status ilike '%error%' or c.status ilike '%error%'), coalesce(quantile_cont(p.ms, 0.95), 0)
		from traces c join traces p on c.parent_id = p.span_id and c.trace_id = p.trace_id
		where c.service <> p.service and c.ts is not null group by all order by 1, 2, 3`, int(step.Seconds()))
	return out, err
}
