package omsql_test

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bsm/openmetrics"
	"github.com/bsm/openmetrics/omsql"
)

func TestRegister(t *testing.T) {
	main := sql.OpenDB(noConnector{})
	defer func() { _ = main.Close() }()
	main.SetMaxOpenConns(5)

	replica := sql.OpenDB(noConnector{})
	defer func() { _ = replica.Close() }()
	replica.SetMaxOpenConns(3)

	reg := openmetrics.NewConsistentRegistry(time.Now)
	if err := omsql.Register(reg, "main", main); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if err := omsql.Register(reg, "replica", replica); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	var buf bytes.Buffer
	if _, err := reg.WriteTo(&buf); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	for _, line := range []string{
		`go_sql_max_open_connections{db_name="main"} 5`,
		`go_sql_max_open_connections{db_name="replica"} 3`,
		`go_sql_open_connections{db_name="main"} 0`,
		`go_sql_waits_total{db_name="main"} 0`,
		`go_sql_wait_duration_seconds_total{db_name="replica"} 0`,
		`go_sql_max_lifetime_closed_total{db_name="replica"} 0`,
	} {
		if !strings.Contains(buf.String(), line+"\n") {
			t.Errorf("expected output to contain %q, got:\n%s", line, buf.String())
		}
	}
}

// noConnector lets sql.OpenDB work without a driver; Stats needs no
// connection.
type noConnector struct{}

func (noConnector) Connect(context.Context) (driver.Conn, error) { return nil, errors.New("no driver") }
func (noConnector) Driver() driver.Driver                        { return nil }

func TestRegister_conflict(t *testing.T) {
	db := sql.OpenDB(noConnector{})
	defer func() { _ = db.Close() }()

	// The user's own family of the same name, with other labels.
	reg := openmetrics.NewRegistry()
	reg.GaugeFunc(openmetrics.Desc{Name: "go_sql_open_connections", Labels: []string{"pool"}})

	if err := omsql.Register(reg, "main", db); !errors.As(err, new(openmetrics.ErrAlreadyRegistered)) {
		t.Fatalf("expected ErrAlreadyRegistered, got %v", err)
	}
}
