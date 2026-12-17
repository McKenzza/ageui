package main

import (
	"context"
	"database/sql"
	"os"
	"testing"
)

// Use a connection-local table so a failed assertion cannot affect another test.
func TestHAWorkerFencing(t *testing.T) {
	dsn := os.Getenv("AGEUI_TEST_HA_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("CREATE TEMP TABLE ageui_ha_cluster(cluster TEXT,epoch BIGINT); INSERT INTO ageui_ha_cluster VALUES ('test',2)"); err != nil {
		t.Fatal(err)
	}
	ctx := func(epoch int64) context.Context {
		return context.WithValue(context.Background(), termKey{}, term{cluster: "test", epoch: epoch})
	}
	const update = "UPDATE ageui_ha_cluster SET epoch=3"
	if _, err = workerExec(ctx(1), db, update); err == nil {
		t.Fatal("obsolete term allowed to write")
	}
	if _, err = workerExec(ctx(2), db, update); err != nil {
		t.Fatal(err)
	}
	if _, err = workerExec(ctx(2), db, update); err == nil {
		t.Fatal("old leader retained write access")
	}
}
