package metrics

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

// fakeInternet returns a check whose dial answers for the targets in up,
// fails to look up the names in noDNS and refuses the rest.
func fakeInternet(targets []string, up map[string]bool, noDNS map[string]bool) *InternetCheck {
	c := NewInternetCheck(targets, false)
	c.dial = func(_ context.Context, address string) (net.Conn, error) {
		if noDNS[address] {
			return nil, &net.OpError{Op: "dial", Err: &net.DNSError{Err: "server misbehaving", Name: address, IsTemporary: true}}
		}
		if up[address] {
			client, server := net.Pipe()
			_ = server.Close()
			return client, nil
		}
		return nil, errors.New("connection refused")
	}
	return c
}

func itemOf(extra Extra, id string) *ExtraItem {
	for i := range extra.Items {
		if extra.Items[i].ID == id {
			return &extra.Items[i]
		}
	}
	return nil
}

func TestInternetCheckShowsNothingBeforeTheFirstCheck(t *testing.T) {
	c := fakeInternet(DefaultInternetTargets, nil, nil)
	if _, ok := c.extra(time.Now()); ok {
		t.Error("extra() before a check is shown, want none")
	}
	var none *InternetCheck
	if _, ok := none.extra(time.Now()); ok {
		t.Error("extra() of a nil check is shown, want none")
	}
}

func TestInternetCheckConnected(t *testing.T) {
	c := fakeInternet(DefaultInternetTargets, map[string]bool{"github.com:443": true}, nil)
	c.latest = c.check(context.Background())
	extra, ok := c.extra(time.Now())
	if !ok {
		t.Fatal("extra() after a check is not shown")
	}
	if status := itemOf(extra, "status"); status == nil || status.Text != "Connected" || status.Alert != "" {
		t.Errorf("status = %+v, want Connected without an alert", status)
	}
	if online := itemOf(extra, "online"); online == nil || *online.Value != 100 || !online.History {
		t.Errorf("online = %+v, want 100 with history", online)
	}
	if by := itemOf(extra, "answered-by"); by == nil || by.Text != "github.com:443" {
		t.Errorf("answered-by = %+v, want github.com:443", by)
	}
	if took := itemOf(extra, "response-time"); took == nil || !took.History {
		t.Errorf("response-time = %+v, want one with history", took)
	}
	if !strings.Contains(extra.Description, "github.com:443, then 9.9.9.9:443") {
		t.Errorf("description %q does not name the targets", extra.Description)
	}
}

func TestInternetCheckFallsBackAndTellsOfFailingNames(t *testing.T) {
	c := fakeInternet(DefaultInternetTargets, map[string]bool{"9.9.9.9:443": true}, map[string]bool{"github.com:443": true})
	c.latest = c.check(context.Background())
	extra, _ := c.extra(time.Now())
	if status := itemOf(extra, "status"); status == nil || status.Alert != AlertWarning || !strings.Contains(status.Text, "names") {
		t.Errorf("status = %+v, want a warning that names cannot be looked up", status)
	}
	if by := itemOf(extra, "answered-by"); by == nil || by.Text != "9.9.9.9:443" {
		t.Errorf("answered-by = %+v, want 9.9.9.9:443", by)
	}
	if online := itemOf(extra, "online"); *online.Value != 100 {
		t.Errorf("online = %v, want 100", *online.Value)
	}
}

func TestInternetCheckWithoutConnection(t *testing.T) {
	c := fakeInternet(DefaultInternetTargets, nil, map[string]bool{"github.com:443": true})
	c.latest = c.check(context.Background())
	extra, _ := c.extra(time.Now())
	if status := itemOf(extra, "status"); status == nil || status.Text != "No connection" || status.Alert != AlertCritical {
		t.Errorf("status = %+v, want No connection as a critical alert", status)
	}
	if online := itemOf(extra, "online"); *online.Value != 0 {
		t.Errorf("online = %v, want 0", *online.Value)
	}
	if itemOf(extra, "response-time") != nil || itemOf(extra, "answered-by") != nil {
		t.Error("a failed check shows a response time or target")
	}
}

func TestInternetCheckLeavesOutAStaleCheck(t *testing.T) {
	c := fakeInternet(DefaultInternetTargets, map[string]bool{"github.com:443": true}, nil)
	c.latest = c.check(context.Background())
	if _, ok := c.extra(time.Now().Add(internetStale + time.Second)); ok {
		t.Error("extra() of a stale check is shown, want none")
	}
}

func TestInternetCheckRunStopsWithItsContext(t *testing.T) {
	c := fakeInternet(DefaultInternetTargets, map[string]bool{"github.com:443": true}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := c.extra(time.Now()); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Run() did not check at once")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not stop with its context")
	}
}

func TestParseInternetTargets(t *testing.T) {
	got, err := ParseInternetTargets(" github.com:443 , 9.9.9.9:53,[2620:fe::fe]:443")
	if err != nil || len(got) != 3 || got[0] != "github.com:443" || got[2] != "[2620:fe::fe]:443" {
		t.Errorf("ParseInternetTargets() = %v, %v", got, err)
	}
	for _, bad := range []string{"github.com", "github.com:0", "github.com:http", ":443", " , ", "git hub.com:443", "-x:443", "a:1,b:2,c:3,d:4,e:5,f:6"} {
		if _, err := ParseInternetTargets(bad); err == nil {
			t.Errorf("ParseInternetTargets(%q) took it, want an error", bad)
		}
	}
}

func TestCollectorShowsTheInternetBeforeOwnUsage(t *testing.T) {
	c := &Collector{Internet: fakeInternet(DefaultInternetTargets, map[string]bool{"github.com:443": true}, nil)}
	c.Internet.latest = c.Internet.check(context.Background())
	extras := c.readExtras(context.Background(), time.Now())
	if len(extras) == 0 || extras[0].ID != InternetExtraID {
		t.Errorf("readExtras() = %v, want the internet first", extras)
	}
}

func TestInternetCheckFollowsTheHubUnlessItsTargetsAreFixed(t *testing.T) {
	c := NewInternetCheck(DefaultInternetTargets, false)
	c.FollowHub("example.org:443, 192.0.2.1:53")
	if got := c.Targets(); len(got) != 2 || got[0] != "example.org:443" {
		t.Errorf("Targets() after FollowHub = %v, want the hub's", got)
	}
	c.FollowHub("not a target")
	if got := c.Targets(); got[0] != "example.org:443" {
		t.Errorf("Targets() after a bad list = %v, want the ones before", got)
	}
	c.SetTargets([]string{"own.example:443"}, true)
	c.FollowHub("example.org:443")
	if got := c.Targets(); len(got) != 1 || got[0] != "own.example:443" {
		t.Errorf("Targets() of fixed targets after FollowHub = %v, want its own", got)
	}
	c.SetTargets(DefaultInternetTargets, false)
	c.FollowHub("example.org:443")
	if got := c.Targets(); got[0] != "example.org:443" {
		t.Errorf("Targets() after the own ones were reset = %v, want the hub's again", got)
	}
}

func TestInternetCheckDoesNotBlameDNSForAMissingName(t *testing.T) {
	c := fakeInternet([]string{"gihtub.com:443", "9.9.9.9:443"}, map[string]bool{"9.9.9.9:443": true}, nil)
	c.dial = func(_ context.Context, address string) (net.Conn, error) {
		if address == "gihtub.com:443" {
			return nil, &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "gihtub.com", IsNotFound: true}}
		}
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}
	c.latest = c.check(context.Background())
	extra, _ := c.extra(time.Now())
	if status := itemOf(extra, "status"); status == nil || status.Text != "Connected" || status.Alert != "" {
		t.Errorf("status = %+v, want Connected: the lookup worked, the name does not exist", status)
	}
}
