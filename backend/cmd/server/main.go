// Command server is the RefratIA HTTP backend: it reads the configuration,
// opens and migrates the database, then serves the routes composed in src/app.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"time"

	"refratia/backend/src/app"
	"refratia/backend/src/shared/config"
	"refratia/backend/src/shared/database"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/ocr"
	"refratia/backend/src/shared/profiling"
)

func main() {
	settings, err := config.Load()
	if err != nil {
		panic(err)
	}
	startupContext, cancelStartup := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelStartup()

	startup := profiling.StartPhases(context.Background(), "startup")
	startup.Next("db_open")
	appDatabase, err := database.Open(startupContext, settings.Database)
	if err != nil {
		panic(err)
	}
	startup.Next("migrate")
	if err := app.Migrate(appDatabase.Gorm); err != nil {
		panic(fmt.Errorf("migrate postgres schema: %w", err))
	}
	startup.Next("storage")
	store, err := fileStorage.New(startupContext, settings.Storage)
	if err != nil {
		panic(err)
	}

	// Load the OCR engines now, so the first upload does not pay for it.
	startup.Next("ocr_warmup")
	if err := ocr.WarmUp(); err != nil {
		panic(err)
	}
	startup.Next("routes")
	routes := app.Routes(appDatabase.Gorm, store, settings)
	startup.End()
	// What actually ran, so a profile is never ambiguous about the OCR path.
	profiling.Start(context.Background(), "startup.info").
		Set("ocr_backend", ocr.Backend).Set("tesseract_version", ocr.Version()).
		Set("gomaxprocs", runtime.GOMAXPROCS(0)).Set("num_cpu", runtime.NumCPU()).
		Set("omp_thread_limit", os.Getenv("OMP_THREAD_LIMIT")).Set("go_version", runtime.Version()).End(nil)

	address := ":" + settings.Port
	fmt.Printf("Backend running on http://localhost%s\n", address)
	if err := http.ListenAndServe(address, routes); err != nil {
		panic(err)
	}
}
