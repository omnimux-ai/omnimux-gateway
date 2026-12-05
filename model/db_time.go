package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
)

// GetDBTimestamp returns a UNIX timestamp from database time.
// Falls back to application time on error.
func GetDBTimestamp() int64 {
	ts, err := ReadDBTimestamp()
	if err != nil {
		return common.GetTimestamp()
	}
	return ts
}

// ReadDBTimestamp returns database time or an error for callers that compare observations across nodes.
func ReadDBTimestamp() (int64, error) {
	var ts int64
	var err error
	switch {
	case common.UsingMainDatabase(common.DatabaseTypePostgreSQL):
		err = DB.Raw("SELECT EXTRACT(EPOCH FROM NOW())::bigint").Scan(&ts).Error
	case common.UsingMainDatabase(common.DatabaseTypeSQLite):
		err = DB.Raw("SELECT strftime('%s','now')").Scan(&ts).Error
	default:
		err = DB.Raw("SELECT UNIX_TIMESTAMP()").Scan(&ts).Error
	}
	if err != nil {
		return 0, err
	}
	if ts <= 0 {
		return 0, errors.New("database returned an invalid timestamp")
	}
	return ts, nil
}
