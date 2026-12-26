package main

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/linoxbt/akuda/internal/gateway"
)

// identityFile says who this machine was when it started. A fork wakes with its
// parent's file, so it only picks the folder: the gateway decides who may write.
const identityFile = "/run/akuda/identity.json"

var client = &http.Client{Timeout: 30 * time.Second}

func readIdentity() (gateway.Identity, error) {
	var id gateway.Identity
	raw, err := os.ReadFile(identityFile)
	if err != nil {
		return id, err
	}
	return id, json.Unmarshal(raw, &id)
}

// pushLineage is the lineage this machine writes to.
func pushLineage(id gateway.Identity) (string, error) {
	if id.Own == nil {
		return "", errors.New("this machine owns no lineage")
	}
	return *id.Own, nil
}

// fetchLineage is the lineage this machine restores from. It is never its own:
// a restored database gets a new, empty one.
func fetchLineage(id gateway.Identity) (string, error) {
	if len(id.Read) != 1 {
		return "", fmt.Errorf("this machine may read %d lineages, and a restore needs exactly one", len(id.Read))
	}
	return id.Read[0], nil
}

// waitForIdentity asks the gateway until this machine owns a lineage, and then
// writes the identity file. A machine starts before its records exist, because
// they hold its ID.
func waitForIdentity(gatewayURL string) error {
	last := ""
	for {
		id, err := whoAmI(gatewayURL)
		status := ""
		switch {
		case err != nil:
			status = err.Error()
		case id.Own == nil:
			status = "machine " + id.Machine + " owns no lineage yet"
		default:
			logf("machine %s owns lineage %s", id.Machine, *id.Own)
			return writeIdentity(id)
		}
		if status != last {
			logf("waiting: %s", status)
			last = status
		}
		time.Sleep(time.Second)
	}
}

func whoAmI(gatewayURL string) (gateway.Identity, error) {
	var id gateway.Identity
	body, err := get(gatewayURL + "/whoami")
	if err != nil {
		return id, err
	}
	if err := json.Unmarshal(body, &id); err != nil || id.Machine == "" {
		return id, errors.New("the gateway's answer to /whoami is not an identity")
	}
	return id, nil
}

func writeIdentity(id gateway.Identity) error {
	raw, err := json.Marshal(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(identityFile), 0o755); err != nil {
		return err
	}
	tmp := identityFile + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, identityFile)
}

// checkArchiveEmpty fails if the machine's lineage holds anything. A new
// database belongs in an empty archive. If the archive is in use and the data
// directory is empty, the data disk is missing, and an empty database must not
// come up in its place.
func checkArchiveEmpty(gatewayURL, bucket, lineage string) error {
	query := url.Values{"list-type": {"2"}, "max-keys": {"1"}, "prefix": {"akuda/v1/lineages/" + lineage + "/walg/"}}
	body, err := get(gatewayURL + "/" + bucket + "?" + query.Encode())
	if err != nil {
		return err
	}
	var list struct {
		XMLName  xml.Name `xml:"ListBucketResult"`
		Contents []struct{ Key string }
	}
	if err := xml.Unmarshal(body, &list); err != nil {
		return fmt.Errorf("cannot read the archive's listing: %w", err)
	}
	if len(list.Contents) > 0 {
		return fmt.Errorf("the data directory is empty, but the archive of %s is in use. Is the data disk attached?", lineage)
	}
	return nil
}

func get(url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the gateway answered %s", resp.Status)
	}
	return body, nil
}
