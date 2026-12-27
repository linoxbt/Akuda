package vx

import (
	"context"
	"errors"
	"fmt"
	"net/netip"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
)

// whoIs takes a WhoIsRequest, whose field 1 is the address, and answers a
// Placed, whose field 1 is the machine's ID. See virtax/cluster/hosted.proto and
// cluster.proto in the npm package virtax.
const whoIs = "/virtax.cluster.Hosted/WhoIs"

type workerCallers struct{ conn *grpc.ClientConn }

// NewWorkerCallers asks the virtax worker, on the socket it names to each host
// service with --worker=. Only the service's own user can reach that socket.
func NewWorkerCallers(socket string) (Callers, error) {
	if socket == "" {
		return nil, errors.New("--worker is missing: only a virtax worker can say who calls")
	}
	conn, err := grpc.NewClient("unix:"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return workerCallers{conn}, nil
}

func (w workerCallers) WhoIs(ctx context.Context, address netip.Addr) (string, error) {
	in := protowire.AppendString(protowire.AppendTag(nil, 1, protowire.BytesType), address.String())
	var out []byte
	err := w.conn.Invoke(ctx, whoIs, &in, &out, grpc.ForceCodec(rawCodec{}))
	if status.Code(err) == codes.NotFound {
		return "", ErrNoSuchCaller
	}
	if err != nil {
		return "", fmt.Errorf("asking virtax who calls: %w", err)
	}
	return placedID(out)
}

// placedID reads the machine's ID out of a Placed message.
func placedID(message []byte) (string, error) {
	id := ""
	for len(message) > 0 {
		field, kind, n := protowire.ConsumeTag(message)
		if n < 0 {
			return "", fmt.Errorf("virtax's answer is not valid: %w", protowire.ParseError(n))
		}
		message = message[n:]
		if n = protowire.ConsumeFieldValue(field, kind, message); n < 0 {
			return "", fmt.Errorf("virtax's answer is not valid: %w", protowire.ParseError(n))
		}
		if field == 1 && kind == protowire.BytesType {
			value, _ := protowire.ConsumeBytes(message)
			id = string(value)
		}
		message = message[n:]
	}
	if id == "" {
		return "", errors.New("virtax's answer names no machine")
	}
	return id, nil
}

// rawCodec passes messages as bytes. One field each way needs no generated code.
type rawCodec struct{}

func (rawCodec) Name() string { return "proto" }

func (rawCodec) Marshal(v any) ([]byte, error) { return *v.(*[]byte), nil }

func (rawCodec) Unmarshal(data []byte, v any) error {
	*v.(*[]byte) = append([]byte(nil), data...) // grpc reuses data
	return nil
}
