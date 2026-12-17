package fetcher

import (
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// RegistrableDomain is host's registrable domain (eTLD+1): what one
// cf_clearance covers, and what decides whether a 403 came from a
// site's own pages or from another host. A port and a trailing "." are
// dropped, in either order. An IP,
// localhost, or anything publicsuffix cannot split is returned whole.
func RegistrableDomain(host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = strings.TrimSuffix(h, ".")
	}
	host = strings.Trim(host, "[]")
	if net.ParseIP(host) != nil {
		return host
	}
	d, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return host
	}
	return d
}

// DomainOf is the registrable domain of rawURL's host, or rawURL
// itself when it does not parse to a host.
func DomainOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return rawURL
	}
	return RegistrableDomain(u.Host)
}
