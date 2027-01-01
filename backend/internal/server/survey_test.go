package server

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
)

// newSurveyHandler serves the coverage map from a real store, with one phone.
func newSurveyHandler(t *testing.T, lock LocationLock) http.Handler {
	t.Helper()
	store, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	devices := DeviceList{{ID: "pixel", Name: "Pixel", Kind: hub.KindPhone}, {ID: "nas", Name: "NAS", Kind: hub.KindServer}}
	return New(Site{Devices: devices, Files: site, Survey: store, LocationLock: lock})
}

func TestTheSurveyKeepsFloorsAndPoints(t *testing.T) {
	handler := newSurveyHandler(t, nil)
	const floors = "/api/wifi/survey/floors"
	for _, step := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPost, floors, `{"name":"Ground","rooms":[{"name":"Kitchen","x":0,"y":0,"width":4,"length":3}]}`, http.StatusCreated},
		{http.MethodPost, floors + "/1/points", `{"x":1.5,"y":2,"phone":"pixel"}`, http.StatusCreated},
		{http.MethodPost, floors + "/1/points", `{"x":3,"y":2,"phone":"pixel"}`, http.StatusCreated},
		{http.MethodPut, floors + "/1", `{"name":"Ground floor","rooms":[]}`, http.StatusNoContent},
		{http.MethodDelete, "/api/wifi/survey/points/1", "", http.StatusNoContent},
		// What is refused.
		{http.MethodPost, floors, `{"name":""}`, http.StatusBadRequest},
		{http.MethodPost, floors, `{"name":"Upper","photo":"x"}`, http.StatusBadRequest},
		{http.MethodPost, floors, `{"name":"` + strings.Repeat("x", maxChangeBytes) + `"}`, http.StatusBadRequest},
		{http.MethodPut, floors + "/1", `{"name":"Ground floor"}`, http.StatusBadRequest},
		{http.MethodPost, floors + "/1/points", `{"x":1,"y":2,"phone":"nas"}`, http.StatusBadRequest},
		{http.MethodPost, floors + "/1/points", `{"x":1,"phone":"pixel"}`, http.StatusBadRequest},
		{http.MethodPost, floors + "/1/points", `{"x":1000,"y":2,"phone":"pixel"}`, http.StatusBadRequest},
		{http.MethodPost, floors + "/7/points", `{"x":1,"y":2,"phone":"pixel"}`, http.StatusNotFound},
		{http.MethodPut, floors + "/7", `{"name":"Upper","rooms":[]}`, http.StatusNotFound},
		{http.MethodDelete, floors + "/seven", "", http.StatusNotFound},
		{http.MethodDelete, "/api/wifi/survey/points/1", "", http.StatusNotFound},
	} {
		if rec := send(handler, step.method, step.path, step.body); rec.Code != step.want {
			t.Errorf("%s %s %.60s = %d %s, want %d", step.method, step.path, step.body, rec.Code, rec.Body, step.want)
		}
	}
	var got surveyResponse
	rec := send(handler, http.MethodGet, "/api/wifi/survey", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Floors) != 1 || got.Floors[0].Name != "Ground floor" || len(got.Floors[0].Points) != 1 {
		t.Fatalf("GET = %s, want the renamed floor with one point", rec.Body)
	}
	if p := got.Floors[0].Points[0]; p.ID != 2 || p.X != 3 || p.Phone != "pixel" || p.State != history.SurveyWaiting {
		t.Errorf("point = %+v, want the second one, waiting", p)
	}
}

func TestTheSurveyIsBehindTheLocationLock(t *testing.T) {
	handler := newSurveyHandler(t, &fakeLocationLock{locked: true, sessions: map[string]bool{"token": true}})
	browser := &http.Cookie{Name: locationCookie, Value: "token", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	for _, step := range []struct {
		method, path, body string
		unlocked           int
	}{
		{http.MethodGet, "/api/wifi/survey", "", http.StatusOK},
		{http.MethodPost, "/api/wifi/survey/floors", `{"name":"Ground"}`, http.StatusCreated},
		{http.MethodPut, "/api/wifi/survey/floors/1", `{"name":"Ground","rooms":[]}`, http.StatusNoContent},
		{http.MethodPost, "/api/wifi/survey/floors/1/points", `{"x":1,"y":2,"phone":"pixel"}`, http.StatusCreated},
		{http.MethodDelete, "/api/wifi/survey/points/1", "", http.StatusNoContent},
		{http.MethodDelete, "/api/wifi/survey/floors/1", "", http.StatusNoContent},
	} {
		rec := send(handler, step.method, step.path, step.body)
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), problemLocationLocked) {
			t.Errorf("%s %s while locked = %d %s, want 401 %s", step.method, step.path, rec.Code, rec.Body, problemLocationLocked)
		}
		if rec := sendWithCookie(handler, step.method, step.path, step.body, browser); rec.Code != step.unlocked {
			t.Errorf("%s %s with the password given = %d %s, want %d", step.method, step.path, rec.Code, rec.Body, step.unlocked)
		}
	}
}
