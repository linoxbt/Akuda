package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/linoxbt/akuda/internal/gateway"
	"github.com/linoxbt/akuda/internal/identity"
)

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

// waitForIdentity asks the gateway until this machine has a record, and then
// writes the identity file. A machine starts before its records exist, because
// they hold its ID. The record of a fork or a drill names no lineage of its own.
func waitForIdentity(gatewayURL string) error {
	last := ""
	for {
		id, err := identity.Ask(context.Background(), gatewayURL)
		status := ""
		switch {
		case err != nil:
			status = err.Error()
		case id.Own != nil:
			logf("machine %s owns lineage %s", id.Machine, *id.Own)
			return identity.Write(id)
		case id.Registered:
			logf("machine %s owns no lineage, so it archives nothing", id.Machine)
			return identity.Write(id)
		default:
			status = "machine " + id.Machine + " owns no lineage yet"
		}
		if status != last {
			logf("waiting: %s", status)
			last = status
		}
		time.Sleep(time.Second)
	}
}

// checkArchiveEmpty fails if the machine's lineage holds anything. A new
// database belongs in an empty archive. If the archive is in use and the data
// directory is empty, the data disk is missing, and an empty database must not
// come up in its place.
func checkArchiveEmpty(gatewayURL, bucket, lineage string) error {
	query := url.Values{"list-type": {"2"}, "max-keys": {"1"}, "prefix": {"akuda/v1/lineages/" + lineage + "/walg/"}}
	body, err := identity.Get(context.Background(), gatewayURL+"/"+bucket+"?"+query.Encode())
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
