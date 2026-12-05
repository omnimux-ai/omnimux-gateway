package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// GetDBTimestamp returns a UNIX timestamp from database time.
// Falls back to application time on error.
func GetDBTimestamp() int64 {
	ts, err := readDBTimestamp(DB, false)
	if err != nil {
		return common.GetTimestamp()
	}
	return ts
}

// ReadDBTimestamp reads epoch seconds from the database connection, including
// when called inside a transaction that has just acquired a row lock.
func ReadDBTimestamp(db *gorm.DB) (int64, error) {
	return readDBTimestamp(db, true)
}

func readDBTimestamp(db *gorm.DB, realtime bool) (int64, error) {
	query := "SELECT UNIX_TIMESTAMP()"
	switch {
	case common.UsingMainDatabase(common.DatabaseTypePostgreSQL):
		query = "SELECT EXTRACT(EPOCH FROM NOW())::bigint"
		if realtime {
			query = "SELECT FLOOR(EXTRACT(EPOCH FROM clock_timestamp()))::bigint"
		}
	case common.UsingMainDatabase(common.DatabaseTypeSQLite):
		query = "SELECT strftime('%s','now')"
	}
	var ts int64
	if err := db.Raw(query).Scan(&ts).Error; err != nil {
		return 0, err
	}
	if ts <= 0 {
		return 0, errors.New("database returned an invalid timestamp")
	}
	return ts, nil
}
