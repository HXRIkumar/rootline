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
	"syscall"
	"time"

	"google.golang.org/grpc"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/evidence"
	"github.com/HXRIkumar/rootline/internal/server"
)

func main() {
	incidents := flag.String("incidents", "data/itbench", "folder with one sub-folder of evidence per incident")
	grpcAddr := flag.String("grpc", "127.0.0.1:7070", "gRPC address")
	mcpAddr := flag.String("mcp", "127.0.0.1:7071", "MCP address; agents connect to /mcp/{incident}")
	flag.Parse()
	if err := run(*incidents, *grpcAddr, *mcpAddr); err != nil {
		slog.Error("toolserver stopped", "error", err)
		os.Exit(1)
	}
}

func run(incidents, grpcAddr, mcpAddr string) (err error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store := evidence.NewStore(incidents)
	defer func() { err = errors.Join(err, store.Close()) }()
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
