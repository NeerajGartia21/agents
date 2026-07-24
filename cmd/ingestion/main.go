// Command ingestion runs the log ingestion service + metrics dashboard.
package main

import (
	"log"
	"net/http"
	"os"

	"inference/internal/ingestion"
	"inference/internal/util"
)

func main() {
	// Load .env (if present) before reading config. Real env vars take precedence.
	_ = util.LoadEnv(".env")

	port := os.Getenv("PORT")
	if port == "" {
		port = "8001"
	}
	store, err := ingestion.OpenStore()
	if err != nil {
		log.Fatalf("failed to open database: %v", err)
	}
	srv := ingestion.NewServer(store)
	log.Printf("ingestion listening on :%s", port)
	if err := http.ListenAndServe(":"+port, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}
