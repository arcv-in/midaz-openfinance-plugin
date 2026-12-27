package domain

import "time"

// PluggyCredential is the Pluggy application of a company, such as the one of Pluggy Passport. The banks the company
// connects while it has one are read with it, and not with the application of the plugin.
type PluggyCredential struct {
	CompanyID    string    `json:"-"`
	ClientID     string    `json:"clientId"`
	ClientSecret string    `json:"-"` // never answered
	UpdatedAt    time.Time `json:"updatedAt"`
}
