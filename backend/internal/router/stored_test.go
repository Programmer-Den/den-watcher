package router

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

// fakeMesh is an ASUS-like reader with a fixed reading and AiMesh nodes.
type fakeMesh struct {
	snapshot metrics.Snapshot
	err      error
	nodes    []MeshNode
	at       time.Time
}

func (f *fakeMesh) Collect(context.Context) (metrics.Snapshot, error) { return f.snapshot, f.err }

func TestStoredReadsWhatStoreWrote(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	reader := &fakeMesh{snapshot: metrics.Snapshot{Name: "router"}}
	if err := Store(t.Context(), dir, "home", reader, now); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 || entries[0].Name() != "home.json" {
		t.Errorf("the folder holds %v, want only home.json", entries)
	}
	stored := NewStored(dir, "home")
	stored.now = func() time.Time { return now.Add(time.Minute) }
	snapshot, err := stored.Collect(t.Context())
	if err != nil || snapshot.Name != "router" {
		t.Errorf("Collect() = %+v, %v", snapshot, err)
	}

	// Too old: the add-on has stopped.
	stored.now = func() time.Time { return now.Add(storedStale + time.Second) }
	if _, err := stored.Collect(t.Context()); err == nil || !strings.Contains(err.Error(), "has not read the router since") {
		t.Errorf("an old reading: %v", err)
	}

	// The add-on's own failure comes through.
	reader.err = errors.New("the router refused the login")
	if err := Store(t.Context(), dir, "home", reader, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// A new file must be noticed even within the same modification time.
	stored.modTime = time.Time{}
	if _, err := stored.Collect(t.Context()); err == nil || err.Error() != "the router refused the login" {
		t.Errorf("a failed reading: %v", err)
	}
}

func TestStoredTellsARefusedLogin(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	reader := &fakeMesh{err: errASUSLogin}
	if err := Store(t.Context(), dir, "home", reader, now); err != nil {
		t.Fatal(err)
	}
	stored := NewStored(dir, "home")
	if _, err := stored.Collect(t.Context()); !errors.Is(err, metrics.ErrLoginRefused) || err.Error() != errASUSLogin.Error() || !stored.LoginRefused() {
		t.Errorf("a refused login: %v, want %v", err, errASUSLogin)
	}

	// Nothing is known of the nodes then but whether they answer a ping.
	node := stored.Node("AA:00:00:00:00:02", "192.168.1.2")
	node.answering = &fakeMesh{}
	if _, err := node.Collect(t.Context()); !errors.Is(err, metrics.ErrLoginRefused) {
		t.Errorf("a node that answers: %v, want %v", err, metrics.ErrLoginRefused)
	}
	node.answering = &fakeMesh{err: errors.New("no answer")}
	if _, err := node.Collect(t.Context()); err == nil || errors.Is(err, metrics.ErrLoginRefused) {
		t.Errorf("a node that is off: %v", err)
	}

	// The node's address is the one the main router told last, also once the
	// add-on forgot its list.
	if node.pinging([]MeshNode{{MAC: "AA:00:00:00:00:02", IP: "192.168.1.2"}}) != node.answering {
		t.Error("the same address got another reader")
	}
	node.pinging([]MeshNode{{MAC: "AA:00:00:00:00:03", IP: "192.168.1.3"}, {MAC: "AA:00:00:00:00:02", IP: "192.168.1.7"}})
	node.pinging(nil)
	if _, fake := node.answering.(*fakeMesh); fake || node.address != "192.168.1.7" {
		t.Errorf("the node is pinged at %s, want its new address", node.address)
	}

	stored.now = func() time.Time { return now.Add(storedStale + time.Second) }
	if stored.LoginRefused() {
		t.Error("LoginRefused() = true long after the add-on stopped")
	}
}

func TestStoredWithoutTheAddOn(t *testing.T) {
	if _, err := NewStored(t.TempDir(), "home").Collect(t.Context()); err == nil || !strings.Contains(err.Error(), "den-watcher-router") {
		t.Errorf("without a file: %v, want an error naming the add-on", err)
	}
}

func TestStoredMeshNodes(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	reader := &meshReader{fakeMesh{nodes: []MeshNode{
		{MAC: "AA:00:00:00:00:02", Name: "Upstairs", Online: true, Clients: 3},
		{MAC: "AA:00:00:00:00:03", Name: "Garden"},
	}, at: now}}
	if err := Store(t.Context(), dir, "home", reader, now); err != nil {
		t.Fatal(err)
	}
	stored := NewStored(dir, "home")
	nodes, at := stored.MeshNodes()
	if len(nodes) != 2 || !at.Equal(now) || nodes[0].Clients != 3 {
		t.Errorf("MeshNodes() = %+v, %v", nodes, at)
	}
	if radios := stored.Radios(); len(radios) != 1 || radios[0] != "AA:00:00:00:00:01" {
		t.Errorf("Radios() = %v", radios)
	}
	snapshot, err := stored.Node("aa:00:00:00:00:02", "").Collect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if clients := extraItem(snapshot, "aimesh-node", "clients"); clients == nil || *clients.Value != 3 {
		t.Errorf("clients of the node %+v", clients)
	}
	if _, err := stored.Node("AA:00:00:00:00:03", "").Collect(t.Context()); !errors.Is(err, errNodeOffline) {
		t.Errorf("a node that is offline: %v", err)
	}
	if MeshOf(stored) != nil {
		t.Error("MeshOf takes a Stored router for an ASUS reader")
	}
}

// meshReader is a fakeMesh that MeshOf takes for a mesh: Store asks MeshOf,
// which knows only ASUSReader, so the test swaps it in.
type meshReader struct{ fakeMesh }

func (m *meshReader) MeshNodes() ([]MeshNode, time.Time) { return m.nodes, m.at }
func (m *meshReader) Radios() []string                   { return []string{"AA:00:00:00:00:01"} }
func (m *meshReader) Node(mac, address string) *NodeReader {
	return newNodeReader(m, mac, address)
}
func (m *meshReader) LoginRefused() bool { return false }
