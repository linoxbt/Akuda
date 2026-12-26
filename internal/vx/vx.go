// Package vx holds every call to virtax, behind small interfaces.
package vx

import (
	"context"
	"errors"
	"net/netip"
)

// ErrNoSuchCaller means that virtax answered, and no machine on this worker has
// the address. Any other error means that there was no usable answer.
var ErrNoSuchCaller = errors.New("no machine on this worker has this address")

// Callers tells which machine an address belongs to right now. Addresses are
// reused, so an answer must not be kept.
type Callers interface {
	WhoIs(ctx context.Context, address netip.Addr) (machineID string, err error)
}

// NewWorkerCallers asks the virtax worker, on the socket it names to each host
// service with --worker=.
//
// TODO(server): call virtax.cluster.Hosted/WhoIs, which takes an address and
// answers a Placed whose id is the machine. Not written yet, because these are
// unproven: how NoSuchCaller arrives over gRPC, that a fork gets another id
// (T2), and that two machines on separate networks never share an address.
func NewWorkerCallers(socket string) (Callers, error) {
	return nil, errors.New("asking the virtax worker who calls is not implemented yet")
}
