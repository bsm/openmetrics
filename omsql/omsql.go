// Package omsql exposes database/sql connection pool metrics.
//
// Metric names follow the Prometheus Go client's DBStatsCollector, so
// existing dashboards and alerts work unchanged. One exception:
// go_sql_wait_count_total is go_sql_waits_total here, because names ending
// in _count are reserved for histograms and summaries.
package omsql

import (
	"database/sql"
	"errors"

	"github.com/bsm/openmetrics"
)

type stat struct {
	desc    openmetrics.Desc
	counter bool
	value   func(sql.DBStats) float64
}

var stats = []stat{
	{desc: openmetrics.Desc{Name: "go_sql_max_open_connections", Help: "Maximum number of open connections to the database."},
		value: func(s sql.DBStats) float64 { return float64(s.MaxOpenConnections) }},
	{desc: openmetrics.Desc{Name: "go_sql_open_connections", Help: "The number of established connections, in use and idle."},
		value: func(s sql.DBStats) float64 { return float64(s.OpenConnections) }},
	{desc: openmetrics.Desc{Name: "go_sql_in_use_connections", Help: "The number of connections currently in use."},
		value: func(s sql.DBStats) float64 { return float64(s.InUse) }},
	{desc: openmetrics.Desc{Name: "go_sql_idle_connections", Help: "The number of idle connections."},
		value: func(s sql.DBStats) float64 { return float64(s.Idle) }},
	{desc: openmetrics.Desc{Name: "go_sql_waits", Help: "The total number of connections waited for."},
		counter: true, value: func(s sql.DBStats) float64 { return float64(s.WaitCount) }},
	{desc: openmetrics.Desc{Name: "go_sql_wait_duration", Unit: "seconds", Help: "The total time blocked waiting for a new connection."},
		counter: true, value: func(s sql.DBStats) float64 { return s.WaitDuration.Seconds() }},
	{desc: openmetrics.Desc{Name: "go_sql_max_idle_closed", Help: "The total number of connections closed due to SetMaxIdleConns."},
		counter: true, value: func(s sql.DBStats) float64 { return float64(s.MaxIdleClosed) }},
	{desc: openmetrics.Desc{Name: "go_sql_max_idle_time_closed", Help: "The total number of connections closed due to SetConnMaxIdleTime."},
		counter: true, value: func(s sql.DBStats) float64 { return float64(s.MaxIdleTimeClosed) }},
	{desc: openmetrics.Desc{Name: "go_sql_max_lifetime_closed", Help: "The total number of connections closed due to SetConnMaxLifetime."},
		counter: true, value: func(s sql.DBStats) float64 { return float64(s.MaxLifetimeClosed) }},
}

// Register adds the connection pool metrics of db to reg (the default
// registry if nil), labelled db_name=name. Values are read from db.Stats() on
// every scrape. Call it once per database; registering a second database
// with the same name replaces the first.
func Register(reg *openmetrics.Registry, name string, db *sql.DB) error {
	if reg == nil {
		reg = openmetrics.DefaultRegistry()
	}

	for _, st := range stats {
		desc := st.desc
		desc.Labels = []string{"db_name"}

		fam, err := funcFamily(reg, desc, st.counter)
		if err != nil {
			return err
		}
		value := st.value
		fam.Set(func() float64 { return value(db.Stats()) }, name)
	}
	return nil
}

// funcFamily registers a gauge or counter func family, or returns the one
// that an earlier Register call (for another database) added.
func funcFamily(reg *openmetrics.Registry, desc openmetrics.Desc, counter bool) (openmetrics.FuncFamily, error) {
	add, mt := reg.AddGaugeFunc, openmetrics.GaugeType
	if counter {
		add, mt = reg.AddCounterFunc, openmetrics.CounterType
	}

	fam, err := add(desc)
	if e, ok := errors.AsType[openmetrics.ErrAlreadyRegistered](err); ok {
		if existing, ok := e.Existing.(openmetrics.FuncFamily); ok && existing.Type() == mt {
			return existing, nil
		}
	}
	return fam, err
}
