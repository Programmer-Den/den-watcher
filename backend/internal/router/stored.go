package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

// Mesh is a main router whose AiMesh nodes are known: an ASUSReader, or a
// Stored ASUS router.
type Mesh interface {
	MeshNodes() ([]MeshNode, time.Time)
	Radios() []string
	Node(mac, address string) *NodeReader
	LoginRefused() bool
}

// storedStale is how old the reading the router add-on last wrote may be:
// past it the add-on counts as stopped, and the router as not read.
const storedStale = 2 * time.Minute

// StoredDir is ROUTERS_DIR, the folder the router add-on (den-watcher-router)
// writes each router's readings to; empty when den-watcher reads the routers
// itself. With it, den-watcher holds no router password: the add-on, in a
// process of its own, does.
func StoredDir() string {
	return strings.TrimSpace(os.Getenv("ROUTERS_DIR"))
}

// stored is the file of one router in the add-on's folder.
type stored struct {
	// Time is when the add-on read the router.
	Time time.Time `json:"time"`
	// Snapshot is the router's usage, or Error why it could not be read.
	Snapshot *metrics.Snapshot `json:"snapshot,omitempty"`
	Error    string            `json:"error,omitempty"`
	// LoginRefused is set when Error is metrics.ErrLoginRefused.
	LoginRefused bool `json:"loginRefused,omitempty"`
	// Mesh, MeshAt and Radios are what MeshNodes and Radios return, for an
	// ASUS router.
	Mesh   []MeshNode `json:"mesh,omitempty"`
	MeshAt time.Time  `json:"meshAt,omitzero"`
	Radios []string   `json:"radios,omitempty"`
}

// storedFile is the file of the router with id in dir.
func storedFile(dir, id string) string {
	return filepath.Join(dir, id+".json")
}

// Store reads the router with reader, as the router add-on does, and writes
// what it read to its file in dir, for a Stored of the same id to read. The
// file is replaced at once, so a reader never sees half of it.
func Store(ctx context.Context, dir, id string, reader Reader, now time.Time) error {
	s := stored{Time: now.UTC()}
	snapshot, err := reader.Collect(ctx)
	if err != nil {
		s.Error, s.LoginRefused = err.Error(), errors.Is(err, metrics.ErrLoginRefused)
	} else {
		s.Snapshot = &snapshot
	}
	if mesh := MeshOf(reader); mesh != nil {
		s.Mesh, s.MeshAt = mesh.MeshNodes()
		s.Radios = mesh.Radios()
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+id+"-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), storedFile(dir, id))
}

// Stored is a router as the router add-on last wrote it to its folder (see
// Store). It reads the router's usage, and an ASUS router's AiMesh nodes,
// without its password.
type Stored struct {
	path string
	// now is time.Now, but for the tests.
	now func() time.Time

	mu      sync.Mutex
	modTime time.Time
	last    stored
}

// NewStored returns the router with id in the add-on's folder dir.
func NewStored(dir, id string) *Stored {
	return &Stored{path: storedFile(dir, id), now: time.Now}
}

// read returns what the add-on last wrote, read again only once the file
// changed.
func (s *Stored) read() (stored, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	info, err := os.Stat(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return stored{}, errors.New("the router add-on (den-watcher-router) has not read the router yet")
		}
		return stored{}, err
	}
	if info.ModTime().Equal(s.modTime) {
		return s.last, nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return stored{}, err
	}
	var last stored
	if err := json.Unmarshal(data, &last); err != nil {
		return stored{}, fmt.Errorf("the router add-on's file %s: %w", s.path, err)
	}
	s.last, s.modTime = last, info.ModTime()
	return last, nil
}

// storedRefusal is a metrics.ErrLoginRefused with the reason the add-on wrote.
type storedRefusal string

func (r storedRefusal) Error() string { return string(r) }
func (r storedRefusal) Unwrap() error { return metrics.ErrLoginRefused }

// Collect returns the usage the add-on last read, and fails as the add-on's
// read did, or when it has not read the router lately.
func (s *Stored) Collect(context.Context) (metrics.Snapshot, error) {
	last, err := s.read()
	if err != nil {
		return metrics.Snapshot{}, err
	}
	if s.now().Sub(last.Time) > storedStale {
		return metrics.Snapshot{}, fmt.Errorf("the router add-on (den-watcher-router) has not read the router since %s", last.Time.Format(time.RFC3339))
	}
	if last.LoginRefused {
		return metrics.Snapshot{}, storedRefusal(last.Error)
	}
	if last.Error != "" {
		return metrics.Snapshot{}, errors.New(last.Error)
	}
	if last.Snapshot == nil {
		return metrics.Snapshot{}, errors.New("the router add-on wrote no reading")
	}
	return *last.Snapshot, nil
}

// MeshNodes returns the AiMesh nodes as the add-on last wrote them, and when
// the main router told them.
func (s *Stored) MeshNodes() ([]MeshNode, time.Time) {
	last, err := s.read()
	if err != nil {
		return nil, time.Time{}
	}
	return slices.Clone(last.Mesh), last.MeshAt
}

// Radios returns the main router's own access points as the add-on last
// wrote them.
func (s *Stored) Radios() []string {
	last, err := s.read()
	if err != nil {
		return nil
	}
	return slices.Clone(last.Radios)
}

// Node returns the reader of the AiMesh node with the hardware address mac;
// address is the node's own.
func (s *Stored) Node(mac, address string) *NodeReader {
	return newNodeReader(s, mac, address)
}

// LoginRefused reports whether the add-on could not log in to the router the
// last time it read it, which was lately.
func (s *Stored) LoginRefused() bool {
	last, err := s.read()
	return err == nil && last.LoginRefused && s.now().Sub(last.Time) <= storedStale
}
