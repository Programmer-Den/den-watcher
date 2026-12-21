package program

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/addons"
	"github.com/Programmer-Den/den-watcher/backend/internal/router"
)

// RouterAddOn reads the routers in HUB_ROUTERS, with their passwords, every
// addons.Interval until ctx is done, and writes each one's readings to
// ROUTERS_DIR, where den-watcher with the same ROUTERS_DIR reads them (see
// router.Stored). So the router passwords stay in this process, which
// answers nobody, and out of den-watcher, which serves its pages.
func RouterAddOn(ctx context.Context) error {
	dir := router.StoredDir()
	if dir == "" {
		return errors.New("set ROUTERS_DIR to the folder den-watcher reads the routers from")
	}
	if info, err := os.Stat(dir); err != nil {
		return fmt.Errorf("the routers folder: %w", err)
	} else if !info.IsDir() {
		return fmt.Errorf("the routers folder %s is not a folder", dir)
	}
	readers, err := routerReaders("")
	if err != nil {
		return err
	}
	if len(readers) == 0 {
		return errors.New("HUB_ROUTERS names no router")
	}
	slog.Info("reading the routers for den-watcher", "folder", dir, "routers", len(readers))
	ticker := time.NewTicker(addons.Interval)
	defer ticker.Stop()
	failing := map[string]bool{}
	for {
		for _, r := range readers {
			err := router.Store(ctx, dir, r.device.ID, r.reader, time.Now())
			switch {
			case err != nil && !failing[r.device.ID]:
				slog.Error("write a router's readings", "router", r.device.Name, "error", err)
			case err == nil && failing[r.device.ID]:
				slog.Info("writing a router's readings works again", "router", r.device.Name)
			}
			failing[r.device.ID] = err != nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
