// Command correlator groups signals from Kafka into incidents.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/HXRIkumar/rootline/internal/bus"
)

func main() {
	brokers := flag.String("brokers", "localhost:9092", "Kafka brokers, separated by commas")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("grouping signals", "from", bus.Signals, "to", bus.Incidents)
	err := bus.Correlate(ctx, strings.Split(*brokers, ","), bus.Signals, bus.Incidents, 0)
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("correlator stopped", "error", err)
		os.Exit(1)
	}
}
