package cmd

import (
	"errors"
	"testing"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// An SSH connection's client tool is refused as unsupported, as an Entra
// one's is, not reported as an unexpected failure.
func TestToolConnectionRefusesSSH(t *testing.T) {
	sc := &db.ServerConn{Opts: config.Connection{Host: "db",
		SSH: config.SSHTunnel{Host: "bastion", User: "u", Auth: config.SSHAuthPassword}}}
	_, err := toolConnection(t.Context(), sc)
	if oe, ok := errors.AsType[*output.Error](err); !ok || oe.Code != output.CodeUnsupported {
		t.Errorf("toolConnection = %v, want %s", err, output.CodeUnsupported)
	}
}
