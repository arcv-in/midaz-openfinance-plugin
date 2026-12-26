package bootstrap

import (
	"fmt"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/openfinance"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

const (
	providerOpenFinance = "openfinance"
	providerPluggy      = "pluggy"
)

// Banks is who the use cases talk to the banks through.
type Banks struct {
	// Provider brings the lines of the syncs.
	Provider domain.OpenFinanceProvider
	// Pluggy connects the banks. It is nil when Pluggy is not configured, and then its routes do not exist.
	Pluggy pluggy.Repository
}

// NewBanks chooses the provider by the PROVIDER environment variable. Pluggy can also be configured beside another provider.
func NewBanks(cfg *Config) (Banks, error) {
	var banks Banks

	if cfg.PluggyEnabled() {
		client := pluggy.NewPluggyClient(pluggy.Options{
			BaseURL: cfg.PluggyBaseURL, ClientID: cfg.PluggyClientID, ClientSecret: cfg.PluggyClientSecret,
		})
		banks = Banks{Provider: client, Pluggy: client}
	}

	switch cfg.Provider {
	case providerPluggy:
		return banks, nil
	case providerOpenFinance:
		client, err := openfinance.NewDirectOpenFinanceClient(openfinance.Options{
			DirectoryURL:      cfg.OpenFinanceDirectoryURL,
			TransportCertPath: cfg.OpenFinanceTransportCert,
			TransportKeyPath:  cfg.OpenFinanceTransportKey,
		})
		if err != nil {
			return Banks{}, err
		}

		banks.Provider = client

		return banks, nil
	default:
		return Banks{}, fmt.Errorf("unsupported provider '%s': must be 'openfinance' or 'pluggy'", cfg.Provider)
	}
}
