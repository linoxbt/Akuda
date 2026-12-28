// Package client says how the users of a database connect to it. The superuser,
// postgres, is Akuda's own, and does not get in over the network.
package client

import "fmt"

// Role owns Database and is no superuser. images/postgres/client.sql makes both,
// with the password in the variable PasswordEnv.
const (
	Role        = "app"
	Database    = "app"
	PasswordEnv = "AKUDA_CLIENT_PASSWORD"
)

// URL is the connection string for an address, or "" if there is no address.
func URL(address, password string) string {
	switch {
	case address == "":
		return ""
	case password == "": // Akuda does not know it any more
		return fmt.Sprintf("postgres://%s@%s/%s", Role, address, Database)
	}
	return fmt.Sprintf("postgres://%s:%s@%s/%s", Role, password, address, Database)
}
