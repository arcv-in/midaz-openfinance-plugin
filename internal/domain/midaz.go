package domain

import (
	"errors"
	"fmt"
	"strings"
)

// ErrAccountNotFound is returned when Midaz answers 404 for an account lookup.
var ErrAccountNotFound = errors.New("midaz account not found")

// MidazError carries the status and the error body returned by Midaz, so callers can surface it as is.
type MidazError struct {
	Operation  string
	StatusCode int
	Code       string `json:"code"`
	Title      string `json:"title"`
	Message    string `json:"message"`
}

func (e *MidazError) Error() string {
	detail := strings.TrimSpace(e.Message)
	if detail == "" {
		detail = strings.TrimSpace(e.Title)
	}

	if e.Code != "" {
		return fmt.Sprintf("midaz %s failed (HTTP %d, code %s): %s", e.Operation, e.StatusCode, e.Code, detail)
	}

	return fmt.Sprintf("midaz %s failed (HTTP %d): %s", e.Operation, e.StatusCode, detail)
}

// MidazAccount is the subset of a Midaz ledger account used by the plugin.
type MidazAccount struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	ParentAccountID *string        `json:"parentAccountId,omitempty"`
	EntityID        *string        `json:"entityId,omitempty"`
	AssetCode       string         `json:"assetCode"`
	Alias           *string        `json:"alias,omitempty"`
	Type            string         `json:"type"`
	Metadata        map[string]any `json:"metadata,omitempty"`
}

// AliasValue returns the alias or an empty string.
func (a *MidazAccount) AliasValue() string {
	if a == nil || a.Alias == nil {
		return ""
	}
	return *a.Alias
}
