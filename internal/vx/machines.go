package vx

import "context"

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
	// Logs returns the last lines that the machine's own command wrote, also once
	// it has ended. It only knows machines that this value created.
	Logs(ctx context.Context, id string, lines int) (string, error)
	// Close ends what still runs here on behalf of the machines. It leaves the
	// machines alone.
	Close()
}
