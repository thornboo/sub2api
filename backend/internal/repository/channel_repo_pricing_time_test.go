//go:build unit

package repository

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

var channelModelPricingTimePricingColumns = []string{
	"id", "channel_id", "sort_order", "platform", "models", "billing_mode", "input_price", "output_price",
	"cache_write_price", "cache_write_1h_price", "cache_read_price", "fast_multiplier", "flex_multiplier", "reasoning_effort_multipliers", "image_input_price", "image_output_price",
	"per_request_price", "time_pricing", "created_at", "updated_at",
}

const channelModelPricingTimePricingJSON = `{"enabled":true,"timezone":"Asia/Shanghai","weekdays_only":true,"default_label":"standard","default_multiplier":1,"rules":[{"label":"peak","start_time":"09:00","end_time":"12:00","multiplier":2}]}`

func newChannelModelPricingTimePricingRepo(t *testing.T) (*channelRepository, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return &channelRepository{db: db}, mock
}

func modelPricingTimePricingRow(timePricing any) *sqlmock.Rows {
	return sqlmock.NewRows(channelModelPricingTimePricingColumns).AddRow(
		int64(11), int64(7), 3, "openai", `["gpt-5"]`, service.BillingModeToken,
		nil, nil, nil, nil, nil, nil, nil, `{"high":1.5}`, nil, nil, nil, timePricing,
		time.Date(2026, 8, 17, 0, 0, 0, 0, time.UTC), time.Date(2026, 8, 17, 1, 0, 0, 0, time.UTC),
	)
}

func expectEmptyModelPricingIntervals(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`SELECT id, pricing_id, min_tokens, max_tokens, tier_label`).
		WithArgs(sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
}

func expectEmptyModelSelfCheckConfig(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`SELECT channel_id, model, enabled`).
		WithArgs(sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"channel_id", "model", "enabled"}))
}

func validChannelModelTimePricingForRepoTest() *service.TimePricing {
	defaultMultiplier := 1.0
	return &service.TimePricing{
		Enabled:           true,
		Timezone:          "Asia/Shanghai",
		WeekdaysOnly:      true,
		DefaultLabel:      "standard",
		DefaultMultiplier: &defaultMultiplier,
		Rules: []service.TimePricingRule{{
			Label: "peak", StartTime: "09:00", EndTime: "12:00", Multiplier: 2,
		}},
	}
}

func TestChannelModelPricingTimePricingListRoundTrip(t *testing.T) {
	repo, mock := newChannelModelPricingTimePricingRepo(t)
	mock.ExpectQuery(`(?s)SELECT .*sort_order, platform, models.*reasoning_effort_multipliers.*per_request_price, time_pricing, created_at, updated_at.*FROM channel_model_pricing.*channel_id = \$1`).
		WithArgs(int64(7)).
		WillReturnRows(modelPricingTimePricingRow(channelModelPricingTimePricingJSON))
	expectEmptyModelPricingIntervals(mock)
	expectEmptyModelSelfCheckConfig(mock)

	pricing, err := repo.ListModelPricing(context.Background(), 7)
	require.NoError(t, err)
	require.Len(t, pricing, 1)
	require.Equal(t, 3, pricing[0].SortOrder)
	require.Equal(t, map[string]float64{"high": 1.5}, pricing[0].ReasoningEffortMultipliers)
	require.NotNil(t, pricing[0].TimePricing)
	require.True(t, pricing[0].TimePricing.Enabled)
	require.Equal(t, "Asia/Shanghai", pricing[0].TimePricing.Timezone)
	require.True(t, pricing[0].TimePricing.WeekdaysOnly)
	require.Equal(t, "standard", pricing[0].TimePricing.DefaultLabel)
	require.NotNil(t, pricing[0].TimePricing.DefaultMultiplier)
	require.Equal(t, 1.0, *pricing[0].TimePricing.DefaultMultiplier)
	require.Len(t, pricing[0].TimePricing.Rules, 1)
	require.Equal(t, "peak", pricing[0].TimePricing.Rules[0].Label)
	require.Equal(t, 2.0, pricing[0].TimePricing.Rules[0].Multiplier)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestChannelModelPricingTimePricingListEmptyAndMalformed(t *testing.T) {
	t.Run("empty JSON maps to nil", func(t *testing.T) {
		repo, mock := newChannelModelPricingTimePricingRepo(t)
		mock.ExpectQuery(`(?s)SELECT .*per_request_price, time_pricing, created_at, updated_at.*FROM channel_model_pricing.*channel_id = \$1`).
			WithArgs(int64(7)).
			WillReturnRows(modelPricingTimePricingRow(`{}`))
		expectEmptyModelPricingIntervals(mock)
		expectEmptyModelSelfCheckConfig(mock)

		pricing, err := repo.ListModelPricing(context.Background(), 7)
		require.NoError(t, err)
		require.Len(t, pricing, 1)
		require.Nil(t, pricing[0].TimePricing)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("malformed JSON returns repository error", func(t *testing.T) {
		repo, mock := newChannelModelPricingTimePricingRepo(t)
		mock.ExpectQuery(`(?s)SELECT .*per_request_price, time_pricing, created_at, updated_at.*FROM channel_model_pricing.*channel_id = \$1`).
			WithArgs(int64(7)).
			WillReturnRows(modelPricingTimePricingRow(`{"timezone":`))

		_, err := repo.ListModelPricing(context.Background(), 7)
		require.Error(t, err)
		require.True(t, strings.Contains(err.Error(), "unmarshal time pricing"), "unexpected error: %v", err)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestChannelModelPricingTimePricingCreateAndUpdateRoundTrip(t *testing.T) {
	pricing := &service.ChannelModelPricing{
		ID:                         11,
		ChannelID:                  7,
		SortOrder:                  3,
		Platform:                   "openai",
		Models:                     []string{"gpt-5"},
		ReasoningEffortMultipliers: map[string]float64{"high": 1.5},
		TimePricing:                validChannelModelTimePricingForRepoTest(),
	}

	t.Run("create writes JSON", func(t *testing.T) {
		repo, mock := newChannelModelPricingTimePricingRepo(t)
		mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO channel_model_pricing (channel_id, sort_order, platform, models, billing_mode, input_price, output_price, cache_write_price, cache_write_1h_price, cache_read_price, fast_multiplier, flex_multiplier, reasoning_effort_multipliers, image_input_price, image_output_price, per_request_price, time_pricing)")).
			WithArgs(
				int64(7), 3, "openai", []byte(`["gpt-5"]`), service.BillingModeToken,
				nil, nil, nil, nil, nil, nil, nil, `{"high":1.5}`, nil, nil, nil, []byte(channelModelPricingTimePricingJSON),
			).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(int64(11), time.Time{}, time.Time{}))

		require.NoError(t, repo.CreateModelPricing(context.Background(), pricing))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("update writes JSON and entry ID", func(t *testing.T) {
		repo, mock := newChannelModelPricingTimePricingRepo(t)
		mock.ExpectExec(`(?s)UPDATE channel_model_pricing.*reasoning_effort_multipliers = \$10.*platform = \$14, sort_order = \$15, time_pricing = \$16.*WHERE id = \$17`).
			WithArgs(
				[]byte(`["gpt-5"]`), service.BillingModeToken,
				nil, nil, nil, nil, nil, nil, nil, `{"high":1.5}`, nil, nil, nil, "openai", 3, []byte(channelModelPricingTimePricingJSON), int64(11),
			).
			WillReturnResult(sqlmock.NewResult(0, 1))

		require.NoError(t, repo.UpdateModelPricing(context.Background(), pricing))
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestChannelModelPricingTimePricingCreateAndUpdateWriteEmptyJSONWhenDisabled(t *testing.T) {
	newPricing := func() *service.ChannelModelPricing {
		return &service.ChannelModelPricing{
			ID:        11,
			ChannelID: 7,
			SortOrder: 3,
			Platform:  "openai",
			Models:    []string{"gpt-5"},
		}
	}

	t.Run("create writes empty JSON", func(t *testing.T) {
		repo, mock := newChannelModelPricingTimePricingRepo(t)
		mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO channel_model_pricing (channel_id, sort_order, platform, models, billing_mode, input_price, output_price, cache_write_price, cache_write_1h_price, cache_read_price, fast_multiplier, flex_multiplier, reasoning_effort_multipliers, image_input_price, image_output_price, per_request_price, time_pricing)")).
			WithArgs(
				int64(7), 3, "openai", []byte(`["gpt-5"]`), service.BillingModeToken,
				nil, nil, nil, nil, nil, nil, nil, "{}", nil, nil, nil, []byte(`{}`),
			).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(int64(11), time.Time{}, time.Time{}))

		require.NoError(t, repo.CreateModelPricing(context.Background(), newPricing()))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("update writes empty JSON", func(t *testing.T) {
		repo, mock := newChannelModelPricingTimePricingRepo(t)
		mock.ExpectExec(`(?s)UPDATE channel_model_pricing.*reasoning_effort_multipliers = \$10.*platform = \$14, sort_order = \$15, time_pricing = \$16.*WHERE id = \$17`).
			WithArgs(
				[]byte(`["gpt-5"]`), service.BillingModeToken,
				nil, nil, nil, nil, nil, nil, nil, "{}", nil, nil, nil, "openai", 3, []byte(`{}`), int64(11),
			).
			WillReturnResult(sqlmock.NewResult(0, 1))

		require.NoError(t, repo.UpdateModelPricing(context.Background(), newPricing()))
		require.NoError(t, mock.ExpectationsWereMet())
	})
}
