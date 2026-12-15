package omsql_test

import (
	"database/sql"

	"github.com/bsm/openmetrics"
	"github.com/bsm/openmetrics/omsql"
)

func ExampleRegister() {
	var db *sql.DB // db, err := sql.Open(...)

	reg := openmetrics.DefaultRegistry()
	if err := omsql.Register(reg, "main", db); err != nil {
		panic(err)
	}
}
