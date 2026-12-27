package vx

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
)

func field(n protowire.Number, value string) []byte {
	return protowire.AppendString(protowire.AppendTag(nil, n, protowire.BytesType), value)
}

// worker answers on a socket as a virtax worker does.
func worker(t *testing.T, answer func(request []byte) ([]byte, error)) Callers {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "worker.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer(grpc.ForceServerCodec(rawCodec{}), grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		if m, _ := grpc.MethodFromServerStream(stream); m != whoIs {
			return status.Error(codes.Unimplemented, m)
		}
		var in []byte
		if err := stream.RecvMsg(&in); err != nil {
			return err
		}
		out, err := answer(in)
		if err != nil {
			return err
		}
		return stream.SendMsg(&out)
	}))
	go s.Serve(l)
	t.Cleanup(s.Stop)
	c, err := NewWorkerCallers(socket)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestWhoIs(t *testing.T) {
	address := netip.MustParseAddr("10.64.0.2")
	other := append(field(10, "shop"), protowire.AppendVarint(protowire.AppendTag(nil, 8, protowire.VarintType), 3)...)
	for name, c := range map[string]struct {
		answer     []byte
		err        error
		want       string
		noSuch, ok bool
	}{
		"machine":            {answer: append(append([]byte{}, other...), field(1, "mch_1")...), want: "mch_1", ok: true},
		"no such caller":     {err: status.Error(codes.NotFound, "no machine on this worker has this address"), noSuch: true},
		"worker is away":     {err: status.Error(codes.Unavailable, "restarting")},
		"answer without id":  {answer: other},
		"empty answer":       {answer: nil},
		"broken answer":      {answer: []byte{0x0a, 0x20, 'm'}},
		"id, then broken":    {answer: append(field(1, "mch_1"), 0xff)},
		"id of another kind": {answer: protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 7)},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []byte
			w := worker(t, func(in []byte) ([]byte, error) { asked = in; return c.answer, c.err })
			id, err := w.WhoIs(t.Context(), address)
			if id != c.want || (err == nil) != c.ok || errors.Is(err, ErrNoSuchCaller) != c.noSuch {
				t.Errorf("got %q, %v", id, err)
			}
			if string(asked) != string(field(1, "10.64.0.2")) {
				t.Errorf("asked %q", asked)
			}
		})
	}
}

// A gateway that cannot reach the worker must refuse, and not say "no role".
func TestWhoIsWithoutWorker(t *testing.T) {
	if _, err := NewWorkerCallers(""); err == nil {
		t.Error("no socket was accepted")
	}
	c, err := NewWorkerCallers(filepath.Join(t.TempDir(), "none.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := c.WhoIs(ctx, netip.MustParseAddr("10.64.0.2")); err == nil || errors.Is(err, ErrNoSuchCaller) {
		t.Errorf("got %v", err)
	}
}
