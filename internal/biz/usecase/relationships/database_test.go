package relationships

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/project-kessel/inventory-api/internal/biz/model"
	"github.com/project-kessel/inventory-api/internal/data"
	"github.com/project-kessel/inventory-api/internal/metricscollector"
	"github.com/project-kessel/inventory-api/internal/storage"
	"github.com/project-kessel/inventory-api/internal/testutil"
	"gorm.io/gorm"
)

func withResourceRepository() harnessOption {
	return func(c *harnessConfig) { c.withResourceRepository = true }
}

func withRemoveResourceRepository() removeHarnessOption {
	return func(c *removeHarnessConfig) { c.withResourceRepository = true }
}

func TestHarness_WithoutDatabase(t *testing.T) {
	t.Setenv("TEST_DB", "invalid-unused-database")

	t.Run("add", func(t *testing.T) {
		h := newTestHarness(t, withMeta(true))
		require.NotNil(t, h.usecase)
		require.Nil(t, h.resourceRepo)

		err := h.usecase.AddResourceRelationships(h.ctx, addCommand(t, "root", nil, nil))
		require.Error(t, err)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("remove", func(t *testing.T) {
		h := newRemoveTestHarness(t, withRemoveMeta(true))
		require.NotNil(t, h.usecase)
		require.Nil(t, h.resourceRepo)

		err := h.usecase.RemoveResourceRelationships(h.ctx, removeCommand(t, "root", nil, nil))
		require.Error(t, err)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})
}

// Use a package-level migration function so PostgreSQL tests reuse one migrated
// template while each test receives its own isolated database.
func migrateRelationshipUsecaseDB(db *gorm.DB) error {
	return data.Migrate(db, nil)
}

func newTestResourceRepository(t *testing.T, mc *metricscollector.MetricsCollector) model.ResourceRepository {
	t.Helper()
	db := testutil.NewTestDB(t, &gorm.Config{TranslateError: true}, migrateRelationshipUsecaseDB)
	transactionManager := data.NewGormTransactionManager(mc, 3)
	// Match production's WAL outbox on PostgreSQL; SQLite has no logical WAL.
	publisher := data.SetOutboxPublisher(storage.OutboxModeNone)
	if testutil.UsingPostgres() {
		publisher = data.SetOutboxPublisher(storage.OutboxModeWAL)
	}
	return data.NewResourceRepository(db, transactionManager, publisher)
}
