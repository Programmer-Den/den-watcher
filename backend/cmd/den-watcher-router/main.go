// Command den-watcher-router is the router add-on of den-watcher: it reads
// the routers den-watcher shows, with their passwords, and writes what it
// read to a folder den-watcher reads. So den-watcher itself, whose pages can
// be reachable from the internet (the status page and the away port), never
// holds a router's password.
//
// Settings come from environment variables:
//
//	HUB_ROUTERS            the routers, as for den-watcher
//	ROUTER_PASSWORDS_FILE  the file with their passwords, as for den-watcher
//	ROUTERS_DIR            the folder it writes to; den-watcher gets the same
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Programmer-Den/den-watcher/backend/internal/program"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := program.RouterAddOn(ctx)
	stop()
	if err != nil {
		slog.Error("the router add-on stopped", "error", err)
		os.Exit(1)
	}
}
