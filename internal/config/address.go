package config

import (
	"strconv"
	"strings"
)

// address.go folds connection targets into keys. It lives in config, below db,
// so per-identity caches key by one rule wherever they are kept.
//
// Copied from gossms's address.go and rewritten: SQL Server's
// "host\instance,port" forms and its 1433 rules do not apply. A PostgreSQL
// cluster is a host and a port.

// InstanceKey normalizes a libpq host and port into a cluster key. Each host
// of a comma-separated list is trimmed and, being a DNS name or IP address,
// lowercased; a Unix-domain socket directory (IsSocketDir) keeps its case,
// since paths are case-sensitive. Port 0 is DefaultPort, as libpq dials it
// when nothing else names one.
//
// A host or port the service file or the environment supplies is not resolved
// here: an empty Host keys as "", the local default. Connection.IdentityKey
// adds the service name so two services never share a key.
func InstanceKey(host string, port int) string {
	hosts := strings.Split(host, ",")
	for i, h := range hosts {
		h = strings.TrimSpace(h)
		if !IsSocketDir(h) {
			h = strings.ToLower(h)
		}
		hosts[i] = h
	}
	if port == 0 {
		port = DefaultPort
	}
	return strings.Join(hosts, ",") + ":" + strconv.Itoa(port)
}

// IsSocketDir reports whether a libpq host names a Unix-domain socket
// directory rather than a network host, as libpq's is_unixsock_path decides:
// an absolute path, an abstract-namespace name ("@name", Linux), or on
// Windows a drive-letter path. Decided on the text alone, so one build reads
// a config written on another OS the same way.
func IsSocketDir(host string) bool {
	switch {
	case strings.HasPrefix(host, "/"), strings.HasPrefix(host, "@"):
		return true
	case len(host) >= 3 && host[1] == ':' && (host[2] == '\\' || host[2] == '/'):
		c := host[0] | 0x20 // ASCII lower case
		return c >= 'a' && c <= 'z'
	}
	return false
}

// IdentityKey identifies the cluster and sign-in identity of c: its
// InstanceKey, then User and Service, NUL-separated (names may hold a comma,
// never a NUL).
//
// Key anything that depends on who is looking by it: the IntelliSense caches
// (the catalog is filtered by privileges) and saved OE filters. The database
// is left out; a per-database cache appends its own.
func (c Connection) IdentityKey() string {
	return InstanceKey(c.Host, c.Port) + "\x00" + c.User + "\x00" + c.Service
}
