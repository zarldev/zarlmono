package library

import (
	"database/sql"
	"errors"
)

// readRows owns a query result until scanning and close errors have both been reported.
func readRows(rows *sql.Rows, scan func(*sql.Rows) error) (err error) {
	defer func() { err = errors.Join(err, rows.Close()) }()
	return scan(rows)
}
