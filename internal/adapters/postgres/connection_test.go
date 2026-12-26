package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestConnectPostgres tests that an address that does not work is known at startup.
func TestConnectPostgres(t *testing.T) {
	_, err := ConnectPostgres("postgres://user:secret@127.0.0.1:1/x?sslmode=disable")
	require.ErrorContains(t, err, "failed to ping")
	require.NotContains(t, err.Error(), "secret")

	_, err = ConnectPostgres("postgres://user:secret@%zz")
	require.Error(t, err)
}
