package vx

import (
	"context"
	"errors"
)

// MachineSpec describes a database machine to create.
type MachineSpec struct {
	Name     string
	CPUs     int
	Memory   string
	DataDisk string            // size of a new, empty data disk
	Env      map[string]string // visible to anyone who can see the machine
	Secrets  map[string]string // variables that must only go into a secret store
}

// Machines creates database machines and works in them.
type Machines interface {
	// Create starts a machine from the Postgres image on a private network, with
	// no public port, and returns its ID.
	Create(ctx context.Context, spec MachineSpec) (id string, err error)
	// Exec runs a command and returns what it wrote and its exit code. An error
	// means that the command may not have run.
	Exec(ctx context.Context, id, user string, command ...string) (output string, code int, err error)
	// Running says whether the machine's own command still runs.
	Running(ctx context.Context, id string) (bool, error)
	// Logs returns the last lines that the machine's own command wrote.
	Logs(ctx context.Context, id string, lines int) (string, error)
}

// NewMachines works with the virtax cluster that vx is signed in to.
//
// TODO(server): build it on vx disk from-image, disk create, secret store
// create, and machine create, exec, get and logs, all with --json. They are
// documented but not tried yet. Open questions: the JSON of each answer, how to
// tell vx's own exit codes 2 to 7 from those of the command that exec runs, and
// whether logs can still be read once a machine has stopped.
func NewMachines() (Machines, error) {
	return nil, errors.New("creating virtax machines is not implemented yet")
}
