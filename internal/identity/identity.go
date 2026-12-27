// Package identity is how a database machine learns from the gateway who it is.
package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/linoxbt/akuda/internal/gateway"
)

// File says who this machine was when it started. A fork wakes with its parent's
// file, so it only picks the folder: the gateway decides who may write.
const File = "/run/akuda/identity.json"

var client = &http.Client{Timeout: 30 * time.Second}

// Read returns what File says.
func Read() (gateway.Identity, error) { return read(File) }

func read(file string) (gateway.Identity, error) {
	var id gateway.Identity
	raw, err := os.ReadFile(file)
	if err != nil {
		return id, err
	}
	if err := json.Unmarshal(raw, &id); err != nil {
		return id, fmt.Errorf("%s: %w", file, err)
	}
	return id, nil
}

// Write replaces File.
func Write(id gateway.Identity) error { return write(File, id) }

func write(file string, id gateway.Identity) error {
	raw, err := json.Marshal(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// Ask asks the gateway who this machine is now. An error never means that the
// machine owns nothing.
func Ask(ctx context.Context, gatewayURL string) (gateway.Identity, error) {
	var id gateway.Identity
	body, err := Get(ctx, gatewayURL+"/whoami")
	if err != nil {
		return id, err
	}
	if err := json.Unmarshal(body, &id); err != nil || id.Machine == "" {
		return id, errors.New("the gateway's answer to /whoami is not an identity")
	}
	return id, nil
}

// Get reads something small from the gateway.
func Get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the gateway answered %s", resp.Status)
	}
	return body, nil
}
