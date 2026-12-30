// Command writer measures how much data a restore loses.
//
// It inserts numbered rows one at a time and logs each one only after Postgres
// has confirmed the commit. After a restore, it compares the log with the table.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const usage = `usage:
  writer write  --log FILE [--every 50ms] [--for 1m] [--timeout 10s]
  writer verify --log FILE [--at TIME] [--json]

DATABASE_URL names the database. Keep the log on another computer than the
database. verify ends with 1 if the table is not what the log says it must be.
Rows lost at the end are reported and are not an error, except with --at.`

func main() {
	if len(os.Args) < 2 {
		fail(2, errors.New(usage))
	}
	flags := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	logFile := flags.String("log", "", "`file` of confirmed rows")
	url := os.Getenv("DATABASE_URL")
	check := func(ok bool) {
		if !ok || *logFile == "" || flags.NArg() > 0 {
			fail(2, errors.New(usage))
		}
		if url == "" {
			fail(2, errors.New("DATABASE_URL is not set"))
		}
	}

	switch os.Args[1] {
	case "write":
		every := flags.Duration("every", 50*time.Millisecond, "`pause` between rows")
		length := flags.Duration("for", 0, "stop after this `time`, 0 for never")
		flags.DurationVar(&answerTime, "timeout", answerTime, "try a new connection after this `time` without an answer")
		flags.Parse(os.Args[2:])
		check(*every >= 0 && answerTime > 0)
		stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if *length > 0 {
			stop, cancel = context.WithTimeout(stop, *length)
			defer cancel()
		}
		if err := write(stop, url, *logFile, *every); err != nil {
			fail(1, err)
		}

	case "verify":
		at := flags.String("at", "", "the `time` that the database was restored to")
		asJSON := flags.Bool("json", false, "print the result as JSON")
		flags.Parse(os.Args[2:])
		check(true)
		var target *time.Time
		if *at != "" {
			t, err := time.Parse(time.RFC3339, *at)
			if err != nil {
				fail(2, fmt.Errorf("--at needs a time with a zone, and got %q", *at))
			}
			target = &t
		}
		result, err := verify(context.Background(), url, *logFile, target)
		if err != nil {
			fail(1, err)
		}
		if *asJSON {
			json.NewEncoder(os.Stdout).Encode(result)
		} else {
			fmt.Print(result)
		}
		if !result.OK {
			os.Exit(1)
		}

	default:
		fail(2, errors.New(usage))
	}
}

func fail(code int, err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(code)
}
