package collie

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPeerAddrsDualStackAndBindingRespect(t *testing.T) {
	t.Parallel()

	dualIfaces := func() []lanIface {
		return []lanIface{
			{
				Name:  "lo",
				Flags: net.FlagUp | net.FlagLoopback,
				IPs:   []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
			},
			{
				Name:  "docker0",
				Flags: net.FlagUp,
				IPs:   []net.IP{net.ParseIP("172.17.0.1"), net.ParseIP("2001:db8:dead::1")},
			},
			{
				Name:  "br-1234abcd",
				Flags: net.FlagUp,
				IPs:   []net.IP{net.ParseIP("172.18.0.1"), net.ParseIP("fd00:dead::1")},
			},
			{
				Name:  "eth1",
				Flags: 0, // down interface must be ignored
				IPs:   []net.IP{net.ParseIP("10.99.99.99"), net.ParseIP("2001:db8:down::1")},
			},
			{
				Name:  "eth0",
				Flags: net.FlagUp,
				IPs: []net.IP{
					net.ParseIP("10.1.2.3"),
					net.ParseIP("169.254.10.20"), // IPv4 link-local -> excluded
					net.ParseIP("fe80::1"),       // IPv6 link-local -> excluded
					net.ParseIP("ff02::1"),       // IPv6 multicast -> excluded
					net.ParseIP("::1"),           // loopback -> excluded
					net.ParseIP("fd00::42"),      // ULA IPv6 -> included
					net.ParseIP("2001:db8::7"),   // global unicast IPv6 -> included
				},
			},
		}
	}

	t.Run("real_dual_stack_wildcard_listeners_append_routable_ipv6", func(t *testing.T) {
		for _, bind := range []string{":0", "0.0.0.0:0", "[::]:0"} {
			ln, err := net.Listen("tcp", bind)
			if err != nil {
				t.Skipf("listen %s unavailable: %v", bind, err)
			}
			tcp := ln.Addr().(*net.TCPAddr)
			ln.Close()
			if tcp.IP != nil && tcp.IP.To4() != nil {
				// Kernel forced AF_INET-only (e.g. IPv6 disabled or bindv6only=1).
				continue
			}

			srv := &Server{
				port:       tcp.Port,
				listenIP:   tcp.IP,
				publicURLs: []string{fmt.Sprintf("http://10.1.2.3:%d", tcp.Port)},
				lanIfaces:  dualIfaces,
			}
			got := srv.peerAddrs(httptest.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/super/peers", tcp.Port), nil))
			want := []string{
				fmt.Sprintf("http://10.1.2.3:%d", tcp.Port),
				fmt.Sprintf("http://[2001:db8::7]:%d", tcp.Port),
				fmt.Sprintf("http://[fd00::42]:%d", tcp.Port),
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("bind %s (tcp.IP=%v): peerAddrs = %v, want %v", bind, tcp.IP, got, want)
			}
			for _, a := range got {
				if strings.Contains(a, "fe80") || strings.Contains(a, "ff02") || strings.Contains(a, "dead") || strings.Contains(a, "127.0.0.1") || strings.Contains(a, "::1") {
					t.Fatalf("bind %s leaked excluded address %q in %v", bind, a, got)
				}
			}
		}
	})

	t.Run("dual_stack_many_ipv4_never_starves_ipv6", func(t *testing.T) {
		manyV4 := func() []lanIface {
			return []lanIface{
				{
					Name:  "eth0",
					Flags: net.FlagUp,
					IPs: []net.IP{
						net.ParseIP("10.1.2.3"),
						net.ParseIP("192.168.1.5"),
						net.ParseIP("172.20.1.2"),
						net.ParseIP("100.64.1.2"),
						net.ParseIP("203.0.113.5"),
						net.ParseIP("fe80::abcd"),
						net.ParseIP("fd00::99"),
						net.ParseIP("2001:db8::10"),
					},
				},
			}
		}
		srv := &Server{
			port:       7788,
			listenIP:   net.IPv6unspecified,
			publicURLs: []string{"https://hub.example.com"},
			lanIfaces:  manyV4,
		}
		got := srv.peerAddrs(nil)
		if len(got) != 4 {
			t.Fatalf("expected 4 dual-stack peerAddrs, got %v", got)
		}
		if got[0] != "https://hub.example.com" || got[1] != "http://10.1.2.3:7788" || got[3] != "http://[2001:db8::10]:7788" {
			t.Fatalf("expected -url + primary IPv4 + reserved global IPv6 slot, got %v", got)
		}
	})

	t.Run("specific_ipv4_binding_never_adds_ipv6", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Skipf("IPv4 loopback unavailable: %v", err)
		}
		tcp := ln.Addr().(*net.TCPAddr)
		ln.Close()

		// 127.0.0.1 without -url: only 127.0.0.1:<port>, zero NIC IPv6 or LAN IPv4.
		srvLoop := &Server{
			port:      tcp.Port,
			listenIP:  tcp.IP,
			lanIfaces: dualIfaces,
		}
		gotLoop := srvLoop.peerAddrs(httptest.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/super/peers", tcp.Port), nil))
		wantLoop := []string{fmt.Sprintf("http://127.0.0.1:%d", tcp.Port)}
		if !reflect.DeepEqual(gotLoop, wantLoop) {
			t.Fatalf("127.0.0.1 bind peerAddrs = %v, want %v", gotLoop, wantLoop)
		}

		// 127.0.0.1 with explicit -url (reverse proxy): only -url, zero NIC IPv6.
		srvProxy := &Server{
			port:       tcp.Port,
			listenIP:   tcp.IP,
			publicURLs: []string{"https://collie.example.com"},
			lanIfaces:  dualIfaces,
		}
		gotProxy := srvProxy.peerAddrs(httptest.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/super/peers", tcp.Port), nil))
		if !reflect.DeepEqual(gotProxy, []string{"https://collie.example.com"}) {
			t.Fatalf("127.0.0.1 bind + -url peerAddrs = %v", gotProxy)
		}

		// Specific non-loopback IPv4 (10.1.2.3:7788): only 10.1.2.3:7788, zero IPv6.
		srvV4 := &Server{
			port:      7788,
			listenIP:  net.ParseIP("10.1.2.3"),
			lanIfaces: dualIfaces,
		}
		gotV4 := srvV4.peerAddrs(nil)
		if !reflect.DeepEqual(gotV4, []string{"http://10.1.2.3:7788"}) {
			t.Fatalf("specific IPv4 bind peerAddrs = %v, want [http://10.1.2.3:7788]", gotV4)
		}

		// AF_INET-only wildcard (0.0.0.0): IPv4 only, zero IPv6.
		srvV4Wild := &Server{
			port:      7788,
			listenIP:  net.IPv4zero,
			lanIfaces: dualIfaces,
		}
		gotV4Wild := srvV4Wild.peerAddrs(nil)
		if !reflect.DeepEqual(gotV4Wild, []string{"http://10.1.2.3:7788"}) {
			t.Fatalf("IPv4-only wildcard bind peerAddrs = %v, want [http://10.1.2.3:7788]", gotV4Wild)
		}
	})

	t.Run("specific_ipv6_binding_and_pure_ipv6_container", func(t *testing.T) {
		srvBoundV6 := &Server{
			port:      7788,
			listenIP:  net.ParseIP("2001:db8::9"),
			lanIfaces: dualIfaces,
		}
		if got := srvBoundV6.peerAddrs(nil); !reflect.DeepEqual(got, []string{"http://[2001:db8::9]:7788"}) {
			t.Fatalf("specific IPv6 bind peerAddrs = %v", got)
		}

		pureV6Ifaces := func() []lanIface {
			return []lanIface{
				{Name: "lo", Flags: net.FlagUp | net.FlagLoopback, IPs: []net.IP{net.ParseIP("::1")}},
				{Name: "eth0", Flags: net.FlagUp, IPs: []net.IP{net.ParseIP("fe80::1"), net.ParseIP("fd12:3456::10"), net.ParseIP("2001:db8::42")}},
			}
		}
		srvPureV6 := &Server{
			port:      7788,
			listenIP:  net.IPv6unspecified,
			lanIfaces: pureV6Ifaces,
		}
		wantPureV6 := []string{"http://[2001:db8::42]:7788", "http://[fd12:3456::10]:7788"}
		if got := srvPureV6.peerAddrs(nil); !reflect.DeepEqual(got, wantPureV6) {
			t.Fatalf("pure IPv6 container peerAddrs = %v, want %v", got, wantPureV6)
		}
	})
}

func TestPeerSanitizeAndCompactIPv6Matrix(t *testing.T) {
	t.Parallel()

	validCases := []struct {
		in   string
		want string
	}{
		{"http://[2001:db8::1]:7788", "http://[2001:db8::1]:7788"},
		{"http://[2001:0DB8::1]:7788/", "http://[2001:db8::1]:7788"},
		{"https://[fd00::42]", "https://[fd00::42]"},
		{"https://[fd00::42]:8443/", "https://[fd00::42]:8443"},
		{"http://[::1]:18788", "http://[::1]:18788"},
		{"http://127.0.0.1:7788", "http://127.0.0.1:7788"},
		{"http://10.1.2.3:7788/", "http://10.1.2.3:7788"},
	}
	for _, tc := range validCases {
		got, ok := sanitizePeerURL(tc.in)
		if !ok || got != tc.want {
			t.Fatalf("sanitizePeerURL(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}

	invalidCases := []string{
		"http://[fe80::1]:7788",
		"http://[fe80::1%25eth0]:7788",
		"http://[2001:db8::1%25eth0]:7788",
		"http://[ff02::1]:7788",
		"http://[::]:7788",
		"http://0.0.0.0:7788",
		"http://169.254.1.2:7788",
		"http://2001:db8::1:7788",
		"http://[not-an-ip]:7788",
		"http://:7788",
		"http://[2001:db8::1]:7788/path",
	}
	for _, bad := range invalidCases {
		if got, ok := sanitizePeerURL(bad); ok {
			t.Fatalf("sanitizePeerURL(%q) expected reject, got %q", bad, got)
		}
	}

	compactCases := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "dual_stack_ipv4_plus_ula",
			in:   []string{"http://10.1.2.3:7788", "http://[fd00::42]:7788"},
			want: []string{"10.1.2.3:7788", "[fd00::42]:7788"},
		},
		{
			name: "dual_stack_ipv4_plus_global_and_ula_drops_link_local_and_loopback",
			in:   []string{"http://10.1.2.3:7788", "http://[fe80::1]:7788", "http://[::1]:7788", "http://[2001:db8::1]:7788", "http://[fd00::42]:7788"},
			want: []string{"10.1.2.3:7788", "[2001:db8::1]:7788", "[fd00::42]:7788"},
		},
		{
			name: "dual_stack_two_primary_plus_ipv6_caps_at_3",
			in:   []string{"https://hub.example.com", "http://10.1.2.3:7788", "http://192.168.1.5:7788", "http://[2001:db8::1]:7788", "http://[fd00::42]:7788"},
			want: []string{"https://hub.example.com", "10.1.2.3:7788", "[2001:db8::1]:7788"},
		},
		{
			name: "explicit_ipv6_url_first_preserves_order_with_ipv4",
			in:   []string{"https://[2001:db8::99]:8443", "http://[2001:db8::1]:7788", "http://10.1.2.3:7788", "http://192.168.1.5:7788"},
			want: []string{"https://[2001:db8::99]:8443", "10.1.2.3:7788", "192.168.1.5:7788"},
		},
		{
			name: "pure_ipv6_suppresses_ipv6_loopback",
			in:   []string{"http://[2001:db8::42]:7788", "http://[fd00::7]:7788", "http://[::1]:7788"},
			want: []string{"[2001:db8::42]:7788", "[fd00::7]:7788"},
		},
		{
			name: "ipv6_loopback_only_preserved",
			in:   []string{"http://[::1]:7788"},
			want: []string{"[::1]:7788"},
		},
		{
			name: "dual_loopback_preserves_both",
			in:   []string{"http://127.0.0.1:7788", "http://[::1]:7788"},
			want: []string{"127.0.0.1:7788", "[::1]:7788"},
		},
	}
	for _, tc := range compactCases {
		t.Run(tc.name, func(t *testing.T) {
			got := compactPeerAddrsForV2(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("compactPeerAddrsForV2(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}

	// Verify CreateInviteWithReset emits dual-stack IPv4 + [ipv6]:port inside compact v2 `a`.
	hub := newTestPeerHub(t, "DualStackHub")
	inv, err := hub.sup.peers.CreateInvite("advise", []string{
		"http://10.1.2.3:7788",
		"http://[fe80::1]:7788",
		"http://[fd00::42]:7788",
		"http://[::1]:7788",
	})
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	b64 := strings.TrimPrefix(inv.InviteCode, peerInvitePrefixV2)
	rawJSON, err := base64.RawURLEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("decode v2 b64: %v", err)
	}
	var wire peerInviteCompactV2
	if err := json.Unmarshal(rawJSON, &wire); err != nil {
		t.Fatalf("unmarshal compact v2: %v", err)
	}
	wantWire := []string{"10.1.2.3:7788", "[fd00::42]:7788"}
	if !reflect.DeepEqual(wire.A, wantWire) {
		t.Fatalf("compact v2 a = %v, want %v (json=%s)", wire.A, wantWire, rawJSON)
	}
	dec, err := decodePeerInvite(inv.InviteCode, time.Now())
	if err != nil {
		t.Fatalf("decodePeerInvite: %v", err)
	}
	wantExpanded := []string{"http://10.1.2.3:7788", "http://[fd00::42]:7788"}
	if !reflect.DeepEqual(dec.Addrs, wantExpanded) {
		t.Fatalf("decoded addrs = %v, want %v", dec.Addrs, wantExpanded)
	}
}

func newClosedIPv4URL(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp4: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return "http://" + addr
}

func newTestIPv6PeerHub(t *testing.T, name string, unreachableIPv4 string) *testPeerHub {
	t.Helper()
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	dir := t.TempDir()
	tok := "master-" + name + "-0123456789abcdef"
	srv := &Server{
		herdr: newHerdr(filepath.Join(dir, "herdr.sock"), name, dir),
		token: tok,
		home:  dir,
	}
	sup, err := newSuper(srv, dir)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("newSuper(%s): %v", name, err)
	}
	t.Cleanup(func() { _ = sup.db.Close() })
	srv.sup = sup
	srv.auths = newAuth(sup.db, tok)
	// This harness only has loopback listeners; allow invite generation so the
	// IPv6 failover path can be exercised end to end.
	sup.peers.allowLoopbackInvite = true
	if _, _, err := sup.peers.UpdateSettings(nil, &name); err != nil {
		_ = ln.Close()
		t.Fatalf("set hub name: %v", err)
	}

	ts := httptest.NewUnstartedServer(srv.Routes())
	ts.Listener = ln
	ts.Start()
	t.Cleanup(ts.Close)

	// Advertise unreachable IPv4 FIRST and live IPv6 SECOND to test instant failover.
	srv.publicURLs = []string{unreachableIPv4, ts.URL}

	return &testPeerHub{
		t:      t,
		dir:    dir,
		token:  tok,
		srv:    srv,
		sup:    sup,
		http:   ts,
		client: ts.Client(),
	}
}

func TestPeerIPv6FallbackPairApprovePingAndSend(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	deadV4A := newClosedIPv4URL(t)
	deadV4B := newClosedIPv4URL(t)
	hubA := newTestIPv6PeerHub(t, "DualStackA", deadV4A)
	hubB := newTestIPv6PeerHub(t, "IPv6PeerB", deadV4B)

	if !strings.HasPrefix(hubA.http.URL, "http://[::1]:") || !strings.HasPrefix(hubB.http.URL, "http://[::1]:") {
		t.Fatalf("expected IPv6 loopback URLs, got A=%q B=%q", hubA.http.URL, hubB.http.URL)
	}

	// 1) Hub A generates an invite containing BOTH unreachable IPv4 (first) and live IPv6 (second).
	resp, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
	if resp.StatusCode != 200 {
		t.Fatalf("invite A failed: %d %s", resp.StatusCode, raw)
	}
	var inv PeerInviteResult
	if err := json.Unmarshal(raw, &inv); err != nil {
		t.Fatalf("unmarshal invite: %v", err)
	}
	dec, err := decodePeerInvite(inv.InviteCode, time.Now())
	if err != nil {
		t.Fatalf("decode invite: %v", err)
	}
	if len(dec.Addrs) != 2 || dec.Addrs[0] != deadV4A || dec.Addrs[1] != hubA.http.URL {
		t.Fatalf("expected [deadV4A, liveIPv6A] in decoded invite, got %v", dec.Addrs)
	}

	// 2) Hub B pairs with Hub A's invite:
	//    - B fails fast on deadV4A and falls back to hubA.http.URL ([::1]:portA).
	//    - A's reverse probe fails fast on deadV4B and falls back to hubB.http.URL ([::1]:portB).
	resp, raw = hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{
		"invite_code": inv.InviteCode,
		"mode":        "advise",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("pair B->A over IPv6 fallback failed: %d %s", resp.StatusCode, raw)
	}
	var pairRes struct {
		OK      bool     `json:"ok"`
		Pending bool     `json:"pending"`
		Peer    PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &pairRes); err != nil || !pairRes.OK || !pairRes.Pending {
		t.Fatalf("unexpected pair response: %s", raw)
	}
	peerAOnB := pairRes.Peer.ID
	if pairRes.Peer.PrimaryAddr != hubA.http.URL {
		t.Fatalf("B must remember working IPv6 PrimaryAddr=%q, got %q (addrs=%v)", hubA.http.URL, pairRes.Peer.PrimaryAddr, pairRes.Peer.Addrs)
	}

	// Hub A must remember Hub B's working IPv6 address first from reverse probe.
	_, raw = hubA.doOwner("GET", "/api/super/peers", nil)
	var listA struct{ Peers []PeerView }
	if err := json.Unmarshal(raw, &listA); err != nil || len(listA.Peers) != 1 {
		t.Fatalf("GET peers A: %s", raw)
	}
	peerBOnA := listA.Peers[0].ID
	if listA.Peers[0].PrimaryAddr != hubB.http.URL {
		t.Fatalf("A must remember working IPv6 PrimaryAddr=%q after reverse probe, got %q (addrs=%v)", hubB.http.URL, listA.Peers[0].PrimaryAddr, listA.Peers[0].Addrs)
	}

	// 3) Hub A approves Hub B: activates over IPv6 and B retains working IPv6 first.
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/approve", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("approve B over IPv6 failed: %d %s", resp.StatusCode, raw)
	}
	_, raw = hubB.doOwner("GET", "/api/super/peers", nil)
	var listB struct{ Peers []PeerView }
	if err := json.Unmarshal(raw, &listB); err != nil || len(listB.Peers) != 1 || listB.Peers[0].Status != "active" {
		t.Fatalf("expected active peer on B after approve, got %s", raw)
	}
	if listB.Peers[0].PrimaryAddr != hubA.http.URL || !slices.Contains(listB.Peers[0].Addrs, deadV4A) {
		t.Fatalf("B after activate must keep working IPv6 first and preserve backup addrs: %+v", listB.Peers[0].Addrs)
	}

	// 4) Force unreachable IPv4 back to front on Hub A and verify PingPeer falls back to IPv6 and remembers it.
	staleAAddrs, _ := json.Marshal([]string{deadV4B, hubB.http.URL})
	if _, err := hubA.sup.db.Exec(`UPDATE peers SET addrs=? WHERE id=?`, string(staleAAddrs), peerBOnA); err != nil {
		t.Fatalf("seed stale addrs on A: %v", err)
	}
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/ping", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("ping A->B failed: %d %s", resp.StatusCode, raw)
	}
	var pingRes PeerPingResult
	if err := json.Unmarshal(raw, &pingRes); err != nil || !pingRes.OK || pingRes.Addr != hubB.http.URL {
		t.Fatalf("ping A->B expected IPv6 fallback to %q, got %+v", hubB.http.URL, pingRes)
	}
	reloadedBOnA, _ := hubA.sup.peers.GetPeer(peerBOnA)
	if reloadedBOnA == nil || len(reloadedBOnA.Addrs) < 2 || reloadedBOnA.Addrs[0] != hubB.http.URL {
		t.Fatalf("PingPeer must promote working IPv6 to Addrs[0], got %+v", reloadedBOnA)
	}

	// 5) Force unreachable IPv4 back to front on Hub B and verify bidirectional SendToPeer falls back to IPv6 and remembers it.
	staleBAddrs, _ := json.Marshal([]string{deadV4A, hubA.http.URL})
	if _, err := hubB.sup.db.Exec(`UPDATE peers SET addrs=? WHERE id=?`, string(staleBAddrs), peerAOnB); err != nil {
		t.Fatalf("seed stale addrs on B: %v", err)
	}
	resp, raw = hubB.doOwner("POST", "/api/super/peers/"+peerAOnB+"/send", map[string]any{
		"topic_id":       "ipv6-check",
		"kind":           "ask",
		"subject":        "dual-stack connectivity check",
		"body":           "hello over IPv6 fallback",
		"confirm":        true,
		"approval_token": hubB.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("send B->A over IPv6 fallback failed: %d %s", resp.StatusCode, raw)
	}
	var sendBA PeerSendResult
	if err := json.Unmarshal(raw, &sendBA); err != nil || !sendBA.OK || sendBA.Addr != hubA.http.URL {
		t.Fatalf("send B->A expected IPv6 addr %q, got %+v", hubA.http.URL, sendBA)
	}
	reloadedAOnB, _ := hubB.sup.peers.GetPeer(peerAOnB)
	if reloadedAOnB == nil || len(reloadedAOnB.Addrs) < 2 || reloadedAOnB.Addrs[0] != hubA.http.URL {
		t.Fatalf("SendToPeer must promote working IPv6 to Addrs[0], got %+v", reloadedAOnB)
	}

	// Reply A -> B over IPv6 as well.
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/send", map[string]any{
		"kind":           "reply",
		"in_reply_to":    sendBA.MsgID,
		"body":           "ack over IPv6",
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("reply A->B over IPv6 failed: %d %s", resp.StatusCode, raw)
	}
	var sendAB PeerSendResult
	if err := json.Unmarshal(raw, &sendAB); err != nil || !sendAB.OK || sendAB.Addr != hubB.http.URL || sendAB.TopicID != "ipv6-check" {
		t.Fatalf("reply A->B expected IPv6 addr %q on topic ipv6-check, got %+v", hubB.http.URL, sendAB)
	}
}
