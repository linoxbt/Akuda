// Package client says how the users of a database connect to it. The superuser,
// postgres, is Akuda's own, and does not get in over the network.
package client

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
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

// URLs is the connection string for a database that can be on either of two servers. A
// client tries them in turn and stays with the one that takes writes. An address can be "".
func URLs(addresses []string, password, rootFile string) string {
	addresses = slices.DeleteFunc(slices.Clone(addresses), func(a string) bool { return a == "" })
	if len(addresses) == 0 {
		return ""
	}
	return URL(strings.Join(addresses, ","), password, rootFile) + "&target_session_attrs=read-write&connect_timeout=2"
}
