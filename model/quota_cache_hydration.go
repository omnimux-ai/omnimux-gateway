package model

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// A cold quota snapshot must reach Redis while settlement is still unable to
// update the SQL row. Otherwise an older snapshot can start a new Redis
// generation after settlement has selected a generation to update.
const quotaCacheHydrationTimeout = 500 * time.Millisecond

func withQuotaCacheHydrationLock(row any, id int, publish func(context.Context, *gorm.DB) error) error {
	deadline := time.Now().Add(quotaCacheHydrationTimeout)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSQLiteQuotaCacheRow(tx, row, id); err != nil {
			return err
		}
		// Leave time to finish the read transaction if only Redis stalls.
		// The SQL read still uses the transaction's full deadline.
		cacheCtx, cancelFill := context.WithDeadline(ctx, deadline.Add(-100*time.Millisecond))
		defer cancelFill()
		return publish(cacheCtx, lockForUpdate(tx))
	})
}

// For SQLite, obtain the writer lock even with a custom DSN using deferred
// transactions. Callers identify a valid row before taking this lock.
func lockSQLiteQuotaCacheRow(tx *gorm.DB, row any, id int) error {
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return nil
	}
	return tx.Model(row).Where("id = ? AND 1 = 0", id).UpdateColumn("status", gorm.Expr("status")).Error
}

// Keep a fill and its hash in one Redis cluster slot.
func quotaFillPermitKey(cacheKey string) string {
	return "quota:fill:{" + cacheKey + "}"
}

// A timed-out EVAL may still run after SQL releases the row lock. Issue a
// single-use permit while locked. A settlement can then cancel an outstanding
// fill even when the hash is still absent.
func evalCacheFill(ctx context.Context, includeQuota bool, script string, keys []string, args ...any) (int, error) {
	if includeQuota && !common.BatchUpdateEnabled {
		permitKey := quotaFillPermitKey(keys[0])
		permit := common.GetUUID()
		if err := common.RDB.Set(ctx, permitKey, permit, quotaCacheHydrationTimeout).Err(); err != nil {
			return 0, err
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		keys = append(keys, permitKey)
		args = append(args, permit)
		script = `
if redis.call('GET', KEYS[#KEYS]) ~= ARGV[#ARGV] then
  return 0
end
redis.call('DEL', KEYS[#KEYS])
` + script
	}
	return common.RDB.Eval(ctx, script, keys, args...).Int()
}
