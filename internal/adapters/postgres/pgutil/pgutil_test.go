package pgutil

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errDown = errors.New("connection refused")

// TestList tests that no rows are an empty list, and that no failure of the reading is lost.
func TestList(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)

	names := func() ([]string, error) {
		return List(context.Background(), db, "names", func(row Row) (name string, err error) {
			return name, row.Scan(&name)
		}, "SELECT name FROM people WHERE age > $1", 18)
	}
	rows := func() *sqlmock.Rows { return sqlmock.NewRows([]string{"name"}) }

	mock.ExpectQuery("SELECT name FROM people").WithArgs(18).WillReturnRows(rows().AddRow("Ana").AddRow("Caio"))

	list, err := names()
	require.NoError(t, err)
	assert.Equal(t, []string{"Ana", "Caio"}, list)

	mock.ExpectQuery("SELECT").WillReturnRows(rows())

	list, err = names()
	require.NoError(t, err)
	assert.Equal(t, []string{}, list)

	mock.ExpectQuery("SELECT").WillReturnError(errDown)

	_, err = names()
	require.ErrorIs(t, err, errDown)

	mock.ExpectQuery("SELECT").WillReturnRows(rows().AddRow(nil))

	_, err = names()
	require.ErrorContains(t, err, "failed to read names")

	mock.ExpectQuery("SELECT").WillReturnRows(rows().AddRow("Ana").AddRow("Caio").RowError(1, errDown))

	_, err = names()
	require.ErrorIs(t, err, errDown)
}

// TestOptional tests that nothing is stored as NULL.
func TestOptional(t *testing.T) {
	assert.Equal(t, sql.NullString{}, Optional(""))
	assert.Equal(t, sql.NullString{String: "x", Valid: true}, Optional("x"))
}
