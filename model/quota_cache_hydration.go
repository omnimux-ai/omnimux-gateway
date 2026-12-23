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
	ctx, cancel := context.WithTimeout(context.Background(), quotaCacheHydrationTimeout)
	defer cancel()
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSQLiteQuotaCacheRow(tx, row, id); err != nil {
			return err
		}
		return publish(ctx, lockForUpdate(tx))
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
