// Package client says how the users of a database connect to it. The superuser,
// postgres, is Akuda's own, and does not get in over the network.
package client

import (
	"fmt"
	"net/url"
)

// Role owns Database and is no superuser. images/postgres/client.sql makes both,
// with the password in the variable PasswordEnv.
const (
	Role        = "app"
	Database    = "app"
	PasswordEnv = "AKUDA_CLIENT_PASSWORD"
)

// URL is the connection string for an address, or "" if there is no address. With it a
// client checks the server against the root certificate in the file.
func URL(address, password, rootFile string) string {
	if address == "" {
		return ""
	}
	user := Role
	if password != "" { // else Akuda does not know it any more
		user += ":" + password
	}
	return fmt.Sprintf("postgres://%s@%s/%s?sslmode=verify-full&sslrootcert=%s", user, address, Database, url.QueryEscape(rootFile))
}
