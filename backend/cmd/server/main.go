// Command server is the RefratIA HTTP backend: it reads the configuration,
// opens and migrates the database, then serves the routes composed in src/app.
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sync/atomic"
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

	// Load OCR asynchronously so the API and UI can open while the engine starts.
	startup.Next("ocr_warmup")
	startup.Next("routes")
	var ocrReady atomic.Bool
	routes := app.Routes(appDatabase.Gorm, store, settings, ocrReady.Load)
	startup.End()
	// What actually ran, so a profile is never ambiguous about the OCR path.
	profiling.Start(context.Background(), "startup.info").
		Set("ocr_backend", ocr.Backend).Set("tesseract_version", ocr.Version()).
		Set("gomaxprocs", runtime.GOMAXPROCS(0)).Set("num_cpu", runtime.NumCPU()).
		Set("omp_thread_limit", os.Getenv("OMP_THREAD_LIMIT")).Set("go_version", runtime.Version()).End(nil)

	address := ":" + settings.Port
	fmt.Printf("Backend running on http://localhost%s\n", address)
	go func() {
		if err := ocr.WarmUp(); err != nil {
			fmt.Fprintf(os.Stderr, "OCR warm-up failed: %v\n", err)
			return
		}
		ocrReady.Store(true)
		fmt.Println("OCR ready")
	}()
	if err := http.ListenAndServe(address, routes); err != nil {
		panic(err)
	}
}
