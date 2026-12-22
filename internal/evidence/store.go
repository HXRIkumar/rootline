// Package evidence answers questions about one incident with short, citable facts.
//
// An incident is a folder of Parquet tables. Saved benchmark incidents and evidence frozen from a
// live cluster have the same tables, so every tool works on both and any investigation can be rerun
// on exactly the same input.
package evidence

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	_ "github.com/duckdb/duckdb-go/v2" // registers the "duckdb" driver

	"github.com/HXRIkumar/rootline/internal/kube"
)

const (
	maxItems = 40    // rows shown per answer
	maxLine  = 420   // characters per fact
	maxTotal = 9_000 // characters per answer, about 2,500 tokens
)

// ErrUnknownIncident is returned for a name that is not a folder of evidence.
var ErrUnknownIncident = errors.New("unknown incident")

var (
	// Tables are the Parquet files that make up an incident.
	Tables       = []string{"alerts", "events", "objects", "logs", "traces", "metrics"}
	incidentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,80}$`)
)

// Item is one citable fact.
type Item struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// Claim means that an application wrote the text. Anyone who can make a program log a line can
	// write it, so it can't prove anything about the cluster by itself.
	Claim bool `json:"claim,omitempty"`
}

// Result is a size-limited answer.
type Result struct {
	Items []Item `json:"items"`
	Total int    `json:"total"`
	Hint  string `json:"hint,omitempty"`
}

// Store serves every incident found under one folder.
type Store struct {
	root string

	mu        sync.Mutex
	incidents map[string]*incident
}

// MissingFile lists the tables that could not be copied in full, with the reason.
const MissingFile = "missing.json"

type incident struct {
	db      *sql.DB
	missing map[string]string

	mu     sync.Mutex
	issued map[string]Item // evidence by ID, for checking citations later
}

// NewStore serves the incidents under root. It opens each one on first use.
func NewStore(root string) *Store {
	return &Store{root: root, incidents: map[string]*incident{}}
}

// Close releases every open incident.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	for _, in := range s.incidents {
		errs = append(errs, in.db.Close())
	}
	s.incidents = map[string]*incident{}
	return errors.Join(errs...)
}

// Forget closes an incident, so its files are read again the next time it is used.
func (s *Store) Forget(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.incidents[name]
	if !ok {
		return nil
	}
	delete(s.incidents, name)
	return in.db.Close()
}

// Incidents lists the incidents that can be investigated.
func (s *Store) Incidents() ([]string, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, e := range entries {
		if !e.IsDir() || !incidentName.MatchString(e.Name()) {
			continue
		}
		if _, err := os.Stat(filepath.Join(s.root, e.Name(), "events.parquet")); err == nil {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

func (s *Store) open(ctx context.Context, name string) (*incident, error) {
	// The pattern allows no path separators, so a name can't reach outside the evidence folder.
	if !incidentName.MatchString(name) {
		return nil, fmt.Errorf("%w: %q", ErrUnknownIncident, name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if in, ok := s.incidents[name]; ok {
		return in, nil
	}
	dir := filepath.Join(s.root, name)
	if _, err := os.Stat(filepath.Join(dir, "events.parquet")); err != nil {
		return nil, fmt.Errorf("%w: %q", ErrUnknownIncident, name)
	}
	db, err := sql.Open("duckdb", "")
	if err != nil {
		return nil, err
	}
	setup := []string{"set TimeZone='UTC'", "set memory_limit='1GB'", "set threads=4"}
	for _, t := range Tables {
		file := strings.ReplaceAll(filepath.Join(dir, t+".parquet"), "'", "''")
		if _, err := os.Stat(filepath.Join(dir, t+".parquet")); err != nil {
			setup = append(setup, EmptyTable[t]) // an incident with no alerts has no alerts file
			continue
		}
		setup = append(setup, fmt.Sprintf("create view %s as select * from read_parquet('%s')", t, file))
	}
	db.SetMaxOpenConns(1) // settings belong to a connection, and views are in memory
	for _, q := range setup {
		if _, err := db.ExecContext(context.WithoutCancel(ctx), q); err != nil {
			return nil, errors.Join(fmt.Errorf("open %s: %w", name, err), db.Close())
		}
	}
	in := &incident{db: db, issued: map[string]Item{}}
	if text, err := os.ReadFile(filepath.Join(dir, MissingFile)); err == nil {
		if err := json.Unmarshal(text, &in.missing); err != nil {
			return nil, errors.Join(err, db.Close())
		}
	}
	s.incidents[name] = in
	return in, nil
}

// EmptyTable creates each table, for incidents that lack a file.
var EmptyTable = map[string]string{
	"alerts":  "create table alerts(snapshot varchar, active_at timestamptz, state varchar, name varchar, severity varchar, namespace varchar, service varchar, description varchar, labels varchar)",
	"events":  "create table events(ts timestamp, namespace varchar, reason varchar, message varchar, type varchar, count int, object_kind varchar, object_name varchar, source varchar)",
	"objects": "create table objects(ts timestamp, kind varchar, namespace varchar, name varchar, body varchar)",
	"logs":    "create table logs(ts timestamp, service varchar, severity varchar, body varchar, namespace varchar, pod varchar, trace_id varchar, attributes varchar)",
	"traces":  "create table traces(ts timestamp, trace_id varchar, span_id varchar, parent_id varchar, span_name varchar, kind varchar, service varchar, ms double, status varchar, message varchar, attributes varchar, exceptions varchar)",
	"metrics": "create table metrics(ts timestamp, metric varchar, value double, subject_kind varchar, subject varchar, namespace varchar, bucket_le varchar, metric_type varchar, status_code varchar, tags varchar)",
}

// result numbers the facts, remembers what was handed out and enforces the size limit.
func (in *incident) result(prefix string, lines []string, total int, hint string) Result {
	in.mu.Lock()
	defer in.mu.Unlock()
	res := Result{Items: []Item{}, Total: total}
	size := 0
	for _, line := range lines {
		line = kube.Clip(looksLikeID.ReplaceAllString(oneLine(line), "($1)"), maxLine)
		if len(res.Items) == maxItems || size+len(line) > maxTotal {
			break
		}
		id := in.newID(prefix, line)
		in.issued[id] = Item{ID: id, Text: line, Claim: prefix == "log"}
		res.Items = append(res.Items, in.issued[id])
		size += len(line)
	}
	if len(res.Items) < total {
		res.Hint = fmt.Sprintf("showing %d of %d; %s", len(res.Items), total, hint)
	}
	return res
}

// newID derives a short number from the content. Models copy "E482913" reliably; they often mistype
// longer codes, which made real evidence look invented.
func (in *incident) newID(prefix, text string) string {
	sum := sha256.Sum256([]byte(prefix + "\x00" + text))
	for n := binary.BigEndian.Uint32(sum[:4]); ; n++ {
		id := fmt.Sprintf("E%06d", n%1_000_000)
		if known, taken := in.issued[id]; !taken || known.Text == text {
			return id // two facts with one number is rare, and then the second takes the next one
		}
	}
}

// Lookup returns the text behind evidence IDs, and the IDs this server never handed out.
func (s *Store) Lookup(ctx context.Context, name string, ids []string) ([]Item, []string, error) {
	in, err := s.open(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	items, missing := []Item{}, []string{}
	for _, id := range ids {
		if item, ok := in.issued[id]; ok {
			items = append(items, item)
		} else {
			missing = append(missing, id)
		}
	}
	return items, missing, nil
}

// looksLikeID finds text dressed up as numbered evidence. Only the server numbers facts, so brackets
// around such a number inside a log line or message are forged.
var looksLikeID = regexp.MustCompile(`\[(E\d{6})\]`)

var spaces = regexp.MustCompile(`\s+`)

func oneLine(s string) string { return strings.TrimSpace(spaces.ReplaceAllString(s, " ")) }

// query runs a statement and formats each row into one fact.
func (in *incident) query(ctx context.Context, format func(*sql.Rows) (string, error), q string, args ...any) ([]string, error) {
	rows, err := in.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	lines := []string{}
	for rows.Next() {
		line, err := format(rows)
		if err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	return lines, rows.Err()
}

// textRow is for queries that build the whole line in SQL.
func textRow(rows *sql.Rows) (string, error) {
	var s string // a NULL here is a bug in the query, so let Scan report it
	err := rows.Scan(&s)
	return s, err
}
