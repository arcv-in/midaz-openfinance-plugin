package domain

import "errors"

// Kind says what is wrong with a request, whoever is asking.
type Kind int

// The kinds of refusal.
const (
	KindInvalid Kind = iota + 1
	KindUnauthorized
	KindNotFound
	KindConflict
)

// Error is a refusal the caller can read. What is not one is a failure, which is logged and never answered.
type Error struct {
	Kind    Kind
	Message string
}

func (e *Error) Error() string { return e.Message }

// Invalid refuses what the caller sent, with the reason.
func Invalid(message string) error { return &Error{Kind: KindInvalid, Message: message} }

// Refusals with the reason added where they happen.
var (
	ErrInvalidInput = &Error{KindInvalid, "invalid input"}
	ErrNotFound     = &Error{KindNotFound, "not found"}
	ErrConflict     = &Error{KindConflict, "conflict"}
)

var (
	// ErrConnectionNotFound is returned when there is no bank connection with the id.
	ErrConnectionNotFound = &Error{KindNotFound, "bank connection not found"}
	// ErrLineNotFound is returned for a line that is not in the statement of the account.
	ErrLineNotFound = &Error{KindNotFound, "bank line not found"}
)

var (
	// ErrItemNotFound is returned when Pluggy does not know the item.
	ErrItemNotFound = errors.New("pluggy: item not found")
	// ErrPluggyCredential is returned when Pluggy does not accept a client ID and secret.
	ErrPluggyCredential = errors.New("pluggy: credential refused")
	// ErrUntrustedLink is returned when a transactions link does not lead to the Pluggy API.
	ErrUntrustedLink = errors.New("pluggy: refusing transactions link")
	// ErrLedgerUnavailable is returned when Midaz did not give the statement.
	ErrLedgerUnavailable = errors.New("the statement could not be read from Midaz")
)
