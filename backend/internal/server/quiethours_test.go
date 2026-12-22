package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/quiethours"
)

type fakeQuietHours struct {
	hours quiethours.Hours
	quiet bool
}

func (f *fakeQuietHours) Hours() quiethours.Hours { return f.hours }
func (f *fakeQuietHours) Quiet(time.Time) bool    { return f.quiet }
func (f *fakeQuietHours) Set(_ context.Context, hours quiethours.Hours) error {
	f.hours = hours
	return nil
}

func TestTheQuietHoursNeedTheHubPassword(t *testing.T) {
	quiet := &fakeQuietHours{}
	handler := New(Site{Devices: DeviceList(device(fakeCollector{}, nil)), Hub: &fakeHub{}, Password: &fakePassword{password: "hub password"}, Files: site, QuietHours: quiet})
	night := quiethours.Hours{From: "22:00", To: "07:00"}
	for _, test := range []struct {
		body string
		code int
		want quiethours.Hours
	}{
		{`{"password":"wrong","from":"22:00","to":"07:00"}`, http.StatusForbidden, quiethours.Hours{}},
		{`{"password":"hub password","from":"22:00","to":"7"}`, http.StatusBadRequest, quiethours.Hours{}},
		{`{"password":"hub password","from":"22:00","to":"07:00"}`, http.StatusNoContent, night},
		{`{"password":"hub password","from":"","to":""}`, http.StatusNoContent, quiethours.Hours{}},
	} {
		if rec := send(handler, http.MethodPut, "/api/quiet-hours", test.body); rec.Code != test.code || quiet.hours != test.want {
			t.Errorf("PUT %s = %d, hours %v; want %d and %v", test.body, rec.Code, quiet.hours, test.code, test.want)
		}
	}
	quiet.hours = night
	if body := send(handler, http.MethodGet, "/api/quiet-hours", "").Body.String(); !strings.Contains(body, `"from":"22:00","to":"07:00","clock":"`) {
		t.Errorf("GET /api/quiet-hours = %s, want the hours and the hub's clock", body)
	}
}

func TestTheDevicesTellWhetherAlertsAreQuiet(t *testing.T) {
	quiet := &fakeQuietHours{}
	handler := New(Site{Devices: DeviceList(device(fakeCollector{}, nil)), Files: site, QuietHours: quiet})
	for _, want := range []bool{false, true} {
		quiet.quiet = want
		body := send(handler, http.MethodGet, "/api/devices", "").Body.String()
		if got := strings.Contains(body, `"alertsQuiet":true`); got != want {
			t.Errorf("quiet %v: GET /api/devices = %s", want, body)
		}
	}
}
