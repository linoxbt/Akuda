//go:build dev

package vx

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
)

// FakeCallers stands in for virtax on a laptop. It reads a JSON object of
// address to machine ID from a file, afresh for every call, so a test can add
// containers. It is compiled only with the build tag dev: a release binary does
// not contain it.
type FakeCallers struct{ File string }

func (f FakeCallers) WhoIs(_ context.Context, address netip.Addr) (string, error) {
	raw, err := os.ReadFile(f.File)
	if err != nil {
		return "", err
	}
	var machines map[netip.Addr]string
	if err := json.Unmarshal(raw, &machines); err != nil {
		return "", fmt.Errorf("%s: %w", f.File, err)
	}
	if id := machines[address]; id != "" {
		return id, nil
	}
	return "", ErrNoSuchCaller
}
