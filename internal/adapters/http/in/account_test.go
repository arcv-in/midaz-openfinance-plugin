package in

import (
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
)

// TestOverviews tests the lists of the company, that nothing in them opens the bank, and that without anything they are empty lists.
func TestOverviews(t *testing.T) {
	s := ready(t)
	s.connections.EXPECT().FindOverviews(whatever, companyA).Return([]domain.ConnectionOverview{overview()}, nil).Times(2)
	s.bank.EXPECT().ListAccounts(whatever, "item-secret").Return(nil, errDown)
	s.bank.EXPECT().GetConsent(whatever, "item-secret").Return(nil, errDown)

	status, body := s.person("GET", "/v1/accounts", "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"items":[{"id":"acc","connectionId":"conn","provider":"pluggy","institutionName":"Itaú","midazAccountAlias":"@sub",
		"reconciliationEnabled":false,"status":"ACTIVE"}],"count":1}`, body)

	status, body = s.person("GET", "/v1/consents", "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"items":[{"id":"conn","institution":"Itaú","provider":"pluggy","status":"ACTIVE","permissions":[],"createdAt":"2026-12-19T12:00:00Z",
		"accountIds":["acc"]}],"count":1}`, body)

	s.connections.EXPECT().FindOverviews(whatever, "").Return(nil, nil).Times(2)
	s.ledger.EXPECT().ListMotherAccounts(whatever, "").Return([]domain.MidazAccount{}, nil)

	for _, path := range []string{"/v1/accounts", "/v1/consents", "/v1/mother-accounts"} {
		status, body = s.service("GET", path, "")
		assert.Equal(t, 200, status)
		assert.JSONEq(t, `{"items":[],"count":0}`, body)
	}

	s.connections.EXPECT().FindOverviews(whatever, companyA).Return(nil, errDown).Times(2)

	for _, path := range []string{"/v1/accounts", "/v1/consents"} {
		status, _ = s.person("GET", path, "")
		assert.Equal(t, 500, status)
	}
}

// TestGetLoans tests the contracts of one company, for another service.
func TestGetLoans(t *testing.T) {
	s := ready(t)
	s.connections.EXPECT().FindOverviews(whatever, companyA).Return([]domain.ConnectionOverview{overview()}, nil)
	s.bank.EXPECT().ListLoans(whatever, "item-secret").Return(nil, errDown)

	status, body := s.service("GET", "/v1/internal/loans?companyId="+companyA, "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"items":[],"failed":1}`, body)

	s.connections.EXPECT().FindOverviews(whatever, "").Return(nil, errDown)

	status, _ = s.service("GET", "/v1/internal/loans", "")
	assert.Equal(t, 500, status)
}

// TestGetConnection tests what the reconciler gets: the consent and the tokens stay here.
func TestGetConnection(t *testing.T) {
	s := ready(t)
	s.connections.EXPECT().Find(whatever, "conn").Return(connected(companyA), nil)

	status, body := s.service("GET", "/v1/internal/connections/conn", "")
	assert.Equal(t, 200, status)
	assert.JSONEq(t, `{"id":"conn","companyId":"`+companyA+`","bankCompe":"Itaú","status":"ACTIVE","midazAccountAlias":"@sub","motherAccountAlias":"@mother",
		"reconciliationEnabled":true,"reconciliationReceivablesAccount":"@receivables"}`, body)

	s.connections.EXPECT().Find(whatever, "conn").Return(nil, nil)

	status, body = s.service("GET", "/v1/internal/connections/conn", "")
	assert.Equal(t, 404, status)
	assert.JSONEq(t, `{"error":"bank connection not found"}`, body)
}
