package vault

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestVault tests that a secret only opens for its company and with its key.
func TestVault(t *testing.T) {
	v, err := New(strings.Repeat("0a", 32))
	require.NoError(t, err)

	sealed, err := v.Seal("a", "secret")
	require.NoError(t, err)
	assert.NotContains(t, string(sealed), "secret")

	again, err := v.Seal("a", "secret")
	require.NoError(t, err)
	assert.NotEqual(t, sealed, again)

	secret, err := v.Open("a", sealed)
	require.NoError(t, err)
	assert.Equal(t, "secret", secret)

	other, err := New(strings.Repeat("0b", 32))
	require.NoError(t, err)

	for name, open := range map[string]func() (string, error){
		"another company": func() (string, error) { return v.Open("b", sealed) },
		"another key":     func() (string, error) { return other.Open("a", sealed) },
		"cut":             func() (string, error) { return v.Open("a", sealed[:5]) },
	} {
		_, err := open()
		assert.ErrorIs(t, err, ErrDamaged, name)
	}
}

func TestVaultWithoutKey(t *testing.T) {
	for _, key := range []string{"", "zz", "0a"} {
		_, err := New(key)
		assert.ErrorIs(t, err, ErrKey, key)
	}

	var none *Vault

	_, err := none.Seal("a", "secret")
	assert.ErrorIs(t, err, ErrNoKey)

	_, err = none.Open("a", nil)
	assert.ErrorIs(t, err, ErrNoKey)
}
