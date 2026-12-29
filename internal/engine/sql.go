package engine

import (
	"database/sql"

	_ "modernc.org/sqlite"
)

func sqlOpen(address string) (*sql.DB, error) { return sql.Open("sqlite", address) }
