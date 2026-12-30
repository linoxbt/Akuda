package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	createTable = `create table if not exists akuda_writer (n bigint primary key, at timestamptz not null)`

	// A row whose commit was not confirmed may be there already. Then keep it as it is, and
	// return the time that it has. The update changes nothing, but it makes this commit wait
	// for a second server like any other. Without it Postgres would confirm at once, and the
	// row could still be missing there.
	insertRow = `insert into akuda_writer values ($1, clock_timestamp())
	  on conflict (n) do update set at = akuda_writer.at returning at`
)

const connectTime = 10 * time.Second

// answerTime is how long the writer waits for an answer before it tries a new connection.
var answerTime = 10 * time.Second

// mismatch means that the table and the log do not belong together, or no longer
// do. Writing on would leave a hole, and hide how much was lost.
type mismatch string

func (m mismatch) Error() string { return string(m) }

// write inserts rows until stop is done. It goes on where the log ends, and
// rides out a database that is away.
func write(stop context.Context, url, file string, every time.Duration) error {
	if _, err := pgx.ParseConfig(url); err != nil {
		return errors.New("DATABASE_URL is not valid") // the error could quote the password
	}
	rows, length, err := readLog(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	out, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	if err := out.Truncate(length); err != nil {
		return err
	}
	if _, err := out.Seek(length, 0); err != nil {
		return err
	}

	last := int64(len(rows))
	var conn *pgx.Conn
	defer func() { closeConn(conn) }()
	away := time.Time{}
	shown := time.Now()
	for stop.Err() == nil {
		row, err := insert(&conn, url, last)
		if errors.As(err, new(mismatch)) {
			return err
		}
		if err != nil {
			closeConn(conn)
			conn = nil
			if away.IsZero() {
				away = time.Now()
				fmt.Printf("%s  row %d is not confirmed: %v\n", clock(), last+1, err)
			}
			pause(stop, 500*time.Millisecond)
			continue
		}
		if _, err := out.WriteString(row.String()); err != nil {
			return err
		}
		last = row.N
		if !away.IsZero() {
			fmt.Printf("%s  the database is back after %.1f s\n", clock(), time.Since(away).Seconds())
			away = time.Time{}
		}
		if time.Since(shown) >= time.Second {
			fmt.Printf("%s  %d rows confirmed\n", clock(), last)
			shown = time.Now()
		}
		pause(stop, every)
	}
	fmt.Printf("%s  stopped with %d rows confirmed\n", clock(), last)
	return nil
}

// insert commits the row after last, on a new connection if there is none. It
// does not end early when the writer has to stop, so that the log is exact.
func insert(conn **pgx.Conn, url string, last int64) (Row, error) {
	fresh := *conn == nil
	if fresh {
		// The URL can name several servers, and each has the time of its connect_timeout.
		dial, cancel := context.WithTimeout(context.Background(), connectTime)
		defer cancel()
		c, err := connect(dial, url)
		if err != nil {
			return Row{}, err
		}
		*conn = c
	}
	ctx, cancel := context.WithTimeout(context.Background(), answerTime)
	defer cancel()
	if fresh {
		c := *conn
		// A role or database can have this off, and then a confirmed row is not
		// on disk yet.
		if _, err := c.Exec(ctx, "set synchronous_commit = on"); err != nil {
			return Row{}, err
		}
		if _, err := c.Exec(ctx, createTable); err != nil {
			return Row{}, err
		}
		var has int64
		if err := c.QueryRow(ctx, "select coalesce(max(n), 0) from akuda_writer").Scan(&has); err != nil {
			return Row{}, err
		}
		if has < last {
			return Row{}, mismatch(fmt.Sprintf("the database had confirmed row %d, but has rows only up to %d. It was restored or replaced: run writer verify", last, has))
		}
		if has > last+1 {
			return Row{}, mismatch(fmt.Sprintf("the table has rows up to %d and the log up to %d: this is not its log", has, last))
		}
	}
	row := Row{N: last + 1}
	cancelled = false
	err := (*conn).QueryRow(ctx, insertRow, row.N).Scan(&row.At)
	if err == nil && cancelled {
		err = errOnlyHere
	}
	return row, err
}

// cancelled is set when Postgres warns that a commit stopped waiting for the second server.
// The writer has one connection at a time, and pgx calls onNotice before the query returns.
var cancelled bool

var errOnlyHere = errors.New("Postgres stopped waiting for the second server, so the row may be on one server only")

func onNotice(_ *pgconn.PgConn, n *pgconn.Notice) {
	if strings.Contains(n.Message, "synchronous replication") {
		cancelled = true
	}
}

func connect(ctx context.Context, url string) (*pgx.Conn, error) {
	config, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, errors.New("DATABASE_URL is not valid")
	}
	config.OnNotice = onNotice
	return pgx.ConnectConfig(ctx, config)
}

func closeConn(conn *pgx.Conn) {
	if conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		conn.Close(ctx)
	}
}

func pause(stop context.Context, d time.Duration) {
	select {
	case <-stop.Done():
	case <-time.After(d):
	}
}

func clock() string { return time.Now().UTC().Format("15:04:05") }
