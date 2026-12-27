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
