// Command mapper builds the service map in Neo4j from the traces of an incident.
//
//	mapper -incidents data/itbench -incident Scenario-83 -affected email
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"time"

	"github.com/HXRIkumar/rootline/internal/evidence"
	"github.com/HXRIkumar/rootline/internal/graph"
)

func main() {
	uri := flag.String("neo4j", "bolt://localhost:7687", "Neo4j address")
	user := flag.String("user", "", "Neo4j user; the password comes from NEO4J_PASSWORD")
	incidents := flag.String("incidents", "data/itbench", "folder with one sub-folder of evidence per incident")
	incident := flag.String("incident", "", "incident to map")
	step := flag.Duration("step", time.Minute, "period covered by one observation")
	affected := flag.String("affected", "", "also list what depends on this service")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *uri, *user, *incidents, *incident, *affected, *step); err != nil {
		fmt.Fprintln(os.Stderr, "mapper:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, uri, user, incidents, incident, affected string, step time.Duration) (err error) {
	store := evidence.NewStore(incidents)
	defer func() { err = errors.Join(err, store.Close()) }()
	windows, err := store.ServiceCalls(ctx, incident, step)
	if err != nil {
		return err
	}
	if len(windows) == 0 {
		return errors.New("this incident has no traces between services")
	}
	m, err := graph.Open(ctx, uri, user, os.Getenv("NEO4J_PASSWORD"), incident)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, m.Close(context.WithoutCancel(ctx))) }()
	for _, w := range windows {
		if err := m.Observe(ctx, w.End, w.Calls); err != nil {
			return err
		}
	}
	links, err := m.History(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("%d observations from %s to %s, %d links\n", len(windows), windows[0].End.Format(time.TimeOnly), windows[len(windows)-1].End.Format(time.TimeOnly), len(links))
	for _, l := range links {
		until := "still in use"
		if !l.ValidTo.IsZero() {
			until = "until " + l.ValidTo.Format(time.TimeOnly)
		}
		fmt.Printf("  %-16s -> %-16s from %s %-14s calls=%d errors=%d\n", l.Caller, l.Callee, l.ValidFrom.Format(time.TimeOnly), until, l.Calls, l.Errors)
	}
	if affected == "" {
		return nil
	}
	hops, err := m.Affected(ctx, affected, windows[len(windows)-1].End)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(hops))
	for name := range hops {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if hops[names[i]] != hops[names[j]] {
			return hops[names[i]] < hops[names[j]]
		}
		return names[i] < names[j]
	})
	fmt.Printf("if %s fails:", affected)
	for _, name := range names {
		fmt.Printf(" %s (%d away)", name, hops[name])
	}
	fmt.Println()
	return nil
}
