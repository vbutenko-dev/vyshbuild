package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"vyshbuild/internal/store"
)

func main() {
	addr := flag.String("addr", ":8081", "HTTP listen address")
	dir := flag.String("dir", "data/artifacts", "artifact directory")
	flag.Parse()

	handler, err := store.NewHandler(*dir)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("Store listens on %s, artifact directory: %s", *addr, *dir)
	log.Fatal(server.ListenAndServe())
}
