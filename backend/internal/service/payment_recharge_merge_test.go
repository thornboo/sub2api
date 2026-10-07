//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

// Lock the intersection of upstream promotions and the fork's currency rules:
// recharge conversion happens once, fees affect payment only, and subscription
// FX never changes a balance recharge or the affiliate's paid-credit basis.
func TestRechargePromotionPreservesForkCurrencyAndStoredAmounts(t *testing.T) {
	for _, tc := range []struct {
		mode          string
		pay, credit   float64
		bonus, rebate float64
	}{
		{RechargeBonusModeBonus, 102.5, 16.8, 2.8, 14},
		{RechargeBonusModeDiscount, 82, 14, 2.8, 11.2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx := context.Background()
			client := newPaymentConfigServiceTestClient(t)
			user, err := client.User.Create().SetEmail(tc.mode + "@example.com").SetPasswordHash("hash").Save(ctx)
			require.NoError(t, err)
			cfg := &PaymentConfig{
				BalanceRechargeMultiplier: 0.14,
				SubscriptionUSDToCNYRate:  7,
				RechargeFeeRate:           2.5,
				RechargeBonusMode:         tc.mode,
				RechargeBonusTiers:        []RechargeBonusTier{{MinAmount: 100, BonusPercent: 20}},
				MaxPendingOrders:          3,
				OrderTimeoutMin:           30,
			}
			quote := quoteRechargeBonus(cfg, 100, "CNY")
			_, pay, err := calculateCreateOrderPayAmountForOrderType(quote.PayBase, cfg.RechargeFeeRate, "CNY", payment.OrderTypeBalance, cfg.SubscriptionUSDToCNYRate)
			require.NoError(t, err)
			svc := &PaymentService{entClient: client}
			order, err := svc.createOrderInTx(ctx,
				CreateOrderRequest{UserID: user.ID, Amount: 100, PaymentType: payment.TypeAlipay, OrderType: payment.OrderTypeBalance},
				&User{ID: user.ID, Email: user.Email}, nil, cfg,
				quote.Credited, quote.PayBase, cfg.RechargeFeeRate, pay, quote.Bonus, nil)
			require.NoError(t, err)
			stored, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, tc.pay, stored.PayAmount)
			require.Equal(t, tc.credit, stored.Amount)
			require.Equal(t, tc.bonus, stored.BonusAmount)
			require.Equal(t, tc.rebate, affiliateRebateBaseAmount(stored))
		})
	}
}
