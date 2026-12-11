//go:build unit

package repository

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestUsageBillingRepositoryApply_APIMartWalletCommitAndReplay(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	const usageID = int64(27)
	createdAt := time.Date(2026, time.November, 25, 10, 0, 0, 0, time.UTC)
	command := newAPIMartWalletBillingCommand()
	repo := &usageBillingRepository{db: db}

	expectAPIMartWalletDebit(mock, command)
	mock.ExpectQuery("INSERT INTO usage_logs").
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(usageID, createdAt))
	mock.ExpectCommit()

	applied, err := repo.Apply(t.Context(), command)
	require.NoError(t, err)
	require.NotNil(t, applied)
	require.True(t, applied.Applied)
	require.True(t, applied.UsageLogPersisted)
	require.Equal(t, usageID, command.UsageLog.ID)
	require.Equal(t, createdAt, command.UsageLog.CreatedAt)
	require.NotEmpty(t, command.RequestFingerprint)

	for _, tc := range []struct {
		name      string
		logExists bool
	}{
		{name: "usage row still exists", logExists: true},
		{name: "usage row missing", logExists: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock.ExpectBegin()
			mock.ExpectQuery("INSERT INTO usage_billing_dedup").
				WithArgs(command.RequestID, command.APIKeyID, command.RequestFingerprint).
				WillReturnError(sql.ErrNoRows)
			mock.ExpectQuery("SELECT request_fingerprint FROM usage_billing_dedup ").
				WithArgs(command.RequestID, command.APIKeyID).
				WillReturnRows(sqlmock.NewRows([]string{"request_fingerprint"}).AddRow(command.RequestFingerprint))
			mock.ExpectQuery(`SELECT EXISTS \(SELECT 1 FROM usage_logs`).
				WithArgs(command.RequestID, command.APIKeyID).
				WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.logExists))
			if tc.logExists {
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}

			replayed, err := repo.Apply(t.Context(), command)
			if tc.logExists {
				require.NoError(t, err)
				require.NotNil(t, replayed)
				require.False(t, replayed.Applied)
				require.True(t, replayed.UsageLogPersisted)
			} else {
				require.ErrorIs(t, err, service.ErrUsageBillingRequestConflict)
				require.Nil(t, replayed)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestUsageBillingRepositoryApply_APIMartWalletRollsBackWhenUsageLogCannotBeInserted(t *testing.T) {
	usageWriteErr := errors.New("usage row write failed")
	for _, tc := range []struct {
		name        string
		insertError error
		expectedErr error
	}{
		{name: "usage insert failure", insertError: usageWriteErr, expectedErr: usageWriteErr},
		{name: "existing usage row without billing claim", insertError: sql.ErrNoRows, expectedErr: service.ErrUsageBillingRequestConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })

			command := newAPIMartWalletBillingCommand()
			repo := &usageBillingRepository{db: db}

			expectAPIMartWalletDebit(mock, command)
			mock.ExpectQuery("INSERT INTO usage_logs").WillReturnError(tc.insertError)
			if errors.Is(tc.insertError, sql.ErrNoRows) {
				createdAt := time.Date(2026, time.November, 25, 10, 0, 0, 0, time.UTC)
				mock.ExpectQuery("SELECT id, created_at FROM usage_logs").
					WithArgs(command.RequestID, command.APIKeyID).
					WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(27, createdAt))
			}
			mock.ExpectRollback()

			result, err := repo.Apply(t.Context(), command)
			require.ErrorIs(t, err, tc.expectedErr)
			require.Nil(t, result)
			require.Zero(t, command.UsageLog.ID)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestUsageBillingRepositoryAPIMartCommittedResultRequiresMatchingChargedTask(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := &usageBillingRepository{db: db}
	const query = `SELECT EXISTS \( SELECT 1 FROM usage_logs WHERE api_key_id = \$1 AND request_id = \$2 AND upstream_request_id = \$3 AND actual_cost > 0 AND \(image_output_tokens > 0 OR \( upstream_model = 'seedream-5-5' AND billing_mode = 'image' AND image_count > 0 \)\) \)`
	for _, test := range []struct {
		taskID    string
		committed bool
	}{
		{taskID: "task_original", committed: true},
		{taskID: "task_different", committed: false},
	} {
		mock.ExpectQuery(query).
			WithArgs(int64(5), "client:request", test.taskID).
			WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(test.committed))
		committed, err := repo.HasCommittedAPIMartImageUsage(t.Context(), 5, "client:request", test.taskID)
		require.NoError(t, err)
		require.Equal(t, test.committed, committed)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

func newAPIMartWalletBillingCommand() *service.UsageBillingCommand {
	usage := &service.UsageLog{
		RequestID:  "apimart:image-task-a",
		APIKeyID:   5,
		UserID:     7,
		AccountID:  9,
		Model:      "gpt-image-2.6-sunburst",
		ActualCost: 0.42,
	}
	return &service.UsageBillingCommand{
		RequestID:             usage.RequestID,
		APIKeyID:              usage.APIKeyID,
		UserID:                usage.UserID,
		AccountID:             usage.AccountID,
		Model:                 usage.Model,
		BalanceCost:           usage.ActualCost,
		UsageLog:              usage,
		RequireAtomicUsageLog: true,
	}
}

func expectAPIMartWalletDebit(mock sqlmock.Sqlmock, command *service.UsageBillingCommand) {
	mock.ExpectBegin()
	mock.ExpectQuery("INSERT INTO usage_billing_dedup").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectQuery("SELECT request_fingerprint FROM usage_billing_dedup_archive").
		WithArgs(command.RequestID, command.APIKeyID).
		WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(conditionalBalanceDeductSQL).
		WithArgs(command.BalanceCost, command.UserID).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(4.58))
}
