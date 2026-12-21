// Command intake watches a cluster and publishes what may matter to an incident: alerts from
// Prometheus, warning events, and every version of every object whose settings change.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"k8s.io/client-go/tools/clientcmd"

	"github.com/HXRIkumar/rootline/internal/bus"
	"github.com/HXRIkumar/rootline/internal/intake"
)

func main() {
	brokers := flag.String("brokers", "localhost:9092", "Kafka brokers, separated by commas")
	addr := flag.String("http", ":8080", "address Prometheus sends alerts to")
	namespaces := flag.String("namespaces", "shop", "namespaces to watch, separated by commas")
	kubeconfig := flag.String("kubeconfig", "", "path to a kubeconfig; empty means running inside the cluster")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, strings.Split(*brokers, ","), *addr, strings.Split(*namespaces, ","), *kubeconfig)
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("intake stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, brokers []string, addr string, namespaces []string, kubeconfig string) error {
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfig) // falls back to the pod's own account
	if err != nil {
		return err
	}
	client, err := bus.Connect(brokers)
	if err != nil {
		return err
	}
	defer client.Close()
	if err := bus.EnsureTopics(ctx, client, bus.Signals, bus.Objects); err != nil {
		return err
	}
	out := intake.Publisher{Client: client}

	web := &http.Server{Addr: addr, Handler: intake.Alerts(out), ReadHeaderTimeout: 5 * time.Second}
	failed := make(chan error, 3)
	go func() { failed <- web.ListenAndServe() }()
	go func() { failed <- intake.Watch(ctx, config, namespaces, out) }()
	go func() { failed <- intake.Tick(ctx, out, 30*time.Second) }()
	slog.Info("watching", "namespaces", namespaces, "alerts", addr)

	select {
	case err = <-failed:
	case <-ctx.Done():
		err = ctx.Err()
	}
	late, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return errors.Join(err, web.Shutdown(late))
}
