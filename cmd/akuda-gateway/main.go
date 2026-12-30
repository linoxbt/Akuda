// Command akuda-gateway is the virtax host service between database machines
// and the bucket.
//
// A virtax worker starts it with --listen, --config and --worker. The bucket
// keys come from the environment variables R2_KEY_ID and R2_SECRET, and those of the
// second bucket from R2_COPY_KEY_ID and R2_COPY_SECRET.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/linoxbt/akuda/internal/gateway"
	"github.com/linoxbt/akuda/internal/mirror"
	"github.com/linoxbt/akuda/internal/policy"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

type config struct {
	Port        int    `json:"port"`
	Bucket      string `json:"bucket"`
	Endpoint    string `json:"endpoint"`
	MetricsPort int    `json:"metrics_port"` // on 127.0.0.1, 9001 unless given

	// The second bucket, if there is one.
	CopyBucket   string `json:"copy_bucket"`
	CopyEndpoint string `json:"copy_endpoint"` // Endpoint unless given
}

// devCallers is set only in a build with the tag dev. It returns nil when the
// developer did not ask for the fake.
var devCallers func() vx.Callers

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("gateway stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	listen := flag.String("listen", "", "`address` to listen on")
	configFile := flag.String("config", "", "JSON config `file`")
	worker := flag.String("worker", "", "virtax worker `socket`")
	flag.Parse()

	address, err := netip.ParseAddr(*listen)
	if err != nil {
		return fmt.Errorf("--listen must be an address without a port: %w", err)
	}
	raw, err := os.ReadFile(*configFile)
	if err != nil {
		return fmt.Errorf("--config: %w", err)
	}
	c := config{MetricsPort: 9001}
	if err := json.Unmarshal(raw, &c); err != nil {
		return fmt.Errorf("%s: %w", *configFile, err)
	}
	if c.Port < 1 || c.Port > 65535 || c.MetricsPort < 1 || c.MetricsPort > 65535 {
		return errors.New("config: port or metrics_port is missing or not valid")
	}
	if policy.ReservedBucket(c.Bucket) {
		return fmt.Errorf("config: a bucket cannot be called %s, which is a path of the gateway", c.Bucket)
	}
	bucket, err := store.NewBucket(c.Endpoint, c.Bucket, os.Getenv("R2_KEY_ID"), os.Getenv("R2_SECRET"))
	if err != nil {
		return err
	}

	var callers vx.Callers
	if devCallers != nil {
		if callers = devCallers(); callers != nil {
			log.Warn("DEV MODE: callers are identified by a file and not by virtax")
		}
	}
	if callers == nil {
		if callers, err = vx.NewWorkerCallers(*worker); err != nil {
			return err
		}
	}

	metrics := gateway.NewMetrics()
	handler := gateway.New(callers, bucket, log, metrics)
	copying := make(chan struct{})
	copyCtx, stopCopying := context.WithCancel(context.Background())
	defer stopCopying()
	if c.CopyBucket == "" {
		close(copying)
	} else {
		if c.CopyEndpoint == "" {
			c.CopyEndpoint = c.Endpoint
		}
		if c.CopyBucket == c.Bucket && c.CopyEndpoint == c.Endpoint {
			return errors.New("config: copy_bucket is the first bucket itself")
		}
		second, err := store.NewBucket(c.CopyEndpoint, c.CopyBucket, os.Getenv("R2_COPY_KEY_ID"), os.Getenv("R2_COPY_SECRET"))
		if err != nil {
			return fmt.Errorf("the second bucket: %w", err)
		}
		m := mirror.New(bucket, second, log)
		handler.WithCopies(m)
		metrics.Copies = m
		go func() { m.Run(copyCtx); close(copying) }()
	}
	servers := []*http.Server{
		{Addr: net.JoinHostPort(address.String(), strconv.Itoa(c.Port)), Handler: handler},
		{Addr: net.JoinHostPort("127.0.0.1", strconv.Itoa(c.MetricsPort)), Handler: metrics},
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	failed := make(chan error, len(servers))
	for _, s := range servers {
		s.ReadHeaderTimeout = 10 * time.Second
		s.IdleTimeout = 2 * time.Minute
		go func() { failed <- s.ListenAndServe() }()
	}
	log.Info("gateway started", "listen", servers[0].Addr, "metrics", servers[1].Addr, "bucket", c.Bucket, "copy_bucket", c.CopyBucket)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(ctx)
	}
	stopCopying()
	<-copying
	log.Info("gateway stopped")
	return nil
}
