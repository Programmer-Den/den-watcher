package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/changelog"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
	"github.com/Programmer-Den/den-watcher/backend/internal/pairing"
	"github.com/Programmer-Den/den-watcher/backend/internal/password"
)

type fakeHub struct {
	added   []string
	removed []string
	// kinds is every kind added or set, as "id=kind", and codes every
	// pairing code, as "id=code".
	kinds []string
	codes []string
	err   error
	// suggestFor answers Suggest for this address; any other has no suggestion.
	suggestFor string
	asked      []netip.Addr
	// phoneCode is the code of the one phone Receive takes pushes from, and
	// pushes are the pushes it took.
	phoneCode string
	pushes    []hub.Push
	// released are the phones let change their hub.
	released []string
	// renamed is every rename, as "id=name".
	renamed []string
}

func (f *fakeHub) AddPhone(_ context.Context, name, code string) (hub.Device, error) {
	if f.err != nil {
		return hub.Device{}, f.err
	}
	f.added = append(f.added, name)
	f.codes = append(f.codes, strings.ToLower(name)+"="+code)
	return hub.Device{ID: strings.ToLower(name), Name: name, Phone: true}, nil
}

func (f *fakeHub) ReceiveProven(_ context.Context, code, _ string, _ []byte, push hub.Push) (hub.PushAnswer, error) {
	if f.err != nil {
		return hub.PushAnswer{}, f.err
	}
	if f.phoneCode == "" || pairing.Normalize(code) != f.phoneCode {
		return hub.PushAnswer{}, hub.ErrUnknownPhone
	}
	f.pushes = append(f.pushes, push)
	return hub.PushAnswer{After: push.Now}, nil
}

func (f *fakeHub) Add(_ context.Context, name, address string, kind hub.Kind, code string) (hub.Device, error) {
	if f.err != nil {
		return hub.Device{}, f.err
	}
	f.added = append(f.added, name)
	if code != "" {
		f.codes = append(f.codes, strings.ToLower(name)+"="+code)
	}
	f.kinds = append(f.kinds, strings.ToLower(name)+"="+string(kind))
	return hub.Device{ID: strings.ToLower(name), Name: name, Address: address}, nil
}

func (f *fakeHub) Remove(_ context.Context, id string, _ bool) error {
	if f.err != nil {
		return f.err
	}
	f.removed = append(f.removed, id)
	return nil
}

func (f *fakeHub) SetKind(_ context.Context, id string, kind hub.Kind) error {
	if f.err != nil {
		return f.err
	}
	f.kinds = append(f.kinds, id+"="+string(kind))
	return nil
}

func (f *fakeHub) Rename(_ context.Context, id, name string) error {
	if f.err != nil {
		return f.err
	}
	f.renamed = append(f.renamed, id+"="+name)
	return nil
}

func (f *fakeHub) SetCode(_ context.Context, id, code string) error {
	if f.err != nil {
		return f.err
	}
	f.codes = append(f.codes, id+"="+code)
	return nil
}

func (f *fakeHub) ReleasePhone(id string) (time.Time, error) {
	if f.err != nil {
		return time.Time{}, f.err
	}
	f.released = append(f.released, id)
	return time.Now().Add(hub.ReleaseTime), nil
}

func (f *fakeHub) Suggest(_ context.Context, from netip.Addr) (hub.Suggestion, bool) {
	f.asked = append(f.asked, from)
	if from.String() != f.suggestFor {
		return hub.Suggestion{}, false
	}
	return hub.Suggestion{Address: from.String() + ":9393", Name: "Office PC", Kind: hub.KindPC}, true
}

type fakePassword struct{ password string }

func (f *fakePassword) IsSet(context.Context) (bool, error) { return f.password != "", nil }

func (f *fakePassword) Check(_ context.Context, _ netip.Addr, given string) error {
	switch {
	case f.password == "":
		return password.ErrNotSet
	case given != f.password:
		return password.ErrWrong
	}
	return nil
}

func (f *fakePassword) Set(_ context.Context, given string) error {
	if f.password != "" {
		return password.ErrAlreadySet
	}
	f.password = given
	return nil
}

func send(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "192.168.1.20:5000"
	req.Host = "192.168.1.9:9393"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func newChangeHandler(h Hub, p Password) http.Handler {
	return New(Site{Devices: DeviceList(device(fakeCollector{}, nil)), Hub: h, Password: p, Files: site})
}

func TestTheFirstAddedDeviceChoosesThePassword(t *testing.T) {
	devices := &fakeHub{}
	pw := &fakePassword{}
	handler := newChangeHandler(devices, pw)

	rec := send(handler, http.MethodPost, "/api/devices", `{"name":"Office PC","address":"192.168.1.30:9393","password":"correct horse"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusCreated, rec.Body)
	}
	if pw.password != "correct horse" || len(devices.added) != 1 {
		t.Errorf("password = %q, added = %q; want the password chosen and the device added", pw.password, devices.added)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"kind":"server","removable":true`) {
		t.Errorf("body = %s, want the added device, a server", body)
	}
}

func TestAddAndChangeTheKind(t *testing.T) {
	devices := &fakeHub{}
	handler := newChangeHandler(devices, &fakePassword{password: "correct horse"})

	add := send(handler, http.MethodPost, "/api/devices", `{"name":"Laptop","address":"192.168.1.30:9393","kind":"pc","password":"correct horse"}`)
	set := send(handler, http.MethodPut, "/api/devices/pi/kind", `{"kind":"pc","password":"correct horse"}`)
	wrong := send(handler, http.MethodPut, "/api/devices/pi/kind", `{"kind":"server","password":"wrong"}`)
	unknown := send(handler, http.MethodPut, "/api/devices/pi/kind", `{"kind":"phone","password":"correct horse"}`)

	if add.Code != http.StatusCreated || set.Code != http.StatusNoContent {
		t.Errorf("add = %d, set = %d; want 201 and 204", add.Code, set.Code)
	}
	if wrong.Code != http.StatusForbidden {
		t.Errorf("with a wrong password: status = %d, want 403", wrong.Code)
	}
	if unknown.Code != http.StatusBadRequest || !strings.Contains(unknown.Body.String(), `"problem":"kind"`) {
		t.Errorf("an unknown kind: status = %d, body = %s; want 400 kind", unknown.Code, unknown.Body)
	}
	if got := strings.Join(devices.kinds, " "); got != "laptop=pc pi=pc" {
		t.Errorf("kinds = %s, want laptop=pc pi=pc", got)
	}
}

func TestRename(t *testing.T) {
	devices := &fakeHub{}
	handler := newChangeHandler(devices, &fakePassword{password: "correct horse"})

	renamed := send(handler, http.MethodPut, "/api/devices/pi/name", `{"name":"Kitchen Pi","password":"correct horse"}`)
	wrong := send(handler, http.MethodPut, "/api/devices/pi/name", `{"name":"Garage","password":"wrong"}`)

	if renamed.Code != http.StatusNoContent {
		t.Errorf("rename: status = %d, want 204: %s", renamed.Code, renamed.Body)
	}
	if wrong.Code != http.StatusForbidden {
		t.Errorf("with a wrong password: status = %d, want 403", wrong.Code)
	}
	if got := strings.Join(devices.renamed, " "); got != "pi=Kitchen Pi" {
		t.Errorf("renamed = %s, want only pi=Kitchen Pi", got)
	}

	devices.err = &hub.InputError{Problem: hub.ProblemNameTaken, Message: "taken"}
	taken := send(handler, http.MethodPut, "/api/devices/pi/name", `{"name":"Laptop","password":"correct horse"}`)
	if taken.Code != http.StatusConflict || !strings.Contains(taken.Body.String(), `"problem":"nameTaken"`) {
		t.Errorf("a taken name: status = %d, body = %s; want 409 nameTaken", taken.Code, taken.Body)
	}
}

func TestAddAndChangeThePairingCode(t *testing.T) {
	devices := &fakeHub{}
	handler := newChangeHandler(devices, &fakePassword{password: "correct horse"})

	add := send(handler, http.MethodPost, "/api/devices", `{"name":"Laptop","address":"192.168.1.30:9393","code":"7KQM-X2RP","password":"correct horse"}`)
	set := send(handler, http.MethodPut, "/api/devices/pi/pairing", `{"code":"AB12-CD34","password":"correct horse"}`)
	wrong := send(handler, http.MethodPut, "/api/devices/pi/pairing", `{"code":"AB12-CD34","password":"wrong"}`)

	if add.Code != http.StatusCreated || set.Code != http.StatusNoContent {
		t.Errorf("add = %d, set = %d; want 201 and 204", add.Code, set.Code)
	}
	if wrong.Code != http.StatusForbidden {
		t.Errorf("with a wrong password: status = %d, want 403", wrong.Code)
	}
	if got := strings.Join(devices.codes, " "); got != "laptop=7KQM-X2RP pi=AB12-CD34" {
		t.Errorf("codes = %s, want laptop=7KQM-X2RP pi=AB12-CD34", got)
	}

	devices.err = &hub.InputError{Problem: hub.ProblemPairingWrong, Message: "the pairing code is not the device's"}
	refused := send(handler, http.MethodPut, "/api/devices/pi/pairing", `{"code":"AB12-CD35","password":"correct horse"}`)
	if refused.Code != http.StatusUnprocessableEntity || !strings.Contains(refused.Body.String(), `"problem":"pairingWrong"`) {
		t.Errorf("a refused code: status = %d, body = %s; want 422 pairingWrong", refused.Code, refused.Body)
	}
}

func TestAPhoneIsLetChangeItsHub(t *testing.T) {
	devices := &fakeHub{}
	handler := newChangeHandler(devices, &fakePassword{password: "correct horse"})

	release := send(handler, http.MethodPost, "/api/phones/pixel/release", `{"password":"correct horse"}`)
	wrong := send(handler, http.MethodPost, "/api/phones/pixel/release", `{"password":"wrong"}`)

	if release.Code != http.StatusNoContent {
		t.Errorf("release = %d, want 204: %s", release.Code, release.Body)
	}
	if wrong.Code != http.StatusForbidden {
		t.Errorf("with a wrong password: status = %d, want 403", wrong.Code)
	}
	if got := strings.Join(devices.released, " "); got != "pixel" {
		t.Errorf("released = %s, want pixel", got)
	}

	devices.err = &hub.InputError{Problem: hub.ProblemKind, Message: "only a phone keeps its hub locked"}
	refused := send(handler, http.MethodPost, "/api/phones/nas/release", `{"password":"correct horse"}`)
	if refused.Code != http.StatusBadRequest || !strings.Contains(refused.Body.String(), `"problem":"kind"`) {
		t.Errorf("a device that is no phone: status = %d, body = %s; want 400 kind", refused.Code, refused.Body)
	}
}

func TestChangesNeedThePassword(t *testing.T) {
	devices := &fakeHub{}
	handler := newChangeHandler(devices, &fakePassword{password: "correct horse"})

	add := send(handler, http.MethodPost, "/api/devices", `{"name":"Office PC","address":"192.168.1.30:9393","password":"wrong"}`)
	remove := send(handler, http.MethodDelete, "/api/devices/office-pc", `{"password":"wrong"}`)

	for _, rec := range []*httptest.ResponseRecorder{add, remove} {
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"problem":"wrongPassword"`) {
			t.Errorf("status = %d, body = %s; want 403 wrongPassword", rec.Code, rec.Body)
		}
	}
	if len(devices.added) != 0 || len(devices.removed) != 0 {
		t.Errorf("added = %q, removed = %q; want no change", devices.added, devices.removed)
	}

	rec := send(handler, http.MethodDelete, "/api/devices/office-pc", `{"password":"correct horse"}`)
	if rec.Code != http.StatusNoContent || len(devices.removed) != 1 {
		t.Errorf("remove with the password: status = %d, removed = %q; want 204 and the device removed", rec.Code, devices.removed)
	}
}

// slowPassword holds every wrong guess until release is closed.
type slowPassword struct {
	fakePassword
	guessing chan struct{}
	release  chan struct{}
}

func (s *slowPassword) Check(ctx context.Context, from netip.Addr, given string) error {
	if given != s.password {
		s.guessing <- struct{}{}
		<-s.release
	}
	return s.fakePassword.Check(ctx, from, given)
}

func TestAWrongGuessDoesNotHoldUpOtherChanges(t *testing.T) {
	devices := &fakeHub{}
	pw := &slowPassword{fakePassword: fakePassword{password: "correct horse"}, guessing: make(chan struct{}), release: make(chan struct{})}
	handler := newChangeHandler(devices, pw)

	guessed := make(chan int)
	go func() {
		guessed <- send(handler, http.MethodDelete, "/api/devices/nas", `{"password":"wrong"}`).Code
	}()
	<-pw.guessing

	if rec := send(handler, http.MethodDelete, "/api/devices/office-pc", `{"password":"correct horse"}`); rec.Code != http.StatusNoContent {
		t.Errorf("status while a wrong guess is checked = %d, want %d", rec.Code, http.StatusNoContent)
	}
	close(pw.release)
	if code := <-guessed; code != http.StatusForbidden {
		t.Errorf("status of the wrong guess = %d, want %d", code, http.StatusForbidden)
	}
}

func TestAFailedFirstChangeChoosesNoPassword(t *testing.T) {
	pw := &fakePassword{}
	handler := newChangeHandler(&fakeHub{err: &hub.InputError{Problem: hub.ProblemUnreachable, Message: "no answer"}}, pw)

	rec := send(handler, http.MethodPost, "/api/devices", `{"name":"Office PC","address":"192.168.1.30:9393","password":"correct horse"}`)

	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"problem":"unreachable"`) {
		t.Errorf("status = %d, body = %s; want 422 unreachable", rec.Code, rec.Body)
	}
	if pw.password != "" {
		t.Errorf("password = %q, want none chosen", pw.password)
	}
}

func TestRefusedChangesAnswerWithTheirStatus(t *testing.T) {
	tests := []struct {
		err  error
		want int
	}{
		{&hub.InputError{Problem: hub.ProblemNameTaken}, http.StatusConflict},
		{&hub.InputError{Problem: hub.ProblemAddressTaken}, http.StatusConflict},
		{&hub.InputError{Problem: hub.ProblemFixed}, http.StatusConflict},
		{&hub.InputError{Problem: hub.ProblemRemoving}, http.StatusConflict},
		{&hub.InputError{Problem: hub.ProblemNotFound}, http.StatusNotFound},
		{&hub.InputError{Problem: hub.ProblemName}, http.StatusBadRequest},
		{&hub.InputError{Problem: hub.ProblemUnreachable}, http.StatusUnprocessableEntity},
		{&hub.InputError{Problem: hub.ProblemHostUnknown}, http.StatusUnprocessableEntity},
		{hub.ErrStopping, http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		handler := newChangeHandler(&fakeHub{err: tt.err}, &fakePassword{password: "correct horse"})
		rec := send(handler, http.MethodPost, "/api/devices", `{"name":"Office PC","address":"192.168.1.30:9393","password":"correct horse"}`)
		if rec.Code != tt.want {
			t.Errorf("%#v: status = %d, want %d", tt.err, rec.Code, tt.want)
		}
	}
}

func TestACancelledChangeAnswers503WithoutAnError(t *testing.T) {
	var logged bytes.Buffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))

	for _, err := range []error{context.Canceled, fmt.Errorf("save the device: %w", context.Canceled)} {
		handler := newChangeHandler(&fakeHub{err: err}, &fakePassword{password: "correct horse"})
		rec := send(handler, http.MethodPost, "/api/devices", `{"name":"Office PC","address":"192.168.1.30:9393","password":"correct horse"}`)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%v: status = %d, want %d", err, rec.Code, http.StatusServiceUnavailable)
		}
	}
	if logged.Len() != 0 {
		t.Errorf("logged %q, want nothing", logged.String())
	}
}

func TestRefusesAShortFirstPassword(t *testing.T) {
	devices := &fakeHub{}
	handler := newChangeHandler(devices, &fakePassword{})

	rec := send(handler, http.MethodPost, "/api/devices", `{"name":"Office PC","address":"192.168.1.30:9393","password":"short"}`)

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"problem":"passwordLength"`) {
		t.Errorf("status = %d, body = %s; want 400 passwordLength", rec.Code, rec.Body)
	}
	if len(devices.added) != 0 {
		t.Errorf("added = %q, want nothing", devices.added)
	}
}

func TestChangesOnlyAcceptJSON(t *testing.T) {
	handler := newChangeHandler(&fakeHub{}, &fakePassword{})
	req := httptest.NewRequest(http.MethodPost, "/api/devices", strings.NewReader("name=x&address=y&password=z"))
	req.RemoteAddr = "192.168.1.20:5000"
	req.Host = "192.168.1.9:9393"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusUnsupportedMediaType)
	}
}

func TestSuggestsTheVisitorsDevice(t *testing.T) {
	devices := &fakeHub{suggestFor: "192.168.1.20"}
	handler := newChangeHandler(devices, &fakePassword{})

	rec := send(handler, http.MethodGet, "/api/devices/suggestion", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if got, want := strings.TrimSpace(rec.Body.String()), `{"address":"192.168.1.20:9393","name":"Office PC","kind":"pc"}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
	if len(devices.asked) != 1 || devices.asked[0] != netip.MustParseAddr("192.168.1.20") {
		t.Errorf("asked for %v, want the address the request came from", devices.asked)
	}

	devices.suggestFor = ""
	if rec := send(handler, http.MethodGet, "/api/devices/suggestion", ""); rec.Code != http.StatusNoContent {
		t.Errorf("without a suggestion: status = %d, want 204", rec.Code)
	}
}

// fakeChangeLog keeps the changes in memory.
type fakeChangeLog struct {
	mu      sync.Mutex
	entries []changelog.Entry
}

func (f *fakeChangeLog) Add(_ context.Context, now time.Time, e changelog.Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e.Time = now.Unix()
	f.entries = append([]changelog.Entry{e}, f.entries...)
}

func (f *fakeChangeLog) Latest(context.Context) ([]changelog.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.entries), nil
}

func TestKeepsTheChangesAndTheWrongPasswordsInTheChangeLog(t *testing.T) {
	log := &fakeChangeLog{}
	handler := New(Site{Devices: DeviceList(device(fakeCollector{}, nil)), Hub: &fakeHub{}, Password: &fakePassword{}, Changes: log, Files: site})

	send(handler, http.MethodPost, "/api/devices", `{"name":"Office PC","address":"192.168.1.30:9393","password":"correct horse"}`)
	send(handler, http.MethodPut, "/api/devices/office-pc/name", `{"name":"Desk PC","password":"correct horse"}`)
	send(handler, http.MethodDelete, "/api/devices/office-pc", `{"password":"wrong guess"}`)
	send(handler, http.MethodDelete, "/api/devices/office-pc", `{"password":"correct horse","keepHistory":true}`)

	rec := send(handler, http.MethodGet, "/api/changes", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/changes: status = %d, want 200", rec.Code)
	}
	var got struct {
		Changes []changelog.Entry `json:"changes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []changelog.Entry{
		{Address: "192.168.1.20", Action: changelog.ActionRemove, Device: "office-pc", Detail: "keepHistory"},
		{Address: "192.168.1.20", Action: changelog.ActionWrongPassword, Device: "office-pc"},
		{Address: "192.168.1.20", Action: changelog.ActionRename, Device: "office-pc", Detail: "Desk PC"},
		{Address: "192.168.1.20", Action: changelog.ActionAdd, Detail: "Office PC"},
		{Address: "192.168.1.20", Action: changelog.ActionPassword},
	}
	if len(got.Changes) != len(want) {
		t.Fatalf("changes = %+v, want %+v", got.Changes, want)
	}
	for i, w := range want {
		g := got.Changes[i]
		g.Time = 0
		if g != w {
			t.Errorf("change %d = %+v, want %+v", i, g, w)
		}
	}
}

func TestHasNoChangeLogWithoutOne(t *testing.T) {
	handler := newChangeHandler(&fakeHub{}, &fakePassword{password: "correct horse"})
	if rec := send(handler, http.MethodGet, "/api/changes", ""); rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/changes without a change log: status = %d, want 404", rec.Code)
	}
}
