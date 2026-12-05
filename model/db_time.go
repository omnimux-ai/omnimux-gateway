package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm/clause"
)

// GetDBTimestamp returns a UNIX timestamp from database time.
// Falls back to application time on error.
func GetDBTimestamp() int64 {
	ts, err := readDBTimestamp(dbTimestampExpression(false))
	if err != nil {
		return common.GetTimestamp()
	}
	return ts
}

// ReadDBTimestamp returns database time or an error for callers that compare observations across nodes.
func ReadDBTimestamp() (int64, error) {
	return readDBTimestamp(DBTimestampExpression())
}

func readDBTimestamp(expression clause.Expr) (int64, error) {
	var ts int64
	if err := DB.Raw("SELECT ?", expression).Scan(&ts).Error; err != nil {
		return 0, err
	}
	if ts <= 0 {
		return 0, errors.New("database returned an invalid timestamp")
	}
	return ts, nil
}

// DBTimestampExpression reads the database clock when the expression executes,
// including when an update started waiting before a newer row was committed.
func DBTimestampExpression() clause.Expr {
	return dbTimestampExpression(true)
}

func dbTimestampExpression(realtime bool) clause.Expr {
	switch {
	case common.UsingMainDatabase(common.DatabaseTypePostgreSQL):
		if realtime {
			return clause.Expr{SQL: "FLOOR(EXTRACT(EPOCH FROM clock_timestamp()))::bigint"}
		}
		return clause.Expr{SQL: "EXTRACT(EPOCH FROM NOW())::bigint"}
	case common.UsingMainDatabase(common.DatabaseTypeSQLite):
		return clause.Expr{SQL: "CAST(strftime('%s','now') AS INTEGER)"}
	default:
		if realtime {
			return clause.Expr{SQL: "UNIX_TIMESTAMP(SYSDATE())"}
		}
		return clause.Expr{SQL: "UNIX_TIMESTAMP()"}
	}
}
