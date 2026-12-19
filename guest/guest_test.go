package guest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type failingUsage struct{}

func (failingUsage) Read(string, string) (Usage, error) {
	return Usage{}, errors.New("usage read failed")
}

func (failingUsage) Add(string, string, int64) error { return errors.New("usage add failed") }
func (failingUsage) All() []Usage                    { return nil }

func TestGuestNoDefaultsAndValidation(t *testing.T) {
	guests := NewMemory()
	usage := NewUsageMemory()
	if got := guests.Guests(); len(got) != 0 {
		t.Fatalf("guests = %v", got)
	}
	if got := usage.All(); len(got) != 0 {
		t.Fatalf("usage = %v", got)
	}
	for _, g := range []Guest{
		{Name: "Bad Name", DailyMB: 1},
		{Name: "ok", DailyMB: 0},
		{Name: "ok", DailyMB: mathMaxShift + 1},
	} {
		if err := guests.Upsert(g); err == nil {
			t.Fatalf("accepted invalid guest %+v", g)
		}
	}
	if err := usage.Add("", "d1", 1); err == nil {
		t.Fatal("accepted empty usage name")
	}
	if err := usage.Add("phone-a", "", 1); err == nil {
		t.Fatal("accepted empty usage day")
	}
	if err := usage.Add("phone-a", "d1", -1); err == nil {
		t.Fatal("accepted negative usage")
	}
}

const mathMaxShift = int64(^uint64(0) >> 1 >> 20)

func TestGuestStoreStableOrderAndRemoval(t *testing.T) {
	guests := NewMemory()
	for _, g := range []Guest{
		{Name: "laptop-b", DailyMB: 10, Enabled: true},
		{Name: "phone-a", DailyMB: 20, Enabled: true},
	} {
		if err := guests.Upsert(g); err != nil {
			t.Fatal(err)
		}
	}
	got := guests.Guests()
	if len(got) != 2 || got[0].Name != "laptop-b" || got[1].Name != "phone-a" {
		t.Fatalf("order = %v", got)
	}
	if err := guests.Remove("missing"); err == nil {
		t.Fatal("unknown removal succeeded")
	}
	if err := guests.Remove("phone-a"); err != nil {
		t.Fatal(err)
	}
	if got := guests.Guests(); len(got) != 1 || got[0].Name != "laptop-b" {
		t.Fatalf("after removal = %v", got)
	}
}

func TestGuestAuthorizeZonesSwitchAndQuota(t *testing.T) {
	guests := NewMemory()
	usage := NewUsageMemory()
	svc, err := New(guests, usage, Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Add(Guest{Name: "phone-a", Machine: "device-a", Enabled: true, DailyMB: 1}); err != nil {
		t.Fatal(err)
	}

	allowed, err := svc.Authorize(context.Background(), Request{Guest: "phone-a", Zone: ZonePublic, Bytes: 100, Day: "d1"})
	if err != nil || !allowed.Allowed {
		t.Fatalf("public: %+v %v", allowed, err)
	}
	for _, zone := range []Zone{ZonePrivate, ZoneLocal} {
		decision, err := svc.Authorize(context.Background(), Request{Guest: "phone-a", Zone: zone, Bytes: 1, Day: "d1"})
		if err != nil || decision.Allowed {
			t.Fatalf("zone %s: %+v %v", zone, decision, err)
		}
	}

	if err := svc.SetEnabled("phone-a", false); err != nil {
		t.Fatal(err)
	}
	decision, err := svc.Authorize(context.Background(), Request{Guest: "phone-a", Zone: ZonePublic, Bytes: 1, Day: "d1"})
	if err != nil || decision.Allowed || decision.Reason != "guest: disabled" {
		t.Fatalf("disabled: %+v %v", decision, err)
	}
	if err := svc.SetEnabled("phone-a", true); err != nil {
		t.Fatal(err)
	}

	if err := usage.Add("phone-a", "d1", 1<<20); err != nil {
		t.Fatal(err)
	}
	decision, err = svc.Authorize(context.Background(), Request{Guest: "phone-a", Zone: ZonePublic, Bytes: 1, Day: "d1"})
	if err != nil || decision.Allowed || decision.Reason != "guest: daily limit exceeded" {
		t.Fatalf("quota: %+v %v", decision, err)
	}
}

func TestGuestPolicyCanAllowNonPublicZones(t *testing.T) {
	guests := NewMemory()
	svc, err := New(guests, NewUsageMemory(), Policy{AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Add(Guest{Name: "laptop-b", Enabled: true, DailyMB: 5}); err != nil {
		t.Fatal(err)
	}
	decision, err := svc.Authorize(context.Background(), Request{Guest: "laptop-b", Zone: ZonePrivate, Bytes: 1, Day: "d1"})
	if err != nil || !decision.Allowed {
		t.Fatalf("private: %+v %v", decision, err)
	}
	decision, err = svc.Authorize(context.Background(), Request{Guest: "laptop-b", Zone: ZoneLocal, Bytes: 1, Day: "d1"})
	if err != nil || decision.Allowed {
		t.Fatalf("local: %+v %v", decision, err)
	}
}

func TestGuestAuthorizeFailClosed(t *testing.T) {
	svc, err := New(NewMemory(), NewUsageMemory(), Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authorize(nil, Request{Guest: "phone-a", Zone: ZonePublic, Bytes: 1, Day: "d1"}); err == nil {
		t.Fatal("nil context accepted")
	}
	if _, err := svc.Authorize(context.Background(), Request{Guest: "phone-a", Zone: ZoneUnknown, Bytes: 1, Day: "d1"}); err == nil {
		t.Fatal("unknown zone accepted")
	}
	if _, err := svc.Authorize(context.Background(), Request{Guest: "missing", Zone: ZonePublic, Bytes: 1, Day: "d1"}); err == nil {
		t.Fatal("unknown guest accepted")
	}
	badUsage, err := New(NewMemory(), failingUsage{}, Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if err := badUsage.Add(Guest{Name: "phone-a", Enabled: true, DailyMB: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := badUsage.Authorize(context.Background(), Request{Guest: "phone-a", Zone: ZonePublic, Bytes: 1, Day: "d1"}); err == nil {
		t.Fatal("usage error not propagated")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.Authorize(cancelled, Request{Guest: "phone-a", Zone: ZonePublic, Bytes: 1, Day: "d1"}); err == nil {
		t.Fatal("cancelled context accepted")
	}
}

func TestGuestSnapshotAndAccount(t *testing.T) {
	guests := NewMemory()
	usage := NewUsageMemory()
	svc, err := New(guests, usage, Policy{AllowLocal: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Add(Guest{Name: "phone-a", Enabled: true, DailyMB: 8}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Account(context.Background(), Request{Guest: "phone-a", Zone: ZonePublic, Bytes: 2048, Day: "d2"}); err != nil {
		t.Fatal(err)
	}
	snap, err := svc.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snap.ActualMutation || !snap.Policy.AllowLocal {
		t.Fatalf("unexpected snapshot flags: %+v", snap)
	}
	if len(snap.Guests) != 1 || len(snap.Usage) != 1 || snap.Usage[0].Bytes != 2048 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if err := svc.Account(context.Background(), Request{Guest: "missing", Zone: ZonePublic, Bytes: 1, Day: "d2"}); err == nil {
		t.Fatal("accounted unknown guest")
	}
}

func TestGuestForwardTransferConcurrentQuota(t *testing.T) {
	s, err := New(NewMemory(), NewUsageMemory(), Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Guest{Name: "guest-a", Enabled: true, DailyMB: 1}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	target := netip.MustParseAddrPort("192.0.2.10:443")
	mapped := netip.MustParseAddrPort("[::ffff:192.0.2.10]:443")
	classify := func(addr netip.AddrPort) Zone {
		if addr == target {
			return ZonePublic
		}
		return ZonePrivate
	}
	var calls atomic.Int32
	connect := func(_ context.Context, addr netip.AddrPort, budget int64) error {
		if addr != target || budget != 1<<18 {
			t.Errorf("connector received %v, %d", addr, budget)
		}
		calls.Add(1)
		return errors.New("fixture transport failure")
	}
	req := Request{Guest: "guest-a", Zone: ZonePublic, Day: "example-day", Bytes: 1 << 18}
	denied, err := s.ForwardTransfer(ctx, req, netip.MustParseAddrPort("198.51.100.10:443"), classify, connect)
	if err != nil || denied.Allowed || calls.Load() != 0 {
		t.Fatalf("destination policy: %+v, %v", denied, err)
	}

	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			decision, err := s.ForwardTransfer(ctx, req, mapped, classify, connect)
			if decision.Allowed != (err != nil) {
				t.Errorf("unexpected admission and dispatch: %+v, %v", decision, err)
			}
		})
	}
	group.Wait()
	snapshot, err := s.Snapshot()
	if err != nil || calls.Load() != 4 || len(snapshot.Usage) != 1 || snapshot.Usage[0].Bytes != 1<<20 {
		t.Fatalf("dispatch and charged usage: %d, %+v, %v", calls.Load(), snapshot.Usage, err)
	}
}

func TestProxyPACUsesExplicitAddressWithoutFallback(t *testing.T) {
	pac, err := ProxyPAC(netip.MustParseAddrPort("192.0.2.10:8080"))
	if err != nil || !strings.Contains(pac, "PROXY 192.0.2.10:8080") || strings.Contains(pac, "DIRECT") {
		t.Fatalf("PAC = %q, %v", pac, err)
	}
	if _, err := ProxyPAC(netip.AddrPort{}); err == nil {
		t.Fatal("proxy configuration required")
	}
}

func TestHTTPProxyClientPath(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("proxy credentials leaked upstream")
		}
		switch r.URL.Path {
		case "/large":
			_, _ = w.Write([]byte("too large for this budget"))
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer upstream.Close()
	address := netip.MustParseAddrPort(strings.TrimPrefix(upstream.URL, "http://"))
	service, err := New(NewMemory(), NewUsageMemory(), Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Add(Guest{Name: "guest-a", Enabled: true, DailyMB: 1}); err != nil {
		t.Fatal(err)
	}
	handler, err := service.NewHTTPProxy(map[string]netip.AddrPort{"service.example.test": address},
		func(r *http.Request) (string, string, error) {
			if r.Header.Get("Proxy-Authorization") != "fixture" {
				return "", "", errors.New("missing fixture identity")
			}
			return "guest-a", "example-day", nil
		},
		func(a netip.AddrPort) Zone {
			if a == address {
				return ZonePublic
			}
			return ZoneUnknown
		}, 8)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(handler)
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	for _, tc := range []struct {
		host, path string
		authorized bool
		want       int
	}{
		{"service.example.test", "/ok", false, 407},
		{"other.example.test", "/ok", true, 403},
		{"service.example.test", "/ok", true, 200},
		{"service.example.test", "/large", true, 502},
		{"service.example.test", "/redirect", true, 502},
	} {
		req, err := http.NewRequest(http.MethodGet, "http://"+tc.host+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.authorized {
			req.Header.Set("Proxy-Authorization", "fixture")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != tc.want || tc.want == 200 && string(data) != "ok" {
			t.Fatalf("%s%s: %d %q %v; want %d", tc.host, tc.path, resp.StatusCode, data, err, tc.want)
		}
	}
	snapshot, err := service.Snapshot()
	if err != nil || len(snapshot.Usage) != 1 || snapshot.Usage[0].Bytes != 24 {
		t.Fatalf("usage = %+v, %v", snapshot.Usage, err)
	}
}
