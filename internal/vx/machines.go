package vx

import (
	"context"
	"errors"
)

// ErrNoGuestServices means that this kind of machine cannot have any.
var ErrNoGuestServices = errors.New("these machines have no guest services")

// MachineSpec describes a database machine to create.
type MachineSpec struct {
	Name     string
	Lineage  string // marks all that is made for the machine, see Remove. A drill has an ID of its own here
	CPUs     int
	Memory   string
	DataDisk string            // size of a new, empty data disk
	Env      map[string]string // visible to anyone who can see the machine
	Secrets  map[string]string // variables that must only go into a secret store
	Services map[string]any    // guest services and their configs
}

// ForkSpec describes a copy of a running machine.
type ForkSpec struct {
	Name string
	Mark string            // the fork's ID, which marks all that is made for it
	Of   string            // the machine to copy
	Env  map[string]string // replaces the variables and secrets that it would share with that machine
}

// Port is a public port of the cluster.
type Port struct {
	ID      string   `json:"id"`
	Address string   `json:"address"`
	Port    int      `json:"port"`
	From    []string `json:"from"` // who may call, empty for everyone
	To      *struct {
		Machine string `json:"machine"`
	} `json:"to"`
}

// Machines creates database machines and works in them.
type Machines interface {
	// Create starts a machine from the Postgres image on a private network, with
	// no public port, and returns its ID.
	Create(ctx context.Context, spec MachineSpec) (id string, err error)
	// Fork copies a running machine, with its memory and its disks, onto a private
	// network of its own, and returns the copy's ID.
	Fork(ctx context.Context, spec ForkSpec) (id string, err error)
	// Call asks a guest service of a machine. Both messages are JSON.
	Call(ctx context.Context, id, service, method string, request, answer any) error
	// Exec runs a command and returns what it wrote and its exit code. An error
	// means that the command may not have run.
	Exec(ctx context.Context, id, user string, command ...string) (output string, code int, err error)
	// Running says whether the machine's own command still runs. It does not if the
	// machine is gone.
	Running(ctx context.Context, id string) (bool, error)
	// Logs returns the last lines that the machine's own command wrote, also once
	// it has ended. It only knows machines that this value created.
	Logs(ctx context.Context, id string, lines int) (string, error)
	// Remove removes the machine that was made for a lineage, a fork or a drill, and
	// all that was made with it, by their mark. It is not an error if there is nothing.
	Remove(ctx context.Context, lineage string) error
	// OpenPort sends a database's public port to a machine. It allocates one that
	// lets in callers from these address blocks, or from everywhere if there are
	// none, unless the database has a port already: that one stays as it is.
	OpenPort(ctx context.Context, db, name, machine string, from []string) (Port, error)
	// FindPort returns the database's port. Its ID is empty if there is none.
	FindPort(ctx context.Context, db string) (Port, error)
	// Close ends what still runs here on behalf of the machines. It leaves the
	// machines alone.
	Close()
}
