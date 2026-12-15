package apitypes

import (
	"net"
	"strings"
)

// RoutingStep is the instruction to route a custom domain to the server: a CNAME to cnameTarget,
// or A/AAAA records for the server's addresses (DomainStatus.ServerAddresses; may be empty).
func RoutingStep(domain, cnameTarget string, serverAddresses []string) string {
	return "Point " + domain + " to " + cnameTarget + " with a CNAME, or use " + addressRecords(serverAddresses) + "."
}

// addressRecords names the A/AAAA records for the server's addresses, e.g. "A record 203.0.113.10
// and AAAA record 2001:db8::1", or "A/AAAA records for this server" when they aren't known.
func addressRecords(addrs []string) string {
	v4, v6 := SplitAddresses(addrs)
	var parts []string
	for _, rec := range []struct {
		typ   string
		addrs []string
	}{{"A", v4}, {"AAAA", v6}} {
		switch len(rec.addrs) {
		case 0:
		case 1:
			parts = append(parts, rec.typ+" record "+rec.addrs[0])
		default:
			parts = append(parts, rec.typ+" records "+strings.Join(rec.addrs, ", "))
		}
	}
	if len(parts) == 0 {
		return "A/AAAA records for this server"
	}
	return strings.Join(parts, " and ")
}

// SplitAddresses splits IP addresses into IPv4 (A records) and IPv6 (AAAA records). Anything
// that isn't an IP address is left out.
func SplitAddresses(addrs []string) (v4, v6 []string) {
	for _, a := range addrs {
		switch ip := net.ParseIP(a); {
		case ip == nil:
		case ip.To4() != nil:
			v4 = append(v4, a)
		default:
			v6 = append(v6, a)
		}
	}
	return v4, v6
}
