package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestAskAlerts(t *testing.T) {
	answer := `{"devices":[
		{"id":"local","name":"","alerts":[{"id":4,"kind":"disk","subject":"/","level":"warning","value":91.4}]},
		{"id":"pi","name":"Pi"},
		{"id":"nas","name":"NAS","alerts":[{"id":7,"kind":"offline","level":"alert"}]}],"alertsQuiet":true}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/devices" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	active, quiet, err := askAlerts(context.Background(), server.Client(), server.URL+"/")
	if err != nil || !quiet || len(active) != 2 || active[0].device != "NAS" || active[1].ID != 4 {
		t.Fatalf("askAlerts() = %+v, %v, %v; want the NAS's alert, then the hub's warning, quiet", active, quiet, err)
	}
	answer = "not json"
	if _, _, err := askAlerts(context.Background(), server.Client(), server.URL+"/"); err == nil {
		t.Error("askAlerts() with no JSON = nil, want an error")
	}
}

func TestEachAlertIsNewOnce(t *testing.T) {
	disk := hubAlert{ID: 1, Level: "warning"}
	nas := hubAlert{ID: 11, Level: "alert"}
	told := ""
	for i, step := range []struct {
		active []hubAlert
		want   int
	}{
		{nil, 0},
		{[]hubAlert{disk}, 1},
		{[]hubAlert{disk}, 0},
		{[]hubAlert{disk, nas}, 1},
		{[]hubAlert{{ID: 1, Level: "alert"}, nas}, 1},
		{nil, 0},
	} {
		var fresh []hubAlert
		if fresh, told = newAlerts(told, step.active); len(fresh) != step.want {
			t.Errorf("step %d: new = %+v, want %d", i, fresh, step.want)
		}
	}
}

func TestAlertsPage(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	hub := "http://192.168.1.20:9393/"
	website := settings{port: "9393", website: true}
	for name, test := range map[string]struct {
		told hubAnswer
		own  settings
		want string
	}{
		"at home":           {hubAnswer{URL: hub, LastSent: now.Unix() - 5}, settings{port: "9393"}, hub},
		"hub long silent":   {hubAnswer{URL: hub, LastSent: now.Unix() - 600}, settings{port: "9393"}, ""},
		"away":              {hubAnswer{URL: hub, LastSent: now.Unix(), Away: []awayDevice{}}, settings{port: "9393"}, ""},
		"no hub":            {hubAnswer{}, settings{port: "9393"}, ""},
		"with its own page": {hubAnswer{}, website, "http://localhost:9393/"},
	} {
		if got := alertsPage(test.told, test.own, now); got != test.want {
			t.Errorf("%s: alertsPage() = %q, want %q", name, got, test.want)
		}
	}
}

func TestNotice(t *testing.T) {
	en := translations["en"]
	hot := hubAlert{Kind: "temperature", Subject: "cpu", Value: new(91.6), device: "Pi\n4"}
	power := hubAlert{Kind: "throttling", Subject: "undervoltage,new"}
	if title, text := en.notice([]hubAlert{hot}); title != "Pi4" || text != "cpu is at 92 °C" {
		t.Errorf("one: %q, %q", title, text)
	}
	title, text := en.notice([]hubAlert{hot, power, {Kind: "unheard-of", device: "NAS"}})
	if want := "Pi4: cpu is at 92 °C\nHost Hub: Power supply or cooling: Undervoltage, new\nNAS: Something needs attention"; title != "3 new alerts" || text != want {
		t.Errorf("several: %q, %q", title, text)
	}
}

func TestClipKeepsWhatWindowsTakes(t *testing.T) {
	if got := clip("short", 5); got != "short" {
		t.Errorf("clip(short) = %q", got)
	}
	got := clip(strings.Repeat("🐻", 200), maxNoticeText)
	if units := len(utf16.Encode([]rune(got))); units != maxNoticeText || !strings.HasSuffix(got, "🐻…") {
		t.Errorf("clip() = %d units ending %q, want %d ending with a whole bear", units, got[len(got)-7:], maxNoticeText)
	}
}

func TestEveryLanguageHasTheAlertTexts(t *testing.T) {
	for language, text := range translations {
		for kind := range translations["en"].alertKinds {
			if text.alertKinds[kind] == "" {
				t.Errorf("%s: no text for %s", language, kind)
			}
		}
		for condition := range translations["en"].throttling {
			if text.throttling[condition] == "" {
				t.Errorf("%s: no text for %s", language, condition)
			}
		}
	}
}
