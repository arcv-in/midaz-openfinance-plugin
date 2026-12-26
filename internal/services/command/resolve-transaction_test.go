package command

import (
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func deposit(status, code, settlement string) *domain.ProcessedTransaction {
	return &domain.ProcessedTransaction{BankTransactionID: "L1", Status: status, MidazTransactionCode: code, SettlementCode: settlement}
}

// TestResolveTransaction tests both decisions of the reconciler, and that the second one is refused with the line as it is.
func TestResolveTransaction(t *testing.T) {
	awaiting := deposit(domain.TxStatusAwaitingReconciliation, "OFP-L1", "")
	settled := deposit(domain.TxStatusSettledViaReceivables, "OFP-L1", "tx-9")
	direct := deposit(domain.TxStatusPostedDirect, "OFP-L1", "")
	unposted := deposit(domain.TxStatusAwaitingReconciliation, "", "")

	b := newBench(t)
	release := func() (*domain.ProcessedTransaction, error) { return b.uc.ReleaseTransaction(ctx, "L1") }
	settle := func() (*domain.ProcessedTransaction, error) { return b.uc.SettleTransaction(ctx, "L1", "tx-9") }

	for name, tc := range map[string]struct {
		run    func() (*domain.ProcessedTransaction, error)
		stored *domain.ProcessedTransaction
		want   error
	}{
		"release what is settled":      {release, settled, ErrTransactionNotAwaiting},
		"release what is not here":     {release, nil, ErrTransactionNotFound},
		"release what is not in midaz": {release, unposted, ErrTransactionNotPosted},
		"settle again the same way":    {settle, settled, nil},
		"settle again another way":     {settle, deposit(domain.TxStatusSettledViaReceivables, "OFP-L1", "tx-1"), ErrTransactionResolved},
		"settle what did not await":    {settle, direct, ErrTransactionResolved},
		"settle what is not here":      {settle, nil, ErrTransactionNotFound},
		"settle what is not in midaz":  {settle, unposted, ErrTransactionNotPosted},
	} {
		b.transactions.EXPECT().Find(whatever, "L1").Return(tc.stored, nil)

		got, err := tc.run()
		require.Equal(t, tc.want, err, name) //nolint:testifylint // the very same refusal, not one that wraps it
		assert.Equal(t, tc.stored, got, name)
	}

	for name, tc := range map[string]struct {
		run        func() (*domain.ProcessedTransaction, error)
		status     string
		settlement string
	}{
		"release": {release, domain.TxStatusPostedAfterReconciliation, ""},
		"settle":  {settle, domain.TxStatusSettledViaReceivables, "tx-9"},
	} {
		b.transactions.EXPECT().Find(whatever, "L1").Return(awaiting, nil)
		b.transactions.EXPECT().Resolve(whatever, "L1", tc.status, tc.settlement).Return(true, nil)
		b.transactions.EXPECT().Find(whatever, "L1").Return(settled, nil)

		got, err := tc.run()
		require.NoError(t, err, name)
		assert.Equal(t, settled, got)

		b.transactions.EXPECT().Find(whatever, "L1").Return(awaiting, nil)
		b.transactions.EXPECT().Resolve(whatever, "L1", tc.status, tc.settlement).Return(false, nil)

		_, err = tc.run()
		require.ErrorIs(t, err, ErrTransactionResolved, "someone decided in between")

		b.transactions.EXPECT().Find(whatever, "L1").Return(awaiting, nil)
		b.transactions.EXPECT().Resolve(whatever, "L1", tc.status, tc.settlement).Return(false, errDown)

		_, err = tc.run()
		require.ErrorIs(t, err, errDown)

		b.transactions.EXPECT().Find(whatever, "L1").Return(nil, errDown)

		_, err = tc.run()
		require.ErrorIs(t, err, errDown)
	}
}
