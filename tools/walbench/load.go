package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	rowBytes  = 1000
	batchRows = 10000 // 10 MB for each commit
)

// load copies batches of random rows, which do not compress: the worst case for the
// network. The seed is fixed, so every load is the same.
func load(url string, bytes int64, logFile string) error {
	ctx := context.Background()
	if _, err := pgx.ParseConfig(url); err != nil {
		return errors.New("DATABASE_URL is not valid") // the error could quote the password
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "create table if not exists walbench (batch int, n int, b bytea)"); err != nil {
		return err
	}
	out, err := os.Create(logFile)
	if err != nil {
		return err
	}
	defer out.Close()
	random := rand.NewChaCha8([32]byte{1})
	for batch := int64(1); (batch-1)*batchRows*rowBytes < bytes; batch++ {
		n := 0
		_, err := conn.CopyFrom(ctx, pgx.Identifier{"walbench"}, []string{"batch", "n", "b"}, pgx.CopyFromFunc(func() ([]any, error) {
			if n == batchRows {
				return nil, nil
			}
			n++
			b := make([]byte, rowBytes)
			random.Read(b)
			return []any{batch, n, b}, nil
		}))
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%d %.3f\n", batch, float64(time.Now().UnixMicro())/1e6)
	}
	return nil
}

func batches(url string) error {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return errors.New("cannot connect")
	}
	defer conn.Close(ctx)
	var highest, missing, broken int64
	err = conn.QueryRow(ctx, `with found as (select batch, count(*) as rows from walbench group by batch)
	  select coalesce(max(batch), 0), coalesce(max(batch), 0) - count(*), count(*) filter (where rows <> $1) from found`, batchRows).Scan(&highest, &missing, &broken)
	if err != nil {
		return err
	}
	fmt.Printf("%d %d %d\n", highest, missing, broken)
	return nil
}
