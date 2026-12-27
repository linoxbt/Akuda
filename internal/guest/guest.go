// Package guest says how the CLI and Akuda's guest service talk. virtax passes
// the bytes of a call through, so requests and answers are JSON.
package guest

import "time"

// Service is the guest service's name in cluster.toml.
const Service = "akuda-guest"

// The operations of the guest service.
const (
	StatusMethod     = "/akuda.v1.Guest/Status"     // answers Status
	BackupNowMethod  = "/akuda.v1.Guest/BackupNow"  // takes BackupRequest, answers Backup
	CheckpointMethod = "/akuda.v1.Guest/Checkpoint" // answers {}
)

// For names the service and its config for a new machine.
func For(gateway, bucket string) map[string]any {
	return map[string]any{Service: Config{Gateway: gateway, Bucket: bucket}}
}

// Config is the service's config. Everyone who can see the machine can see it.
type Config struct {
	Gateway     string `json:"gateway"`
	Bucket      string `json:"bucket"`
	BackupEvery string `json:"backup_every,omitempty"` // 6h unless given
}

// BackupRequest asks for a base backup. The answer comes at once, and Status says
// when it is done. A backup that already runs is the answer too.
type BackupRequest struct {
	IfNone bool `json:"if_none"` // only if the lineage has none
}

// Backup is one run of a base backup.
type Backup struct {
	ID       int        `json:"id"` // 0 if none has run since the service started
	Running  bool       `json:"running"`
	Started  *time.Time `json:"started"`
	Finished *time.Time `json:"finished"`
	Error    string     `json:"error,omitempty"`
}

// Hook is what the service did at a moment that virtax told it of.
type Hook struct {
	Moment string    `json:"moment"`
	At     time.Time `json:"at"`
	Millis int64     `json:"ms"`
	Result string    `json:"result"`
}

// Status is the state of the database as its machine sees it.
type Status struct {
	Machine        string     `json:"machine"` // who the gateway says it is
	Role           string     `json:"role"`    // owner or none
	Lineage        string     `json:"lineage,omitempty"`
	ArchiveCommand string     `json:"archive_command"`
	LastWAL        string     `json:"last_archived_wal,omitempty"`
	LastWALTime    *time.Time `json:"last_archived_time"`
	LastBackup     *time.Time `json:"last_backup"` // when the lineage's newest one finished
	Backup         Backup     `json:"backup"`
	DiskFree       uint64     `json:"disk_free_bytes"`
	DiskSize       uint64     `json:"disk_size_bytes"`
	Hooks          []Hook     `json:"hooks"` // the last few
	Problems       []string   `json:"problems,omitempty"`
}
