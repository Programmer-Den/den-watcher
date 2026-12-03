package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/metrics"
)

type fakeInternetTargets struct{ chosen, defaults []string }

func (f *fakeInternetTargets) Read(context.Context) ([]string, bool, error) {
	if f.chosen != nil {
		return f.chosen, true, nil
	}
	return f.Defaults(), false, nil
}

func (f *fakeInternetTargets) Defaults() []string {
	if f.defaults != nil {
		return f.defaults
	}
	return metrics.DefaultInternetTargets
}

func (f *fakeInternetTargets) Write(_ context.Context, targets []string) error {
	f.chosen = targets
	return nil
}

func newInternetHandler(p Password, targets InternetTargets) http.Handler {
	return New(Site{Devices: DeviceList(device(fakeCollector{}, nil)), Hub: &fakeHub{}, Password: p, Files: site, InternetTargets: targets})
}

func TestTheInternetCheckTellsItsTargets(t *testing.T) {
	handler := newInternetHandler(&fakePassword{password: "hub password"}, &fakeInternetTargets{})
	rec := send(handler, http.MethodGet, "/api/internet-check", "")
	var got internetCheckResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET /api/internet-check = %d %s, %v", rec.Code, rec.Body, err)
	}
	if !slices.Equal(got.Targets, metrics.DefaultInternetTargets) || got.Chosen || !slices.Equal(got.Defaults, metrics.DefaultInternetTargets) || got.Max != metrics.MaxInternetTargets {
		t.Errorf("GET /api/internet-check = %+v, want the defaults", got)
	}
}

func TestTheInternetCheckTellsTheHubsOwnDefaults(t *testing.T) {
	own := []string{"example.org:443"}
	handler := newInternetHandler(&fakePassword{password: "hub password"}, &fakeInternetTargets{defaults: own})
	var got internetCheckResponse
	_ = json.Unmarshal(send(handler, http.MethodGet, "/api/internet-check", "").Body.Bytes(), &got)
	if !slices.Equal(got.Defaults, own) {
		t.Errorf("defaults = %v, want the hub's own %v", got.Defaults, own)
	}
}

func TestTheInternetCheckTargetsNeedTheHubPassword(t *testing.T) {
	targets := &fakeInternetTargets{}
	handler := newInternetHandler(&fakePassword{password: "hub password"}, targets)

	rec := send(handler, http.MethodPut, "/api/internet-check", `{"password":"wrong","targets":["example.org:443"]}`)
	if rec.Code != http.StatusForbidden || targets.chosen != nil {
		t.Fatalf("with a wrong password = %d, chosen %v; want 403 and none", rec.Code, targets.chosen)
	}
	rec = send(handler, http.MethodPut, "/api/internet-check", `{"password":"hub password","targets":["example.org"]}`)
	if rec.Code != http.StatusBadRequest || targets.chosen != nil || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("without a port = %d %s, chosen %v; want 400 and none", rec.Code, rec.Body, targets.chosen)
	}
	rec = send(handler, http.MethodPut, "/api/internet-check", `{"password":"hub password","targets":[" example.org:443 ","192.0.2.1:53"]}`)
	if rec.Code != http.StatusNoContent || !slices.Equal(targets.chosen, []string{"example.org:443", "192.0.2.1:53"}) {
		t.Fatalf("with the password = %d, chosen %v; want 204 and both", rec.Code, targets.chosen)
	}
	rec = send(handler, http.MethodPut, "/api/internet-check", `{"password":"hub password","targets":[]}`)
	if rec.Code != http.StatusNoContent || targets.chosen != nil {
		t.Errorf("with none = %d, chosen %v; want 204 and the defaults again", rec.Code, targets.chosen)
	}
}

func TestWithoutInternetTargetsThereIsNoInternetCheckAPI(t *testing.T) {
	handler := newInternetHandler(&fakePassword{password: "hub password"}, nil)
	if rec := send(handler, http.MethodGet, "/api/internet-check", ""); rec.Code == http.StatusOK {
		t.Errorf("GET /api/internet-check without targets = %d, want it not served", rec.Code)
	}
}

type fakeFollower struct{ told []string }

func (f *fakeFollower) FollowHub(targets string) { f.told = append(f.told, targets) }

func TestOnlyTheLinkedHubsInternetTargetsAreFollowed(t *testing.T) {
	follower := &fakeFollower{}
	handler := NewDataOnly(fakeCollector{}, nil, nil, nil, follower, nil)
	ask := func(id, targets string) {
		req := httptest.NewRequest(http.MethodGet, "/api/metrics", nil)
		req.RemoteAddr = "192.168.1.20:5000"
		req.Host = "192.168.1.9:9393"
		req.Header.Set(hub.PagePortHeader, "9393")
		if id != "" {
			req.Header.Set(hub.HubIDHeader, id)
		}
		if targets != "" {
			req.Header.Set(hub.InternetTargetsHeader, targets)
		}
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}
	ask(testHubID, "example.org:443")
	ask(otherHubID, "evil.example:25")
	ask("", "evil.example:25")
	ask(testHubID, "")
	if !slices.Equal(follower.told, []string{"example.org:443"}) {
		t.Errorf("followed %v, want only the linked hub's", follower.told)
	}
}
