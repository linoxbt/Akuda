// Command akuda-guest is the virtax guest service in each database machine. It
// takes base backups, makes a fork cheap to start, and stops a fork from
// archiving. The archive is safe without it: the gateway refuses every machine
// but the owner.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/linoxbt/akuda/internal/guest"
)

// virtax's side of a guest service, see virtax/init/guest.proto and init.proto in
// the npm package virtax.
const (
	configureMethod = "/virtax.init.Guest/Configure"
	hookMethod      = "/virtax.init.Guest/Hook"

	hookBeforeCapture       = 0
	hookAfterStartFromPoint = 1
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: akuda-guest SOCKET, which virtax's init gives it")
		os.Exit(2)
	}
	os.Remove(os.Args[1]) // of an earlier run
	listener, err := net.Listen("unix", os.Args[1])
	if err != nil {
		logf("%v", err)
		os.Exit(1)
	}
	s := newService()
	go s.loop(context.Background())
	server := grpc.NewServer(grpc.ForceServerCodec(rawCodec{}), grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		method, _ := grpc.MethodFromServerStream(stream)
		var in []byte
		if err := stream.RecvMsg(&in); err != nil {
			return err
		}
		out, err := s.answer(stream.Context(), method, in)
		if err != nil {
			return err
		}
		return stream.SendMsg(&out)
	}))
	logf("%v", server.Serve(listener))
	os.Exit(1)
}

// yes is the message whose field 1 is true: the answer to both of virtax's calls.
var yes = protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 1)

func (s *service) answer(ctx context.Context, method string, in []byte) ([]byte, error) {
	switch method {
	case configureMethod:
		config, _, err := fields(in)
		if err == nil {
			err = s.configure(config)
		}
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		return yes, nil

	case hookMethod:
		_, moment, err := fields(in)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		if err := s.hook(ctx, moment); err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
		return yes, nil

	case guest.StatusMethod:
		return reply(s.status(ctx), nil)

	case guest.CheckpointMethod:
		return reply(struct{}{}, s.checkpoint(ctx))

	case guest.BackupNowMethod:
		var request guest.BackupRequest
		if len(in) > 0 {
			if err := json.Unmarshal(in, &request); err != nil {
				return nil, status.Error(codes.InvalidArgument, err.Error())
			}
		}
		return reply(s.backupNow(ctx, request.IfNone))
	}
	return nil, status.Error(codes.Unimplemented, "no such operation: "+method)
}

func reply(value any, err error) ([]byte, error) {
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
	return json.Marshal(value)
}

// fields reads field 1 of a message: a string, as in ConfigureRequest, or a
// number, as in HookRequest. A number that is not there is 0.
func fields(message []byte) (text string, number uint64, err error) {
	for len(message) > 0 {
		field, kind, n := protowire.ConsumeTag(message)
		if n < 0 {
			return "", 0, protowire.ParseError(n)
		}
		message = message[n:]
		if n = protowire.ConsumeFieldValue(field, kind, message); n < 0 {
			return "", 0, protowire.ParseError(n)
		}
		if field == 1 && kind == protowire.BytesType {
			value, _ := protowire.ConsumeBytes(message)
			text = string(value)
		}
		if field == 1 && kind == protowire.VarintType {
			number, _ = protowire.ConsumeVarint(message)
		}
		message = message[n:]
	}
	return text, number, nil
}

// rawCodec passes messages as bytes.
type rawCodec struct{}

func (rawCodec) Name() string { return "proto" }

func (rawCodec) Marshal(v any) ([]byte, error) {
	raw, ok := v.(*[]byte)
	if !ok {
		return nil, errors.New("not bytes")
	}
	return *raw, nil
}

func (rawCodec) Unmarshal(data []byte, v any) error {
	*v.(*[]byte) = append([]byte(nil), data...) // grpc reuses data
	return nil
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, time.Now().UTC().Format(time.RFC3339)+" akuda-guest: "+format+"\n", args...)
}
