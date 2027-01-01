package auth

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/voska/openbooks/internal/domain"
)

// TrustedProxyConfig authenticates requests arriving from a trusted reverse proxy
// (Cloudflare Access, Tailscale Serve/Nginx, Authelia, Authentik Forward Auth, Caddy).
type TrustedProxyConfig struct {
	CIDRs             []string
	EmailHeader       string
	NameHeader        string
	AutoProvisionRole domain.Role
}

// TrustedProxyMatcher validates peer IPs against explicit CIDR allowlists before trusting identity headers.
type TrustedProxyMatcher struct {
	prefixes          []netip.Prefix
	emailHeader       string
	nameHeader        string
	autoProvisionRole domain.Role
}

// ParseTrustedProxy compiles a TrustedProxyConfig. Returns nil (disabled) when CIDRs is empty.
func ParseTrustedProxy(cfg TrustedProxyConfig) (*TrustedProxyMatcher, error) {
	var prefixes []netip.Prefix
	for _, raw := range cfg.CIDRs {
		for _, part := range strings.Split(raw, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			if !strings.Contains(p, "/") {
				addr, err := netip.ParseAddr(p)
				if err != nil {
					return nil, fmt.Errorf("invalid trusted proxy IP/CIDR %q: %w", p, err)
				}
				p = netip.PrefixFrom(addr, addr.BitLen()).String()
			}
			pfx, err := netip.ParsePrefix(p)
			if err != nil {
				return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", p, err)
			}
			prefixes = append(prefixes, pfx)
		}
	}
	if len(prefixes) == 0 {
		return nil, nil
	}
	emailHdr := strings.TrimSpace(cfg.EmailHeader)
	if emailHdr == "" {
		emailHdr = "Remote-Email"
	}
	nameHdr := strings.TrimSpace(cfg.NameHeader)
	if nameHdr == "" {
		nameHdr = "Remote-Name"
	}
	return &TrustedProxyMatcher{
		prefixes:          prefixes,
		emailHeader:       emailHdr,
		nameHeader:        nameHdr,
		autoProvisionRole: cfg.AutoProvisionRole,
	}, nil
}

// IsTrustedPeer reports whether r.RemoteAddr falls inside a configured trusted proxy CIDR.
func (m *TrustedProxyMatcher) IsTrustedPeer(r *http.Request) bool {
	if m == nil || len(m.prefixes) == 0 || r == nil {
		return false
	}
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		host = h
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, pfx := range m.prefixes {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

// ExtractIdentity returns the reverse-proxy identity headers ONLY if the peer IP is trusted.
func (m *TrustedProxyMatcher) ExtractIdentity(r *http.Request) (email, displayName string, ok bool) {
	if !m.IsTrustedPeer(r) {
		return "", "", false
	}
	email = strings.TrimSpace(r.Header.Get(m.emailHeader))
	if email == "" {
		return "", "", false
	}
	displayName = strings.TrimSpace(r.Header.Get(m.nameHeader))
	return email, displayName, true
}

// AutoProvisionRole returns the optional JIT role for new trusted-proxy users.
func (m *TrustedProxyMatcher) AutoProvisionRole() domain.Role {
	if m == nil {
		return ""
	}
	return m.autoProvisionRole
}
