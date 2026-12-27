//go:build dev

package main

import (
	"encoding/json"
	"os"

	"github.com/linoxbt/akuda/internal/vx"
)

// In a dev build, AKUDA_DEV_DOCKER names a JSON file that describes a
// vx.DockerMachines to use in place of virtax. It is off if the variable is not
// set.
func init() {
	real := machines
	machines = func() (vx.Machines, error) {
		file := os.Getenv("AKUDA_DEV_DOCKER")
		if file == "" {
			return real()
		}
		var d vx.DockerMachines
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		err = json.Unmarshal(raw, &d)
		return d, err
	}
}
