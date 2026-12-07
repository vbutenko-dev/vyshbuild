package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"vyshbuild/internal/gateway"
)

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	dir := flag.String("dir", "data/submissions", "submission directory")
	store := flag.String("store-url", "http://localhost:8081", "Store URL")
	analyze := flag.String("analyze-url", "http://localhost:8082", "Analyze URL")
	flag.Parse()

	handler, err := gateway.NewHandler(*dir, *store, *analyze)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("Gateway listens on %s", *addr)
	log.Fatal(server.ListenAndServe())
}
