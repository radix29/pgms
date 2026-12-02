package config

import "testing"

// Host names fold to lower case, socket directories keep theirs, port 0 is
// DefaultPort, and every host of a list folds on its own.
func TestInstanceKey(t *testing.T) {
	cases := []struct {
		host string
		port int
		want string
	}{
		{"DB1.Example.COM", 5432, "db1.example.com:5432"},
		{"db1", 0, "db1:5432"},
		{"db1", 5433, "db1:5433"},
		{" db1 ", 5432, "db1:5432"},
		{"10.0.0.1", 5432, "10.0.0.1:5432"},
		{"FE80::1", 5432, "fe80::1:5432"},
		{"/var/run/PostgreSQL", 5432, "/var/run/PostgreSQL:5432"},
		{"@Abstract", 5432, "@Abstract:5432"},
		{`C:\PG\Sockets`, 5432, `C:\PG\Sockets:5432`},
		{"A.example, B.example", 5432, "a.example,b.example:5432"},
		{"Primary,/tmp/Sock", 5432, "primary,/tmp/Sock:5432"},
		{"", 0, ":5432"},
	}
	for _, c := range cases {
		if got := InstanceKey(c.host, c.port); got != c.want {
			t.Errorf("InstanceKey(%q, %d) = %q, want %q", c.host, c.port, got, c.want)
		}
	}
	if InstanceKey("db1", 0) != InstanceKey("DB1", DefaultPort) {
		t.Error("port 0 and DefaultPort key differently")
	}
}

func TestIsSocketDir(t *testing.T) {
	for host, want := range map[string]bool{
		"/tmp":            true,
		"/var/run/pg":     true,
		"@abstract":       true,
		`C:\sock`:         true,
		"c:/sock":         true,
		"localhost":       false,
		"db.example.com":  false,
		"::1":             false,
		"1:/x":            false,
		"":                false,
		"C:":              false,
		"relative/socket": false,
	} {
		if got := IsSocketDir(host); got != want {
			t.Errorf("IsSocketDir(%q) = %v, want %v", host, got, want)
		}
	}
}

// IdentityKey separates who is looking: another user, another service, another
// cluster. It ignores the database and spellings of one cluster.
func TestIdentityKey(t *testing.T) {
	base := Connection{Host: "db1", Port: 5432, Database: "app", User: "alice"}
	key := base.IdentityKey()

	same := base
	same.Host, same.Port, same.Database, same.Name = "DB1", 0, "other", "renamed"
	if same.IdentityKey() != key {
		t.Errorf("%+v keys as %q, want %q", same, same.IdentityKey(), key)
	}
	for label, mutate := range map[string]func(*Connection){
		"user":    func(c *Connection) { c.User = "bob" },
		"service": func(c *Connection) { c.Service = "prod" },
		"host":    func(c *Connection) { c.Host = "db2" },
		"port":    func(c *Connection) { c.Port = 5433 },
	} {
		c := base
		mutate(&c)
		if c.IdentityKey() == key {
			t.Errorf("another %s keys the same: %q", label, key)
		}
	}
	// A NUL separates the parts, so no user and service can run together.
	a := Connection{User: "a", Service: "bc"}
	b := Connection{User: "ab", Service: "c"}
	if a.IdentityKey() == b.IdentityKey() {
		t.Error("user/service boundary is ambiguous")
	}
}
