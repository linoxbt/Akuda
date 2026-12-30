package vx

import (
	"context"
	"errors"
	"strings"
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

// Callers says in words who gets through the port.
func (p Port) Callers() string {
	if len(p.From) == 0 {
		return "everyone that the server's firewall lets in"
	}
	return strings.Join(p.From, ", ")
}

// Room is what the server's worker has, in bytes.
type Room struct {
	Pool     int64 `json:"pool"`
	PoolFree int64 `json:"pool_free"`
	// MemoryFree is what no machine that runs was promised.
	MemoryFree int64 `json:"memory_free"`
}

// ToBeHibernated is the phase of a machine that still runs and goes to sleep.
const ToBeHibernated = "to be hibernated"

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
	// Alive says whether the machine is on this cluster and has not ended. One that is
	// paused or starting is alive: it can go on at any moment.
	Alive(ctx context.Context, id string) (bool, error)
	// Phase is what the machine does now, such as running or hibernated, or "" if it is not
	// on this cluster. One that still runs and goes to sleep is ToBeHibernated.
	Phase(ctx context.Context, id string) (string, error)
	// Hibernate puts a running machine's memory away, and returns when that is done.
	Hibernate(ctx context.Context, id string) error
	// Wake goes on with a machine that was hibernated.
	Wake(ctx context.Context, id string) error
	// Kill ends a running machine without telling it.
	Kill(ctx context.Context, id string) error
	// Room is what this server has left.
	Room(ctx context.Context) (Room, error)
	// ReleasePort gives a database's port back. It is not an error if there is none.
	ReleasePort(ctx context.Context, db string) error
	// Shutdown asks the machine to shut down, waits until it has ended, and returns
	// the last lines of its log. Its disks stay.
	Shutdown(ctx context.Context, id string) (log string, err error)
	// Start starts a machine that has ended.
	Start(ctx context.Context, id string) error
	// Logs returns the last lines that the machine's own command wrote, also once
	// it has ended. It only knows machines that this value created.
	Logs(ctx context.Context, id string, lines int) (string, error)
	// Remove removes the machine that was made for a lineage, a fork or a drill, and
	// all that was made with it, by their mark. It is not an error if there is nothing.
	Remove(ctx context.Context, lineage string) error
	// ReservePort returns the database's public port as it is, and allocates one that
	// leads nowhere yet if there is none.
	ReservePort(ctx context.Context, db, name string, from []string) (Port, error)
	// OpenPort sends a database's public port to a machine, and allocates one if the
	// database has none. The port lets in callers from these address blocks, or from
	// everywhere if there are none, also if it existed before. A port that exists
	// gets its callers before it leads to the machine.
	OpenPort(ctx context.Context, db, name, machine string, from []string) (Port, error)
	// FindPort returns the database's port. Its ID is empty if there is none.
	FindPort(ctx context.Context, db string) (Port, error)
	// Close ends what still runs here on behalf of the machines. It leaves the
	// machines alone.
	Close()
}
