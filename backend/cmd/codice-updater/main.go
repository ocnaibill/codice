// codice-updater replaces the containers of an instance with the ones of a new version (DEC-204; see internal/updater).
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/ocnaibill/codice/backend/internal/updater"
	"github.com/ocnaibill/codice/backend/internal/updates"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	exchange := updates.Exchange{Dir: os.Getenv("CODICE_UPDATES_DIR")}
	if exchange.Dir == "" {
		log.Fatal("CODICE_UPDATES_DIR is not set")
	}
	state := os.Getenv("CODICE_UPDATER_STATE")
	if state == "" {
		log.Fatal("CODICE_UPDATER_STATE is not set")
	}
	docker := updater.CLI{}
	url := os.Getenv("CODICE_UPDATE_URL")
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	if command == "serve" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer stop()
		host, _ := os.Hostname()
		log.Println("waiting for updates")
		updater.Server{Docker: docker, Exchange: exchange, State: state, Self: host, UpdateURL: url}.Loop(ctx)
		return
	}
	// Only `serve` starts these: they say which instance they are about by the container that did.
	in, err := updater.InstallOf(context.Background(), docker, os.Getenv("CODICE_UPDATER_OF"))
	if err != nil {
		log.Fatal(err)
	}
	r := &updater.Runner{Install: in, Docker: docker, Exchange: exchange, State: state, Source: updates.Source{URL: url}}
	switch {
	case command == "run" && len(os.Args) == 4:
		r.Update(context.Background(), os.Args[2], os.Args[3])
	case command == "recover":
		r.Recover(context.Background())
	default:
		log.Fatal("usage: codice-updater serve | run ID VERSION | recover")
	}
}
