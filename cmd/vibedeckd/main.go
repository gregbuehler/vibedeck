package main

import (
	"embed"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/gregbuehler/vibedeckd/internal/server"
)

//go:embed web/*
var web embed.FS

func main() {
	configPath := flag.String("config", "./data/config.json", "path to JSON configuration")
	listen := flag.String("listen", "127.0.0.1:8717", "HTTP listen address (keep loopback unless protected by a reverse proxy)")
	tokenFile := flag.String("token-file", "", "path to bearer token; required for a non-loopback listen address")
	flag.Parse()

	static, err := fs.Sub(web, "web")
	if err != nil {
		log.Fatal(err)
	}
	token := ""
	if *tokenFile != "" {
		contents, err := os.ReadFile(*tokenFile)
		if err != nil {
			log.Fatal(err)
		}
		token = strings.TrimSpace(string(contents))
	}
	if !server.IsLoopback(*listen) && token == "" {
		log.Fatal("a non-loopback listen address requires -token-file")
	}
	h, err := server.New(*configPath, static, token)
	if err != nil {
		log.Fatal(err)
	}
	h.StartPlugins()
	log.Printf("vibedeckd listening on http://%s", *listen)
	if err := http.ListenAndServe(*listen, h); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
