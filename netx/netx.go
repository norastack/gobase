// Package netx validates dial/listen addresses and resolves client IPs only
// through explicitly trusted proxy networks. It does not perform DNS lookups.
package netx

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	ErrAddress   = errors.New("netx: invalid address")
	ErrProxy     = errors.New("netx: invalid proxy configuration")
	ErrForwarded = errors.New("netx: invalid or missing forwarded address")
)

var dnsLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

func validHost(host string, listen bool) bool {
	if host == "" {
		return listen
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == "" && (listen || !addr.Unmap().IsUnspecified())
	}
	if len(host) > 253 || strings.Trim(host, ".0123456789") == "" {
		return false
	}
	for _, part := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(part) {
			return false
		}
	}
	return true
}

func address(value string, defaultPort uint16, listen bool) (string, error) {
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		if listen || defaultPort == 0 {
			return "", ErrAddress
		}
		host = value
		port = strconv.Itoa(int(defaultPort))
	} else if net.JoinHostPort(host, port) != value {
		return "", ErrAddress
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || strconv.Itoa(int(n)) != port || !listen && n == 0 || !validHost(host, listen) {
		return "", ErrAddress
	}
	return net.JoinHostPort(host, port), nil
}

// DialAddress preserves explicit nonzero ports and appends defaultPort to a
// bare IP literal or DNS name. A zero default requires an explicit port.
func DialAddress(value string, defaultPort uint16) (string, error) {
	return address(value, defaultPort, false)
}

// ListenAddress requires a port and permits an empty host or port zero for
// explicit wildcard listening and OS allocation.
func ListenAddress(value string) (string, error) { return address(value, 0, true) }

// Peer extracts the socket peer from a literal IP:port, ignoring all headers.
func Peer(remote string) (netip.Addr, error) {
	peer, err := netip.ParseAddrPort(remote)
	if err != nil || peer.Port() == 0 || peer.Addr().Zone() != "" || peer.Addr().Unmap().IsUnspecified() {
		return netip.Addr{}, ErrAddress
	}
	return peer.Addr(), nil
}

// Proxies is immutable after construction. Its zero value trusts no proxy.
type Proxies struct {
	trusted []netip.Prefix
	maxHops int
}

// NewProxies accepts explicit canonical CIDRs and a 1..64 address limit.
// Wildcard trust and IPv4-mapped IPv6 prefixes are rejected.
func NewProxies(trusted []netip.Prefix, maxHops int) (Proxies, error) {
	if len(trusted) == 0 || maxHops <= 0 || maxHops > 64 {
		return Proxies{}, ErrProxy
	}
	for _, p := range trusted {
		if !p.IsValid() || p.Bits() == 0 || p != p.Masked() || p.Addr().Is4In6() {
			return Proxies{}, ErrProxy
		}
	}
	return Proxies{trusted: slices.Clone(trusted), maxHops: maxHops}, nil
}

func (p Proxies) contains(addr netip.Addr) bool {
	for _, network := range p.trusted {
		if network.Contains(addr.Unmap()) {
			return true
		}
	}
	return false
}

// ClientIP returns the direct peer unless it is explicitly trusted. A trusted
// peer must supply a single well-formed X-Forwarded-For chain. The rightmost
// address outside the trusted networks is the client. All-trusted chains fail.
func (p Proxies) ClientIP(r *http.Request) (netip.Addr, error) {
	if r == nil {
		return netip.Addr{}, ErrAddress
	}
	peer, err := Peer(r.RemoteAddr)
	if err != nil || !p.contains(peer) {
		return peer, err
	}
	var line string
	count := 0
	for name, values := range r.Header {
		if strings.EqualFold(name, "X-Forwarded-For") {
			if len(values) != 1 {
				return netip.Addr{}, ErrForwarded
			}
			count++
			line = values[0]
		}
	}
	if count != 1 || len(line) > 4096 || strings.Count(line, ",") >= p.maxHops {
		return netip.Addr{}, ErrForwarded
	}
	var client netip.Addr
	for part := range strings.SplitSeq(line, ",") {
		addr, err := netip.ParseAddr(strings.Trim(part, " \t"))
		if err != nil || addr.Zone() != "" || addr.Unmap().IsUnspecified() {
			return netip.Addr{}, ErrForwarded
		}
		if !p.contains(addr) {
			client = addr
		}
	}
	if !client.IsValid() {
		return netip.Addr{}, ErrForwarded
	}
	return client, nil
}
