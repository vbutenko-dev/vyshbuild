package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"vyshbuild/internal/analyze"
)

func main() {
	addr := flag.String("addr", ":8082", "HTTP listen address")
	dir := flag.String("dir", "data/reports", "report directory")
	storeURL := flag.String("store-url", "http://localhost:8081", "Store URL")
	flag.Parse()

	handler, err := analyze.NewHandler(*dir, *storeURL)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("Analyze listens on %s, Store: %s", *addr, *storeURL)
	log.Fatal(server.ListenAndServe())
}
