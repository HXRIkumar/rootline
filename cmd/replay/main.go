// Command replay sends one recorded incident through Kafka and the correlator several times, and
// checks that the result is identical every time.
//
//	replay -saved data/itbench/Scenario-23      a benchmark incident
//	replay -record incident.signals             saves the live signals topic to a file
//	replay -file incident.signals               replays such a file
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"google.golang.org/protobuf/encoding/protodelim"
	"google.golang.org/protobuf/proto"

	pb "github.com/HXRIkumar/rootline/gen/rootline/v1"
	"github.com/HXRIkumar/rootline/internal/bus"
	"github.com/HXRIkumar/rootline/internal/evidence"
)

func main() {
	brokers := flag.String("brokers", "localhost:9092", "Kafka brokers, separated by commas")
	saved := flag.String("saved", "", "folder of a saved incident to replay")
	file := flag.String("file", "", "recording to replay")
	record := flag.String("record", "", "write the live signals topic to this file and stop")
	times := flag.Int("times", 2, "how many times to replay")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := run(ctx, strings.Split(*brokers, ","), *saved, *file, *record, *times); err != nil {
		fmt.Fprintln(os.Stderr, "replay:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, brokers []string, saved, file, record string, times int) error {
	if record != "" {
		signals, err := bus.ReadAll[pb.Signal](ctx, brokers, bus.Signals)
		if err != nil {
			return err
		}
		fmt.Printf("recorded %d signals to %s\n", len(signals), record)
		return write(record, signals)
	}
	var signals []*pb.Signal
	var err error
	switch {
	case saved != "":
		store := evidence.NewStore(filepath.Dir(saved))
		signals, err = store.Signals(ctx, filepath.Base(saved))
		err = errors.Join(err, store.Close())
	case file != "":
		signals, err = read(file)
	default:
		return errors.New("choose -saved, -file or -record")
	}
	if err != nil {
		return err
	}
	if len(signals) == 0 {
		return errors.New("the recording has no signals")
	}
	first := ""
	for i := range times {
		sum, line, err := once(ctx, brokers, fmt.Sprintf("replay.%d.%d", time.Now().UnixNano(), i), signals)
		if err != nil {
			return err
		}
		fmt.Printf("replay %d: %s sha256 %s\n", i+1, line, sum[:16])
		if first == "" {
			first = sum
		} else if sum != first {
			return errors.New("the replays differ")
		}
	}
	fmt.Println("identical")
	return nil
}

// once replays through its own pair of topics, and removes them afterwards.
func once(ctx context.Context, brokers []string, prefix string, signals []*pb.Signal) (sum, line string, err error) {
	client, err := bus.Connect(brokers)
	if err != nil {
		return "", "", err
	}
	defer client.Close()
	from, to := prefix+".signals", prefix+".incidents"
	if err := bus.EnsureTopics(ctx, client, from, to); err != nil {
		return "", "", err
	}
	defer func() {
		_, e := kadm.NewClient(client).DeleteTopics(context.WithoutCancel(ctx), from, to)
		err = errors.Join(err, e)
	}()
	if err := bus.Send(ctx, client, from, (*pb.Signal).GetNamespace, signals...); err != nil {
		return "", "", err
	}
	started := time.Now()
	if err := bus.Correlate(ctx, brokers, from, to, len(signals)); err != nil {
		return "", "", err
	}
	took := time.Since(started)
	updates, err := bus.ReadAll[pb.Incident](ctx, brokers, to)
	if err != nil {
		return "", "", err
	}
	digest := sha256.New()
	ids := map[string]bool{}
	for _, in := range updates {
		body, err := proto.MarshalOptions{Deterministic: true}.Marshal(in)
		if err != nil {
			return "", "", err
		}
		digest.Write(body)
		ids[in.GetId()] = true
	}
	return hex.EncodeToString(digest.Sum(nil)), fmt.Sprintf("%d signals became %d incidents in %d updates, %.0f signals/s,",
		len(signals), len(ids), len(updates), float64(len(signals))/took.Seconds()), nil
}

func write(path string, signals []*pb.Signal) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	for _, s := range signals {
		if _, err := (protodelim.MarshalOptions{MarshalOptions: proto.MarshalOptions{Deterministic: true}}).MarshalTo(f, s); err != nil {
			return err
		}
	}
	return nil
}

func read(path string) ([]*pb.Signal, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []*pb.Signal
	for r := bufio.NewReader(f); ; {
		s := &pb.Signal{}
		if err := protodelim.UnmarshalFrom(r, s); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
}
