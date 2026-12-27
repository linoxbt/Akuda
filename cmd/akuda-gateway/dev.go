//go:build dev

package main

import (
	"flag"

	"github.com/linoxbt/akuda/internal/vx"
)

func init() {
	file := flag.String("dev-callers", "", "DEV ONLY: JSON `file` of address to machine ID, in place of virtax")
	devCallers = func() vx.Callers {
		if *file == "" {
			return nil
		}
		return vx.FakeCallers{File: *file}
	}
}
