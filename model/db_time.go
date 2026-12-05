package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm/clause"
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
	if err := DB.Raw("SELECT ?", DBTimestampExpression()).Scan(&ts).Error; err != nil {
		return 0, err
	}
	if ts <= 0 {
		return 0, errors.New("database returned an invalid timestamp")
	}
	return ts, nil
}

// DBTimestampExpression returns the database's current UNIX time as a SQL expression.
func DBTimestampExpression() clause.Expr {
	switch {
	case common.UsingMainDatabase(common.DatabaseTypePostgreSQL):
		return clause.Expr{SQL: "EXTRACT(EPOCH FROM NOW())::bigint"}
	case common.UsingMainDatabase(common.DatabaseTypeSQLite):
		return clause.Expr{SQL: "CAST(strftime('%s','now') AS INTEGER)"}
	default:
		return clause.Expr{SQL: "UNIX_TIMESTAMP()"}
	}
}
