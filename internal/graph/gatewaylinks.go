package graph

import (
	"net"
	"slices"
	"strings"
)

// gwLink is an Open link on a gateway, before it is placed on its node.
type gwLink struct {
	Link
	at      place
	gateway string // the gateway's service name
}

// gatewayLinks are the pages a browser reaches through the ingress and API
// gateways' HTTP listeners: one link per service on an ingress listener,
// and one per HTTP route on an API gateway listener. Each carries the
// Host the gateway routes on. TCP (and HTTP/2, gRPC) listeners get none:
// there's no page to open.
func gatewayLinks(entries []dcEntry) []gwLink {
	var out []gwLink
	for _, de := range entries {
		e, here := de.e, place{de.dc, de.partition}
		switch e.Kind {
		case "ingress-gateway":
			for _, l := range e.Listeners {
				if !strings.EqualFold(l.Protocol, "http") {
					continue
				}
				scheme := "http"
				if e.TLS.Enabled || (l.TLS != nil && l.TLS.Enabled) {
					scheme = "https"
				}
				for _, s := range l.Services {
					if s.Name == "" || s.Name == "*" {
						continue
					}
					out = append(out, gwLink{
						Link: Link{Name: s.Name, Port: l.Port, Scheme: scheme, Path: "/", Host: ingressHost(s.Name, s.Namespace, s.Hosts)},
						at:   here, gateway: e.Name,
					})
				}
			}
		case "api-gateway":
			for _, l := range e.Listeners {
				if !strings.EqualFold(l.Protocol, "http") {
					continue
				}
				scheme := "http"
				if l.TLS != nil && len(l.TLS.Certificates) > 0 {
					scheme = "https"
				}
				for _, r := range routesTo(entries, here, e.Name, l.Name) {
					var svcs []string
					for _, rule := range r.Rules {
						for _, s := range rule.Services {
							if s.Name != "" && !slices.Contains(svcs, s.Name) {
								svcs = append(svcs, s.Name)
							}
						}
					}
					if len(svcs) == 0 {
						continue
					}
					name := l.Name
					if name == "" {
						name = ":" + itoa(l.Port)
					}
					out = append(out, gwLink{
						Link: Link{Name: name + " → " + strings.Join(svcs, ", "), Port: l.Port, Scheme: scheme, Path: routePath(r), Host: routeHost(svcs[0], l.Hostname, r.Hostnames)},
						at:   here, gateway: e.Name,
					})
				}
			}
		}
	}
	return out
}

// routesTo are the HTTP routes attached to a gateway's listener, in the
// gateway's dc and partition.
func routesTo(entries []dcEntry, here place, gateway, listener string) []entry {
	var out []entry
	for _, de := range entries {
		if de.e.Kind != "http-route" || de.dc != here.dc || partName(de.partition) != partName(here.partition) {
			continue
		}
		for _, p := range de.e.Parents {
			if (p.Kind == "api-gateway" || p.Kind == "") && p.Name == gateway && (p.SectionName == "" || p.SectionName == listener) {
				out = append(out, de.e)
				break
			}
		}
	}
	return out
}

// ingressHost is the Host an ingress gateway routes to a service on: its
// first host ("" when it takes any), else Consul's default
// <service>.ingress.* (with the namespace on Enterprise).
func ingressHost(svc, ns string, hosts []string) string {
	for _, h := range hosts {
		if h == "*" {
			return ""
		}
	}
	if len(hosts) > 0 {
		return concrete(hosts[0], svc)
	}
	if ns != "" && ns != "default" {
		return svc + ".ingress." + ns + ".consul"
	}
	return svc + ".ingress.consul"
}

// routeHost is the Host an API gateway routes a request to a route on:
// the route's first hostname, else the listener's; "" when neither names
// one, so any Host matches.
func routeHost(svc, listener string, route []string) string {
	for _, h := range append(route, listener) {
		if h != "" && h != "*" {
			return concrete(h, svc)
		}
	}
	return ""
}

// concrete turns a host pattern into a name that matches it: a leading
// wildcard label becomes the service's name, and a port is dropped.
func concrete(h, svc string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	if rest, ok := strings.CutPrefix(h, "*."); ok {
		h = svc + "." + rest
	}
	return strings.ToLower(h)
}

// routePath is where a route's page is: "/" when any rule takes it (or
// has no matches), else the first rule's path.
func routePath(r entry) string {
	first := ""
	for _, rule := range r.Rules {
		if len(rule.Matches) == 0 {
			return "/"
		}
		for _, m := range rule.Matches {
			v := m.Path.Value
			if v == "" || v == "/" {
				return "/"
			}
			if first == "" && strings.HasPrefix(v, "/") && !strings.EqualFold(m.Path.Match, "regex") {
				first = v
			}
		}
	}
	if first == "" {
		return "/"
	}
	return first
}
