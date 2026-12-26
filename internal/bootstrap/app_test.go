package bootstrap

import (
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/in"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNewApp tests that the use cases are connected to the database and to the routes, and that the ones of Pluggy only exist
// when it is configured.
func TestNewApp(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)

	for provider, refused := range map[string]int{"openfinance": 404, "pluggy": 401} {
		banks, err := NewBanks(&Config{Provider: provider})
		require.NoError(t, err)

		useCases := NewUseCases(db, nil, banks, command.Options{})
		assert.False(t, useCases.Command.Now().IsZero())

		app := NewApp(useCases, AppOptions{Tokens: in.Tokens{Internal: "token"}}, &libLog.NoneLogger{}, nil)
		status := func(method, path string) int {
			request := httptest.NewRequest(method, path, nil)
			request.Header.Set("Authorization", "Bearer token")

			response, err := app.Test(request)
			require.NoError(t, err)
			require.NoError(t, response.Body.Close())

			return response.StatusCode
		}

		mock.ExpectQuery("FROM bank_connections").WithArgs("conn").WillReturnRows(sqlmock.NewRows(nil))
		assert.Equal(t, 404, status("GET", "/v1/internal/connections/conn"))
		assert.Equal(t, refused, status("POST", "/webhooks/pluggy"), provider)
		assert.NoError(t, mock.ExpectationsWereMet())
	}
}
