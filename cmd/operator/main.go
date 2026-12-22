// Command operator applies approved fixes, and takes them back if they don't help.
package main

import (
	"flag"
	"log/slog"
	"os"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/HXRIkumar/rootline/api/v1alpha1"
	"github.com/HXRIkumar/rootline/internal/operator"
)

func main() {
	namespace := flag.String("namespace", "rootline", "namespace that holds the fixes")
	prometheus := flag.String("prometheus", "http://prometheus-server.observe", "Prometheus, to see whether alerts stop")
	r := &operator.Reconciler{Now: time.Now}
	flag.DurationVar(&r.Expire, "expire", time.Hour, "how long a proposal waits for a decision")
	flag.DurationVar(&r.Settle, "settle", 2*time.Minute, "how long it must stay quiet to count as fixed")
	flag.DurationVar(&r.Patience, "patience", 10*time.Minute, "how long it gets to become quiet before it is taken back")
	flag.DurationVar(&r.Every, "every", 5*time.Second, "how often to look")
	flag.Parse()
	r.Monitoring = operator.Prometheus(*prometheus)
	ctrl.SetLogger(logr.FromSlogHandler(slog.Default().Handler()))
	if err := run(r, *namespace); err != nil {
		slog.Error("operator stopped", "error", err)
		os.Exit(1)
	}
}

func run(r *operator.Reconciler, namespace string) error {
	config, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		return err
	}
	m, err := ctrl.NewManager(config, ctrl.Options{
		Scheme: scheme, Metrics: server.Options{BindAddress: "0"},
		Cache: cache.Options{DefaultNamespaces: map[string]cache.Config{namespace: {}}},
	})
	if err != nil {
		return err
	}
	r.Client = m.GetClient()
	if err := r.Setup(m); err != nil {
		return err
	}
	slog.Info("waiting for approved fixes", "namespace", namespace)
	return m.Start(ctrl.SetupSignalHandler())
}
