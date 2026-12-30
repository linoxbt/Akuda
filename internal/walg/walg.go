// Package walg runs WAL-G inside a database machine, against the gateway.
package walg

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/linoxbt/akuda/internal/policy"
)

// Config is what a database machine knows about its archive. It has no bucket
// keys: the gateway holds those.
type Config struct {
	Gateway string // http://address:port
	Bucket  string
	Key     string // encryption key of the database, 64 hex digits
}

var hexKey = regexp.MustCompile(`^[0-9A-Fa-f]{64}$`)

// FromEnv reads the config from AKUDA_GATEWAY, AKUDA_BUCKET and
// WALG_LIBSODIUM_KEY.
func FromEnv() (Config, error) {
	c := Config{
		Gateway: strings.TrimSuffix(os.Getenv("AKUDA_GATEWAY"), "/"),
		Bucket:  os.Getenv("AKUDA_BUCKET"),
		Key:     os.Getenv("WALG_LIBSODIUM_KEY"),
	}
	if c.Gateway == "" || c.Bucket == "" {
		return c, errors.New("AKUDA_GATEWAY or AKUDA_BUCKET is not set")
	}
	return c, nil
}

// ValidKey says whether key can be a database's encryption key.
func ValidKey(key string) bool { return hexKey.MatchString(key) }

// Environ is the environment for WAL-G, for one lineage.
func (c Config) Environ(lineage string) ([]string, error) {
	// Without a key WAL-G uploads plaintext and reports success.
	if !ValidKey(c.Key) {
		return nil, errors.New("WALG_LIBSODIUM_KEY must be 64 hex digits: refusing to run without encryption")
	}
	if !policy.ValidLineageID(lineage) {
		return nil, errors.New("the lineage ID is not valid")
	}
	return append(os.Environ(), // later entries win
		"AWS_ENDPOINT="+c.Gateway,
		"AWS_S3_FORCE_PATH_STYLE=true",
		"AWS_REGION=auto",
		"AWS_ACCESS_KEY_ID=unused", // the gateway drops these and signs again
		"AWS_SECRET_ACCESS_KEY=unused",
		"AWS_REQUEST_CHECKSUM_CALCULATION=WHEN_REQUIRED",
		"AWS_RESPONSE_CHECKSUM_VALIDATION=WHEN_REQUIRED",
		"S3_ENABLE_VERSIONING=disabled",
		"S3_RESPONSE_HEADER_TIMEOUT=120",
		"WALG_S3_PREFIX=s3://"+c.Bucket+"/akuda/v1/lineages/"+lineage+"/walg",
		"WALG_COMPRESSION_METHOD=zstd",
		"WALG_LIBSODIUM_KEY="+c.Key,
		"WALG_LIBSODIUM_KEY_TRANSFORM=hex",
		"WALG_PREVENT_WAL_OVERWRITE=true",
	), nil
}

// The limit of 1 turns off uploads in the background. WAL-G notes those in a
// file inside the data directory and trusts it later without asking the bucket.
// A fork or a restored copy has that file too, but another archive.
//
// After three failures in a row Postgres waits a minute, so a push tries a
// little longer itself.
var pushSettings = []string{
	"TOTAL_BG_UPLOADED_LIMIT=1",
	"S3_MAX_RETRIES=2",
	"S3_MAX_THROTTLING_RETRY_DELAY=5000",
	"S3_RESPONSE_HEADER_TIMEOUT=60",
}

// akuda-wal does the retries of a fetch, so WAL-G does none. If the gateway
// hangs, this is what keeps a restore from hanging for long.
var fetchSettings = []string{
	"S3_MAX_RETRIES=0",
	"S3_RESPONSE_HEADER_TIMEOUT=15",
}

// A base backup is long, so WAL-G rides out short trouble by itself. It uploads
// parts of 20 MB from memory, and 4 at a time leaves room in a 1 GB machine.
var backupSettings = []string{
	"S3_MAX_RETRIES=8",
	"S3_MAX_THROTTLING_RETRY_DELAY=30000",
	"UPLOAD_CONCURRENCY=4",
	"WALG_UPLOAD_CONCURRENCY=4",
	// A file that does not decrypt or unpack is damaged, or the key is wrong. By
	// default WAL-G would try for over an hour. With these two settings it tries
	// once more after a minute.
	"WALG_DOWNLOAD_CONCURRENCY=2",
	"WALG_DOWNLOAD_FILE_RETRIES=0",
	"PGHOST=/var/run/postgresql",
	"PGUSER=postgres",
}

// PushBackup takes a full base backup of the running Postgres. It returns what
// Push returns.
func PushBackup(ctx context.Context, environ []string, dataDir string) (int, error) {
	return run(ctx, append(environ, backupSettings...), "backup-push", dataDir)
}

// FetchBackup writes a base backup into an empty directory. The name can be
// LATEST. It returns what Push returns.
func FetchBackup(ctx context.Context, environ []string, name, dataDir string) (int, error) {
	return run(ctx, append(environ, backupSettings...), "backup-fetch", dataDir, name)
}

// Push archives a WAL file. It returns WAL-G's exit code, or -1 if WAL-G did not
// start or was killed. If the object exists, WAL-G compares it with the file and
// succeeds only if they are the same.
func Push(ctx context.Context, environ []string, path string) (int, error) {
	return run(ctx, slices.Concat(environ, pushSettings), "wal-push", path)
}

// PushUnasked is Push without the eight questions whether the object exists, which
// take a third of the time of a push. It never overwrites one: the gateway makes every
// upload conditional, and this then fails even if the object is the same.
func PushUnasked(ctx context.Context, environ []string, path string) (int, error) {
	return run(ctx, slices.Concat(environ, pushSettings, []string{"WALG_PREVENT_WAL_OVERWRITE=false"}), "wal-push", path)
}

// Fetch gets a WAL file. It returns what Push returns.
func Fetch(ctx context.Context, environ []string, name, path string) (int, error) {
	return run(ctx, append(environ, fetchSettings...), "wal-fetch", name, path)
}

func run(ctx context.Context, environ []string, args ...string) (int, error) {
	cmd := exec.CommandContext(ctx, "wal-g", args...)
	cmd.Env = environ
	// Files, not pipes: WAL-G leaves a prefetch process behind, and waiting for
	// a pipe would wait for that too.
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	err := cmd.Run()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}
