// Command toolserver gives read-only access to incident evidence over gRPC and MCP.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/evidence"
	"github.com/HXRIkumar/rootline/internal/live"
	"github.com/HXRIkumar/rootline/internal/server"
)

func main() {
	incidents := flag.String("incidents", "data/itbench", "folder with one sub-folder of evidence per incident")
	grpcAddr := flag.String("grpc", "127.0.0.1:7070", "gRPC address")
	mcpAddr := flag.String("mcp", "127.0.0.1:7071", "MCP address; agents connect to /mcp/{incident}")
	var cluster live.Cluster
	flag.StringVar(&cluster.Prometheus, "prometheus", "http://localhost:9090", "Prometheus, with -live")
	flag.StringVar(&cluster.Loki, "loki", "http://localhost:3100", "Loki, with -live")
	flag.StringVar(&cluster.Jaeger, "jaeger", "http://localhost:16686", "Jaeger, with -live")
	brokers := flag.String("brokers", "localhost:9092", "Kafka brokers, separated by commas, with -live")
	kubeconfig := flag.String("kubeconfig", "", "path to a kubeconfig, with -live; empty means running inside the cluster")
	isLive := flag.Bool("live", false, "also serve incidents from a running cluster")
	flag.Parse()
	if *isLive {
		config, err := clientcmd.BuildConfigFromFlags("", *kubeconfig)
		if err == nil {
			cluster.Kube, err = dynamic.NewForConfig(config)
		}
		if err != nil {
			slog.Error("no access to the cluster", "error", err)
			os.Exit(1)
		}
		cluster.Brokers = strings.Split(*brokers, ",")
	}
	if err := run(*incidents, *grpcAddr, *mcpAddr, cluster); err != nil {
		slog.Error("toolserver stopped", "error", err)
		os.Exit(1)
	}
}

func run(incidents, grpcAddr, mcpAddr string, cluster live.Cluster) (err error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store := evidence.NewStore(incidents)
	defer func() { err = errors.Join(err, store.Close()) }()
	if err := os.MkdirAll(incidents, 0o755); err != nil {
		return err
	}
	names, err := store.Incidents()
	if err != nil {
		return err
	}
	lis, err := net.Listen("tcp", grpcAddr)
	if err != nil {
		return err
	}
	rpc := grpc.NewServer()
	pb.RegisterEvidenceServiceServer(rpc, server.GRPC{Store: store})
	if cluster.Kube != nil {
		pb.RegisterLiveServiceServer(rpc, server.Live{Cluster: cluster, Store: store, Root: incidents})
	}
	web := &http.Server{Addr: mcpAddr, Handler: server.MCP(store), ReadHeaderTimeout: 5 * time.Second}

	failed := make(chan error, 2)
	go func() { failed <- rpc.Serve(lis) }()
	go func() { failed <- web.ListenAndServe() }()
	slog.Info("serving evidence", "incidents", len(names), "grpc", grpcAddr, "mcp", mcpAddr)

	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	rpc.GracefulStop()
	late, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return errors.Join(err, web.Shutdown(late))
}
