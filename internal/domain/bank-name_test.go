package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSameBank(t *testing.T) {
	for _, same := range [][2]string{{"Itaú", "Itaú"}, {"Itaú Empresas", "Itaú"}, {"Inter", "Banco Inter"}, {BankNameByCompe("104"), "Caixa Econômica Federal"}} {
		assert.True(t, SameBank(same[0], same[1]), same)
	}

	for _, other := range [][2]string{{"Itaú", "Bradesco"}, {"Inter", "Intermedium"}, {"", "Itaú"}, {"Itaú", BankNameByCompe("999")}} {
		assert.False(t, SameBank(other[0], other[1]), other)
	}
}
