package router

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
	"github.com/Programmer-Den/den-watcher/backend/internal/reach"
)

// asusMeshHook asks the main router of an AiMesh for its nodes. It is asked
// on its own, after the other values, so a firmware without AiMesh, which
// may not know it, still answers those.
const asusMeshHook = "get_cfg_clientlist()"

// asusMeshRetry is how often a router whose last answer had no AiMesh
// nodes, or that does not know the hook, is asked for them again: most
// routers have no mesh, and their web interface runs on a weak CPU (see
// asusInterval). A node added to a mesh of none shows within this time.
const asusMeshRetry = 10 * time.Minute

// meshStale is how old the main router's list of nodes may be before a
// node is no longer known: two readings missed.
const meshStale = 3 * asusInterval

// MeshNode is a router of an ASUS AiMesh other than the main router, as the
// main router reports it.
type MeshNode struct {
	// MAC is the node's hardware address in upper case, which keys it.
	MAC string
	// Name is the name the node was given in the router's settings, or else
	// its model.
	Name     string
	Model    string
	Firmware string
	IP       string
	Online   bool
	// Backhaul is how the node is linked to the mesh: "cable", or the Wi-Fi
	// band, such as "5 GHz"; empty when the router does not tell.
	Backhaul string
	// BackhaulDBm is the signal of a Wi-Fi backhaul, nil for a cable.
	BackhaulDBm *float64
	// Clients is how many clients online are connected to the node.
	Clients int
	// Radios are the hardware addresses of the node's access points, one
	// for each band.
	Radios []string
}

// asusNode is a node in get_cfg_clientlist, with the fields as the
// firmware names them, all of them strings.
type asusNode struct {
	Alias    string `json:"alias"`
	Model    string `json:"model_name"`
	UIModel  string `json:"ui_model_name"`
	Firmware string `json:"fwver"`
	IP       string `json:"ip"`
	MAC      string `json:"mac"`
	Online   string `json:"online"`
	Level    string `json:"level"`
	AP2G     string `json:"ap2g"`
	AP5G     string `json:"ap5g"`
	AP5G1    string `json:"ap5g1"`
	AP6G     string `json:"ap6g"`
	Parent2G string `json:"pap2g"`
	Parent5G string `json:"pap5g"`
	Parent6G string `json:"pap6g"`
	RSSI2G   string `json:"rssi2g"`
	RSSI5G   string `json:"rssi5g"`
	RSSI6G   string `json:"rssi6g"`
}

// MeshNodes returns the nodes of the router's AiMesh as last read, and when;
// none for a router without AiMesh, and a zero time before the first
// reading.
func (a *ASUSReader) MeshNodes() ([]MeshNode, time.Time) {
	a.nodesMu.Lock()
	defer a.nodesMu.Unlock()
	return slices.Clone(a.nodes), a.nodesAt
}

// Radios returns the hardware addresses of the main router's own access
// points in upper case, as its AiMesh list last told them; none for a
// router without AiMesh.
func (a *ASUSReader) Radios() []string {
	a.nodesMu.Lock()
	defer a.nodesMu.Unlock()
	return slices.Clone(a.radios)
}

// readMesh asks the router for its AiMesh nodes and keeps them, with the
// clients counted on each from clients, the get_clientlist of the same
// reading. A router that does not answer it keeps the nodes from before,
// which grow old (see meshStale). One that answered without nodes, or does
// not know the hook, is asked again only after asusMeshRetry; until then
// none is kept as a fresh list. The caller holds mu.
func (a *ASUSReader) readMesh(ctx context.Context, clients map[string]json.RawMessage, now time.Time) {
	if !a.noMeshAt.IsZero() && now.Sub(a.noMeshAt) < asusMeshRetry {
		if a.noNodes {
			a.nodesMu.Lock()
			a.nodesAt = now
			a.nodesMu.Unlock()
		}
		return
	}
	// An answer that is not a list, from a router that had no nodes, says
	// it does not know the hook; a busy one (5xx) or one with nodes is asked
	// again with the next reading.
	unknown := func() {
		a.nodesMu.Lock()
		known := len(a.nodes) > 0
		a.nodesMu.Unlock()
		if !known {
			a.noMeshAt, a.noNodes = now, false
		}
	}
	data, status, err := a.ask(ctx, http.MethodPost, "/appGet.cgi", url.Values{"hook": {asusMeshHook}})
	if err != nil || status >= http.StatusInternalServerError {
		return
	}
	var values map[string]json.RawMessage
	if status != http.StatusOK || json.Unmarshal(trailingComma.ReplaceAll(data, []byte("$1")), &values) != nil {
		unknown()
		return
	}
	nodes, radios, err := parseMesh(values["get_cfg_clientlist"], a.base)
	if err != nil {
		unknown()
		return
	}
	a.noMeshAt, a.noNodes = time.Time{}, false
	if len(nodes) == 0 {
		a.noMeshAt, a.noNodes = now, true
	}
	counts := nodeClients(clients)
	for i := range nodes {
		nodes[i].Clients = counts[nodes[i].MAC]
	}
	a.nodesMu.Lock()
	a.nodes, a.radios, a.nodesAt = nodes, radios, now
	a.nodesMu.Unlock()
}

// parseMesh reads the nodes of get_cfg_clientlist, which some firmware
// wraps in a list of its own, leaving out the main router itself, the node
// of level 0 or at the address base is read at, of which it returns only
// the hardware addresses of its access points.
func parseMesh(raw json.RawMessage, base string) (nodes []MeshNode, radios []string, err error) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, nil, err
	}
	if len(list) == 1 && strings.HasPrefix(strings.TrimSpace(string(list[0])), "[") {
		if err := json.Unmarshal(list[0], &list); err != nil {
			return nil, nil, err
		}
	}
	host := strings.TrimPrefix(base, "http://")
	if h, _, ok := strings.Cut(host, ":"); ok && !strings.HasPrefix(host, "[") {
		host = h
	}
	for _, raw := range list {
		var n asusNode
		if json.Unmarshal(raw, &n) != nil || n.MAC == "" {
			continue
		}
		if n.Level == "0" || n.IP == host {
			radios = n.node().Radios
			continue
		}
		nodes = append(nodes, n.node())
	}
	return nodes, radios, nil
}

// node turns a node of get_cfg_clientlist into a MeshNode.
func (n asusNode) node() MeshNode {
	node := MeshNode{
		MAC:      strings.ToUpper(strings.TrimSpace(n.MAC)),
		Name:     clientName(n.Alias, n.UIModel, n.Model, n.MAC),
		Model:    clientName(n.UIModel, n.Model),
		Firmware: strings.TrimSpace(n.Firmware),
		IP:       strings.TrimSpace(n.IP),
		Online:   n.Online == "1",
	}
	for _, radio := range []string{n.AP2G, n.AP5G, n.AP5G1, n.AP6G} {
		if radio = strings.ToUpper(strings.TrimSpace(radio)); radio != "" && !slices.Contains(node.Radios, radio) {
			node.Radios = append(node.Radios, radio)
		}
	}
	// A node on Wi-Fi tells the access point it is linked to, and its
	// signal, in the band it uses; one on a cable tells none.
	for _, link := range []struct{ band, parent, rssi string }{
		{"6 GHz", n.Parent6G, n.RSSI6G}, {"5 GHz", n.Parent5G, n.RSSI5G}, {"2.4 GHz", n.Parent2G, n.RSSI2G},
	} {
		dBm, err := strconv.ParseFloat(strings.TrimSpace(link.rssi), 64)
		if strings.TrimSpace(link.parent) != "" && err == nil && dBm < 0 && dBm > -120 {
			node.Backhaul, node.BackhaulDBm = link.band, &dBm
			break
		}
	}
	if node.Backhaul == "" && node.Online {
		node.Backhaul = "cable"
	}
	return node
}

// nodeClients counts the clients online in get_clientlist by the node they
// are connected to, by the node's hardware address in upper case.
func nodeClients(list map[string]json.RawMessage) map[string]int {
	counts := map[string]int{}
	for key, raw := range list {
		if key == "maclist" || key == "ClientAPILevel" {
			continue
		}
		var entry struct {
			Online string `json:"isOnline"`
			OnNode string `json:"amesh_isRe"`
			Node   string `json:"amesh_papMac"`
		}
		if json.Unmarshal(raw, &entry) == nil && entry.Online == "1" && entry.OnNode == "1" && entry.Node != "" {
			counts[strings.ToUpper(strings.TrimSpace(entry.Node))]++
		}
	}
	return counts
}

// errNodeOffline is a node its main router reports offline.
var errNodeOffline = errors.New("the main router of the AiMesh reports the node offline")

// NodeReader reads an AiMesh node from what its main router reports about
// it, as a node is not asked itself: whether it is online, how it is linked
// to the mesh and how many clients it has.
type NodeReader struct {
	mesh interface {
		MeshNodes() ([]MeshNode, time.Time)
		LoginRefused() bool
	}
	mac string
	// answering pings the node itself, at address, while the hub cannot log in
	// to the main router, which then tells nothing about it. Both are guarded
	// by mu, as the node may get another address.
	mu        sync.Mutex
	address   string
	answering Reader
}

func newNodeReader(mesh Mesh, mac, address string) *NodeReader {
	return &NodeReader{mesh: mesh, mac: strings.ToUpper(mac), address: address, answering: reach.New(reach.Config{Host: address})}
}

// pinging returns the reader that pings the node, at the address the main
// router last told for it among nodes, or else the one known before.
func (r *NodeReader) pinging(nodes []MeshNode) Reader {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := slices.IndexFunc(nodes, func(n MeshNode) bool { return n.MAC == r.mac })
	if i >= 0 && nodes[i].IP != "" && nodes[i].IP != r.address {
		r.address = nodes[i].IP
		r.answering = reach.New(reach.Config{Host: r.address})
	}
	return r.answering
}

// Node returns the reader of the node with the hardware address mac in the
// AiMesh of the main router a reads; address is the node's own.
func (a *ASUSReader) Node(mac, address string) *NodeReader {
	return newNodeReader(a, mac, address)
}

// LoginRefused reports whether the newest reading could not log in.
func (a *ASUSReader) LoginRefused() bool {
	return a.loginRefused.Load()
}

// Collect returns the node's usage as the main router last reported it. It
// fails while the node is offline, and while the main router was not read
// lately, as then nothing is known but, while the hub cannot log in to it,
// whether the node answers a ping.
func (r *NodeReader) Collect(ctx context.Context) (metrics.Snapshot, error) {
	nodes, at := r.mesh.MeshNodes()
	// Also while it is not needed, as the router add-on may forget its list
	// when it starts again.
	pinging := r.pinging(nodes)
	if at.IsZero() || time.Since(at) > meshStale {
		if r.mesh.LoginRefused() {
			if _, err := pinging.Collect(ctx); err != nil {
				return metrics.Snapshot{}, err
			}
			return metrics.Snapshot{}, metrics.ErrLoginRefused
		}
		return metrics.Snapshot{}, errors.New("the main router of the AiMesh was not read lately")
	}
	i := slices.IndexFunc(nodes, func(n MeshNode) bool { return n.MAC == r.mac })
	if i < 0 {
		return metrics.Snapshot{}, errors.New("the main router of the AiMesh no longer lists the node")
	}
	node := nodes[i]
	if !node.Online {
		return metrics.Snapshot{}, errNodeOffline
	}
	return metrics.Snapshot{Extras: []metrics.Extra{nodeExtra(node)}}, nil
}

// backhaulWords are the words for a node linked by cable in each language.
var backhaulWords = map[string]string{"en": "Cable", "de": "Kabel", "fr": "Câble", "es": "Cable"}

// nodeExtra is the group of what the main router tells about a node.
func nodeExtra(node MeshNode) metrics.Extra {
	clients := float64(node.Clients)
	extra := metrics.Extra{
		ID: "aimesh-node", Title: "AiMesh node", Titles: map[string]string{"de": "AiMesh-Knoten", "fr": "Nœud AiMesh", "es": "Nodo AiMesh"},
		Description: "What the main router of the AiMesh tells about this node: how it is linked to the mesh, how many devices are connected to it, its model and firmware.",
		Descriptions: map[string]string{
			"de": "Was der Hauptrouter des AiMesh über diesen Knoten meldet: wie er mit dem Mesh verbunden ist, wie viele Geräte mit ihm verbunden sind, sein Modell und seine Firmware.",
			"fr": "Ce que le routeur principal de l'AiMesh indique sur ce nœud : comment il est relié au maillage, combien d'appareils y sont connectés, son modèle et son firmware.",
			"es": "Lo que el router principal del AiMesh indica sobre este nodo: cómo está unido a la malla, cuántos dispositivos están conectados a él, su modelo y su firmware.",
		},
		Items: []metrics.ExtraItem{
			{ID: "clients", Label: "Clients", Unit: metrics.UnitNumber, Value: &clients, History: true, Labels: map[string]string{"de": "Geräte", "fr": "Appareils", "es": "Dispositivos"}},
		},
	}
	if node.Backhaul != "" {
		item := metrics.ExtraItem{ID: "backhaul", Label: "Link to the mesh", Unit: metrics.UnitText, Labels: map[string]string{"de": "Verbindung zum Mesh", "fr": "Liaison au maillage", "es": "Enlace a la malla"}}
		if node.Backhaul == "cable" {
			item.Text = backhaulWords["en"]
			item.Texts = map[string]string{"de": backhaulWords["de"], "fr": backhaulWords["fr"], "es": backhaulWords["es"]}
		} else {
			item.Text = "Wi-Fi " + node.Backhaul
			comma := "Wi-Fi " + strings.ReplaceAll(node.Backhaul, ".", ",")
			item.Texts = map[string]string{"de": "WLAN " + strings.ReplaceAll(node.Backhaul, ".", ","), "fr": comma, "es": comma}
		}
		extra.Items = append(extra.Items, item)
	}
	if node.BackhaulDBm != nil {
		extra.Items = append(extra.Items, metrics.ExtraItem{
			ID: "backhaul-signal", Label: "Signal of the link (dBm)", Unit: metrics.UnitNumber, Value: node.BackhaulDBm, History: true,
			Labels: map[string]string{"de": "Signal der Verbindung (dBm)", "fr": "Signal de la liaison (dBm)", "es": "Señal del enlace (dBm)"},
		})
	}
	for _, text := range []metrics.ExtraItem{
		{ID: "model", Label: "Model", Text: node.Model, Labels: map[string]string{"de": "Modell", "fr": "Modèle", "es": "Modelo"}},
		{ID: "firmware", Label: "Firmware", Text: node.Firmware, Labels: map[string]string{"de": "Firmware", "fr": "Firmware", "es": "Firmware"}},
		{ID: "address", Label: "Address", Text: node.IP, Labels: map[string]string{"de": "Adresse", "fr": "Adresse", "es": "Dirección"}},
	} {
		if text.Text != "" {
			text.Unit = metrics.UnitText
			extra.Items = append(extra.Items, text)
		}
	}
	return extra
}

// MeshOf returns the reader of an ASUS router that New returned, whose
// AiMesh nodes it reads; nil for any other router. A Stored router is not
// one: whether it is ASUS is in its setting (see Config.Protocol).
func MeshOf(reader Reader) Mesh {
	if t, ok := reader.(*throttled); ok {
		reader = t.reader
	}
	if _, ok := reader.(*Stored); ok {
		return nil
	}
	mesh, _ := reader.(Mesh)
	return mesh
}
