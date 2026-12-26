package bootstrap

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNewBanks tests the provider that is chosen, and that there is a single client of Pluggy, so a single login.
func TestNewBanks(t *testing.T) {
	banks, err := NewBanks(&Config{Provider: "pluggy"})
	require.NoError(t, err)
	assert.Equal(t, "pluggy", banks.Provider.GetName())
	assert.Same(t, banks.Provider, banks.Pluggy)

	banks, err = NewBanks(&Config{Provider: "openfinance"})
	require.NoError(t, err)
	assert.Equal(t, "openfinance", banks.Provider.GetName())
	assert.Nil(t, banks.Pluggy)

	banks, err = NewBanks(&Config{Provider: "openfinance", PluggyClientID: "client"})
	require.NoError(t, err)
	assert.Equal(t, "openfinance", banks.Provider.GetName())
	assert.NotNil(t, banks.Pluggy)

	_, err = NewBanks(&Config{Provider: "openfinance", OpenFinanceTransportCert: "missing.pem", OpenFinanceTransportKey: "missing.key"})
	require.Error(t, err)

	_, err = NewBanks(&Config{Provider: "unknown_vendor"})
	require.ErrorContains(t, err, "unsupported provider 'unknown_vendor'")
}
