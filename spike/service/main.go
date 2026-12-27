// Throwaway: the host service for the day-one tests T2, T3 and T4.
//
//	GET /who?tag=...  what virtax's WhoIs says about the caller's address
//	GET /r2           lists at most one key, to show that the bucket answers
//	anything else     Akuda's own gateway, with WhoIs asked for real
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/linoxbt/akuda/internal/gateway"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

// raw passes protobuf messages through as bytes, so no code is generated.
type raw struct{}

func (raw) Marshal(v any) ([]byte, error)   { return *v.(*[]byte), nil }
func (raw) Unmarshal(b []byte, v any) error { *v.(*[]byte) = append([]byte(nil), b...); return nil }
func (raw) Name() string                    { return "proto" }

type worker struct{ conn *grpc.ClientConn }

type placed struct{ ID, Name string }

func (w worker) ask(ctx context.Context, a netip.Addr) (placed, error) {
	in := protowire.AppendString(protowire.AppendTag(nil, 1, protowire.BytesType), a.String())
	var out []byte
	if err := w.conn.Invoke(ctx, "/virtax.cluster.Hosted/WhoIs", &in, &out, grpc.ForceCodec(raw{})); err != nil {
		return placed{}, err
	}
	var p placed
	for len(out) > 0 {
		num, typ, n := protowire.ConsumeTag(out)
		if n < 0 {
			return p, protowire.ParseError(n)
		}
		out = out[n:]
		if typ == protowire.BytesType {
			v, n := protowire.ConsumeBytes(out)
			if n < 0 {
				return p, protowire.ParseError(n)
			}
			switch num {
			case 1:
				p.ID = string(v)
			case 10:
				p.Name = string(v)
			}
			out = out[n:]
			continue
		}
		if n = protowire.ConsumeFieldValue(num, typ, out); n < 0 {
			return p, protowire.ParseError(n)
		}
		out = out[n:]
	}
	if p.ID == "" {
		return p, errors.New("WhoIs answered without an id")
	}
	return p, nil
}

// WhoIs is vx.Callers. Every error is a lookup error here, which refuses.
func (w worker) WhoIs(ctx context.Context, a netip.Addr) (string, error) {
	p, err := w.ask(ctx, a)
	return p.ID, err
}

var _ vx.Callers = worker{}

func main() {
	listen := flag.String("listen", "", "")
	config := flag.String("config", "", "")
	sock := flag.String("worker", "", "")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	die := func(err error) { log.Error("stopped", "error", err.Error()); os.Exit(1) }

	conn, err := grpc.NewClient("unix:"+*sock, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		die(err)
	}
	w := worker{conn}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /who", func(rw http.ResponseWriter, r *http.Request) {
		from := netip.MustParseAddrPort(r.RemoteAddr).Addr().Unmap()
		p, err := w.ask(r.Context(), from)
		answer := map[string]string{"address": from.String(), "id": p.ID, "name": p.Name}
		if err != nil {
			answer["error"] = fmt.Sprintf("%s: %s", status.Code(err), err)
		}
		log.Info("who", "tag", r.URL.Query().Get("tag"), "answer", answer)
		_ = json.NewEncoder(rw).Encode(answer)
	})

	bucket, err := store.NewBucket(os.Getenv("R2_ENDPOINT"), os.Getenv("R2_BUCKET"), os.Getenv("R2_KEY_ID"), os.Getenv("R2_SECRET"))
	if err != nil {
		log.Warn("no bucket yet, so only /who answers", "reason", err.Error())
	} else {
		mux.HandleFunc("GET /r2", func(rw http.ResponseWriter, r *http.Request) {
			start := time.Now()
			resp, err := bucket.Do(r.Context(), store.Request{Method: "GET", Query: url.Values{"list-type": {"2"}, "max-keys": {"1"}}})
			if err != nil {
				http.Error(rw, err.Error(), http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
			fmt.Fprintf(rw, "bucket answered %d %s in %d ms\n", resp.StatusCode, store.ErrorCode(body), time.Since(start).Milliseconds())
		})
		metrics := gateway.NewMetrics()
		mux.Handle("/", gateway.New(w, bucket, log, metrics))
		go func() { die(http.ListenAndServe("127.0.0.1:9001", metrics)) }()
	}
	log.Info("started", "listen", *listen, "config", *config, "worker", *sock, "uid", os.Getuid())
	die(http.ListenAndServe(net.JoinHostPort(*listen, "9000"), mux))
}
