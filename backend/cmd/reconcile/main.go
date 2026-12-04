// Command reconcile is REPORT-ONLY (see package reconcile): it deletes nothing.
// Run against the environment you load; with REFRATIA_NO_DOTENV=1 it never
// reads the developer .env.
package main

import (
	"context"
	"fmt"
	"os"

	"refratia/backend/src/features/persistence/reconcile"
	"refratia/backend/src/shared/config"
	"refratia/backend/src/shared/database"
	"refratia/backend/src/shared/fileStorage"
)

func main() {
	ctx := context.Background()
	settings, err := config.Load()
	check(err)
	db, err := database.Open(ctx, settings.Database)
	check(err)
	defer db.Close()
	store, err := fileStorage.New(ctx, settings.Storage)
	check(err)
	findings, err := reconcile.Run(ctx, db.Gorm, store)
	check(err)
	for _, f := range findings {
		fmt.Printf("%s\t%s\n", f.Kind, f.Detail)
	}
	fmt.Printf("%d finding(s)\n", len(findings))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "reconcile:", err)
		os.Exit(1)
	}
}
