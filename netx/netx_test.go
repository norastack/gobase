package netx_test

import (
	"fmt"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"

	"github.com/norastack/gobase/netx"
)

func ExampleDialAddress() {
	fmt.Println(netx.DialAddress("2001:db8::1", 443))
	// Output: [2001:db8::1]:443 <nil>
}

func TestAddresses(t *testing.T) {
	for _, value := range []string{"", ":80", "a:b", "::", "bad.example:0", "bad.example:65536", "host:", "[abc]:80", "127.0.0.256", "127.0.0.1:080", "0.0.0.0:80", "bad\r.example", "a..b", "host/a", "[fe80::1%eth0]:88"} {
		if _, err := netx.DialAddress(value, 80); err != netx.ErrAddress {
			t.Fatalf("%q: %v", value, err)
		}
	}
	if _, err := netx.DialAddress("a", 0); err != netx.ErrAddress {
		t.Fatal(err)
	}
	for value, want := range map[string]string{"example.org": "example.org:80", "localhost:8080": "localhost:8080", "127.0.0.1": "127.0.0.1:80", "::1": "[::1]:80", "[::1]:42": "[::1]:42"} {
		if got, err := netx.DialAddress(value, 80); got != want || err != nil {
			t.Fatal(value, got, err)
		}
	}
	for _, value := range []string{":0", "0.0.0.0:80", "[::]:0"} {
		if got, err := netx.ListenAddress(value); err != nil || got != value {
			t.Fatal(value, got, err)
		}
	}
	if _, err := netx.ListenAddress("host"); err != netx.ErrAddress {
		t.Fatal(err)
	}
	if _, err := netx.Peer("unknown:8080"); err != netx.ErrAddress {
		t.Fatal(err)
	}
}

func TestProxy(t *testing.T) {
	for _, bad := range []string{"0.0.0.0/0", "::/0", "::ffff:192.0.2.0/120", "192.0.2.1/24"} {
		if _, err := netx.NewProxies([]netip.Prefix{netip.MustParsePrefix(bad)}, 3); err != netx.ErrProxy {
			t.Fatal(bad, err)
		}
	}
	if _, err := netx.NewProxies(nil, 65); err != netx.ErrProxy {
		t.Fatal(err)
	}
	trusted := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	proxies, err := netx.NewProxies(trusted, 3)
	if err != nil {
		t.Fatal(err)
	}
	clear(trusted)
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "[::1]:80"
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	if ip, err := proxies.ClientIP(r); err != nil || ip.String() != "::1" {
		t.Fatal(ip, err)
	}
	r.RemoteAddr = "[::ffff:192.0.2.1]:80"
	for _, v := range [][]string{nil, {"bad, 198.51.100.1"}, {"192.0.2.1"}, {"198.51.100.1", "192.0.2.1"}, {"198.51.100.1, 192.0.2.1,192.0.2.2,192.0.2.3"}, {"198.51.100.1,"}} {
		r.Header["X-Forwarded-For"] = v
		if ip, err := proxies.ClientIP(r); ip.IsValid() || err != netx.ErrForwarded {
			t.Fatal(v, ip, err)
		}
	}
	r.Header.Set("X-Forwarded-For", "127.0.0.1, 2001:db8::1, 192.0.2.2")
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			if ip, err := proxies.ClientIP(r); err != nil || ip.String() != "2001:db8::1" {
				t.Error(ip, err)
			}
		})
	}
	wg.Wait()
}

func FuzzClientIP(f *testing.F) {
	network := netip.MustParsePrefix("10.0.0.0/8")
	p, err := netx.NewProxies([]netip.Prefix{network}, 4)
	if err != nil {
		f.Fatal(err)
	}
	f.Add("192.0.2.2, 10.0.0.4")
	f.Add("::ffff:10.1.1.1")
	f.Add(", 198.51.100.2")
	f.Fuzz(func(t *testing.T, chain string) {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("X-Forwarded-For", chain)
		r.RemoteAddr = "192.0.2.1:1234"
		if addr, err := p.ClientIP(r); err != nil || addr.String() != "192.0.2.1" {
			t.Fatal(addr, err)
		}
		r.RemoteAddr = "10.0.0.1:1234"
		addr, err := p.ClientIP(r)
		if err != nil {
			if addr.IsValid() || err != netx.ErrForwarded {
				t.Fatal(addr, err)
			}
		} else if !addr.IsValid() || addr.Zone() != "" || addr.Unmap().IsUnspecified() || network.Contains(addr.Unmap()) {
			t.Fatal("trusted or invalid client", addr)
		}
		r.Header.Add("X-Forwarded-For", "192.0.2.2")
		if _, err := p.ClientIP(r); err != netx.ErrForwarded {
			t.Fatal("ambiguous chain", err)
		}
	})
}
