package pluggy

import (
	"sync"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
)

// Clients gives the client of each application. It is kept, because the API key it asked for lasts for hours.
type Clients struct {
	baseURL string
	mu      sync.Mutex
	byID    map[string]*PluggyClient
}

// NewClients returns Clients of the same Pluggy address.
func NewClients(baseURL string) *Clients {
	return &Clients{baseURL: baseURL, byID: map[string]*PluggyClient{}}
}

// Open returns the client of an application. With another secret it is a new client.
func (c *Clients) Open(credential domain.PluggyCredential) Repository {
	options := Options{BaseURL: c.baseURL, ClientID: credential.ClientID, ClientSecret: credential.ClientSecret}

	c.mu.Lock()
	defer c.mu.Unlock()

	client := c.byID[credential.ClientID]
	if client == nil || client.options != options {
		client = NewPluggyClient(options)
		c.byID[credential.ClientID] = client
	}

	return client
}
