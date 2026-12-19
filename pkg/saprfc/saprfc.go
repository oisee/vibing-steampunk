// Package saprfc bridges vsp's system configuration to classic SAP RFC, using
// the SDK-free open-rfc-go client. An ADT system is described by an HTTP URL;
// RFC needs a gateway host and port instead, so the host defaults to the URL's
// host and the port to the gateway of the instance (3300 + system number). Both
// can be overridden per system (rfc_host / rfc_sysnr / rfc_port) or per command.
package saprfc

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/oisee/open-rfc-go/rfc"

	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// Params is a resolved RFC destination.
type Params struct {
	Host     string // gateway host
	Sysnr    string // two-digit instance number
	Port     int    // gateway port (3300 + sysnr unless overridden)
	Client   string
	User     string
	Password Secret
	Language string
	// Router is the SAProuter route prefix, ending in /H/ ("/H/router/H/"),
	// for a gateway that is reachable only through a SAProuter. Empty: dial
	// the gateway directly.
	Router string

	// Expect is the identity pin (see adt.IdentityPin). With one, Open
	// refuses a logon user or client that contradicts it before dialling,
	// and after logon refuses a system whose RFC_SYSTEM_INFO names another
	// SID. Nil: no check and no extra call.
	Expect *adt.IdentityPin
}

// Secret is a string that will not print itself. A logon password reaches a log
// or an error message by accident, never on purpose: one %v on a struct that
// happens to contain it is enough, and the struct grows the field long after
// the format string was written. Making the type refuse to render closes that
// whole class at compile time, and costs a conversion at the two places where
// the value is genuinely needed.
type Secret string

const redacted = "[redacted]"

func (Secret) String() string               { return redacted }
func (Secret) GoString() string             { return redacted }
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// Reveal returns the secret itself. Call it only where the value is handed to
// the protocol — never into a log, an error, or a rendered structure.
func (s Secret) Reveal() string { return string(s) }

// Input carries what vsp knows about a system plus any explicit overrides.
// Overrides win over the system's RFC settings, which win over the URL.
type Input struct {
	URL      string // ADT base URL, e.g. http://a4h.example:50000
	User     string
	Password string
	Client   string
	Language string

	// Per-system RFC settings (.vsp.json), including credentials that already
	// resolve from the RFC environment (SAP_USER/SAP_PASSWORD).
	RFCHost     string
	RFCSysnr    string
	RFCPort     int
	RFCUser     string
	RFCPassword string
	SAProuter   string

	// SAProuterEnv is SAP_SAPROUTER: below the flag, above .vsp.json.
	SAProuterEnv string

	// Per-command overrides (flags). They are command-line arguments, so they
	// never carry a route password (/W/): the process list would show it.
	HostFlag      string
	SysnrFlag     string
	PortFlag      int
	UserFlag      string
	SAProuterFlag string

	// Expect is carried into Params.Expect.
	Expect *adt.IdentityPin

	// TransportCmd says the system's ADT requests go through a transport
	// command: its URL may be a placeholder, so no RFC host is taken from it.
	TransportCmd bool
}

// Resolve turns an Input into RFC destination parameters.
func Resolve(in Input) (Params, error) {
	// A route is checked where it came from: a command-line flag may not carry
	// a password, .vsp.json and SAP_SAPROUTER may (like other passwords there).
	for _, r := range []struct {
		value, source string
		password      bool
	}{
		{in.HostFlag, "--rfc-host", false},
		{in.SAProuterFlag, "--saprouter", false},
		{in.SAProuterEnv, "SAP_SAPROUTER", true},
		{in.RFCHost, "rfc_host", true},
		{in.SAProuter, "saprouter", true},
	} {
		if err := checkRoute(r.value, r.source, r.password); err != nil {
			return Params{}, err
		}
	}
	host := firstNonEmpty(in.HostFlag, in.RFCHost)
	sysnr := firstNonEmpty(in.SysnrFlag, in.RFCSysnr)

	// A gateway behind a SAProuter is named by a route, as SAP Logon writes it
	// ("/H/router/H/host"). It may come whole in rfc_host, or as saprouter
	// beside a plain rfc_host; either way the route prefix goes to the
	// transport and only the last hop's host is dialled through it.
	router := firstNonEmpty(in.SAProuterFlag, in.SAProuterEnv, in.SAProuter)
	routedHost, routedPort, hostRouter, err := splitRoute(host)
	if err != nil {
		return Params{}, err
	}
	if hostRouter != "" {
		if router != "" && normalizeRouter(router) != hostRouter {
			return Params{}, fmt.Errorf("rfc_host carries the route %q and saprouter names %q; give the route once", RedactRoute(hostRouter), RedactRoute(router))
		}
		host, router = routedHost, hostRouter
	}
	router = normalizeRouter(router)

	if host == "" || sysnr == "" {
		uHost, uSysnr := fromURL(in.URL)
		if host == "" && uHost != "" && (in.TransportCmd || placeholderHost(uHost)) {
			return Params{}, fmt.Errorf("no RFC host: this system's ADT requests go through a transport command, and its URL host %q is not a gateway to dial; set rfc_host in .vsp.json or pass --rfc-host", uHost)
		}
		if host == "" {
			host = uHost
		}
		if sysnr == "" {
			sysnr = uSysnr
		}
	}
	if host == "" {
		return Params{}, fmt.Errorf("no RFC host: set rfc_host in .vsp.json, pass --rfc-host, or configure the system URL")
	}
	if sysnr == "" {
		sysnr = "00"
	}
	n, err := strconv.Atoi(sysnr)
	if err != nil || n < 0 || n > 99 {
		return Params{}, fmt.Errorf("invalid system number %q (expected 00..99)", sysnr)
	}

	port := in.PortFlag
	if port == 0 {
		port = in.RFCPort
	}
	if port == 0 {
		port = routedPort // a /S/<port> on the route's last hop
	}
	if port == 0 {
		port = 3300 + n // the instance's gateway
	}

	lang := strings.ToUpper(firstNonEmpty(in.Language, "EN"))
	// RFC logon may differ from the ADT logon: an explicit flag wins, then the
	// system's rfc_user/rfc_password (which already fall back to SAP_USER/
	// SAP_PASSWORD), then the ADT credentials for the same system.
	user := firstNonEmpty(in.UserFlag, in.RFCUser, in.User)
	password := firstNonEmpty(in.RFCPassword, in.Password)
	if user == "" || password == "" {
		return Params{}, fmt.Errorf("no RFC credentials: set rfc_user/rfc_password in .vsp.json, SAP_USER/SAP_PASSWORD, or the system's user/password")
	}
	return Params{
		Host:     host,
		Sysnr:    fmt.Sprintf("%02d", n),
		Port:     port,
		Client:   firstNonEmpty(in.Client, "001"),
		User:     user,
		Password: Secret(password),
		Language: lang[:1],
		Router:   router,
		Expect:   in.Expect,
	}, nil
}

// Open dials an RFC client for the resolved parameters.
func Open(ctx context.Context, p Params) (*rfc.Client, error) {
	return OpenWithTimeout(ctx, p, 0)
}

// OpenWithTimeout dials an RFC client that allows a single call to take up to
// timeout (zero keeps the library default). Raise it for calls that block
// server-side on purpose — a debugger listener holds its conversation for as
// long as it waits, and the client must not give up before the server does.
func OpenWithTimeout(ctx context.Context, p Params, timeout time.Duration) (*rfc.Client, error) {
	// The identity pin, before dialling: an RFC user or client that is not
	// the pinned one (an rfc_user, --rfc-user or a per-call user) never logs on.
	if p.Expect != nil {
		if err := p.Expect.CheckConfigured(p.User, p.Client); err != nil {
			return nil, fmt.Errorf("RFC logon: %w", err)
		}
	}
	c, err := dialRFC(ctx, p, timeout)
	if err != nil || p.Expect == nil {
		return c, err
	}
	// After logon, before any other call: the gateway may belong to another
	// system (another host or instance than the pin's). The logon itself
	// fixes client and user; RFC_SYSTEM_INFO says which system this is.
	sid, err := rfcSystemID(ctx, c)
	if err != nil {
		closeRFC(ctx, c)
		return nil, fmt.Errorf("identity pin %s: RFC_SYSTEM_INFO after logon failed, nothing else was called: %w", p.Expect, err)
	}
	id := adt.Identity{SID: strings.ToUpper(strings.TrimSpace(sid)), Client: p.Client, User: strings.ToUpper(p.User), Source: "RFC_SYSTEM_INFO"}
	if err := p.Expect.Check(id); err != nil {
		closeRFC(ctx, c)
		return nil, fmt.Errorf("RFC %s:%d: %w", p.Host, p.Port, err)
	}
	return c, nil
}

// The steps of a pinned logon, as variables so a test can stand in for a
// gateway.
var (
	dialRFC     = openRFC
	rfcSystemID = func(ctx context.Context, c *rfc.Client) (string, error) {
		r, err := c.Call(ctx, "RFC_SYSTEM_INFO", nil)
		if err != nil {
			return "", err
		}
		m, _ := r.Get("RFCSI_EXPORT").(map[string]any)
		return str(m["RFCSYSID"]), nil
	}
	closeRFC = func(ctx context.Context, c *rfc.Client) { _ = c.Close(ctx) }
)

func openRFC(ctx context.Context, p Params, timeout time.Duration) (*rfc.Client, error) {
	n, _ := strconv.Atoi(p.Sysnr)
	return rfc.Open(ctx, rfc.Destination{
		OperationTimeout: timeout,
		Host:             p.Host,
		Port:             p.Port,
		Service:          fmt.Sprintf("sapdp%02d", n),
		Client:           p.Client,
		User:             p.User,
		Password:         p.Password.Reveal(),
		Language:         p.Language,
		Router:           p.Router,
	})
}

// checkRoute refuses what SAP would refuse only at dial time, and what must not
// reach a command line: a route's tokens are H, S and W, uppercase as SAP
// requires ("H, S, and W must be uppercase"); the pre-4.0A password token /P/
// is not accepted anywhere; a /W/ password only where passwords belong
// (.vsp.json, SAP_SAPROUTER), never in a flag. The route itself is never quoted
// in the error: it may carry a password.
func checkRoute(route, source string, allowPassword bool) error {
	r := strings.TrimSpace(route)
	if !strings.HasPrefix(r, "/") {
		return nil // a plain host
	}
	parts := strings.Split(r, "/")
	for i := 1; i < len(parts); i += 2 {
		token := parts[i]
		switch {
		case token == "":
			if i == len(parts)-1 {
				return nil // a trailing slash: "/H/router/H/"
			}
			return fmt.Errorf("%s: invalid SAProuter route: an empty token", source)
		case token == "H" || token == "S":
		case token == "W":
			if !allowPassword {
				return fmt.Errorf("%s: a SAProuter route with a password (/W/) is not accepted on the command line, where the process list shows it; put the route in .vsp.json (saprouter or rfc_host) or in SAP_SAPROUTER", source)
			}
		case strings.EqualFold(token, "P"):
			return fmt.Errorf("%s: the route password token /P/ (before SAProuter 4.0A) is not accepted; use /W/ in .vsp.json or SAP_SAPROUTER", source)
		case strings.EqualFold(token, "H") || strings.EqualFold(token, "S") || strings.EqualFold(token, "W"):
			return fmt.Errorf("%s: SAProuter route tokens must be uppercase (H, S, W), as SAP requires; found /%s/", source, token)
		default:
			return fmt.Errorf("%s: invalid SAProuter route: unknown token /%s/ (expected H, S or W)", source, token)
		}
	}
	return nil
}

// routePassword matches a route password, for redaction: /W/ up to the next /.
var routePassword = regexp.MustCompile(`(?i)/W/[^/]*`)

// RedactRoute hides route passwords (/W/...) in a route or host for display:
// every vsp message that shows a route goes through it.
func RedactRoute(s string) string {
	return routePassword.ReplaceAllString(s, "/W/***")
}

// splitRoute takes an RFC host that may be a SAProuter route
// ("/H/router/H/host", "/H/router/S/3299/H/host/S/3300") apart: the prefix up to
// and including the last /H/ is the route through the routers, what follows is
// the gateway host, and a /S/ after it its port. A plain host comes back as it
// is, with no route. The route was checked by checkRoute: tokens are uppercase.
func splitRoute(host string) (target string, port int, router string, err error) {
	h := strings.TrimSpace(host)
	if !strings.HasPrefix(h, "/H/") {
		return h, 0, "", nil
	}
	i := strings.LastIndex(h, "/H/")
	if i == 0 {
		// "/H/host" alone: a route with no router in it is just the host.
		return splitHostPort(h[3:])
	}
	target, port, err = splitHostPortErr(h[i+3:])
	if err != nil {
		return "", 0, "", err
	}
	return target, port, h[:i+3], nil
}

func splitHostPort(s string) (string, int, string, error) {
	t, p, err := splitHostPortErr(s)
	return t, p, "", err
}

func splitHostPortErr(s string) (string, int, error) {
	j := strings.Index(s, "/S/")
	if j < 0 {
		return s, 0, nil
	}
	p, err := strconv.Atoi(s[j+3:])
	if err != nil || p <= 0 || p > 65535 {
		return "", 0, fmt.Errorf("invalid port %q in SAProuter route", RedactRoute(s[j+3:]))
	}
	return s[:j], p, nil
}

// normalizeRouter makes a router route end in /H/, the form the transport
// expects ("/H/router" and "/H/router/H/" both name the same route).
func normalizeRouter(r string) string {
	r = strings.TrimSpace(r)
	if r == "" {
		return ""
	}
	if !strings.HasSuffix(r, "/H/") {
		r = strings.TrimSuffix(r, "/") + "/H/"
	}
	return r
}

// fromURL extracts the host and, where the port follows a standard AS ABAP
// convention, the instance number: 80NN and 443NN (ICM HTTP/HTTPS) and 5NN00
// (the port layout used by the ABAP developer editions).
// SysnrFromURL derives the host and system number from an ADT base URL.
//
// Exported because two callers need the same derivation and the second one
// nearly reimplemented it: the rule is a convention about ICM ports, not a
// fact the system told us, and a second copy would be a second place to get
// the ranges wrong. Callers that show the number to a person should say it was
// derived.
func SysnrFromURL(raw string) (host, sysnr string) { return fromURL(raw) }

func fromURL(raw string) (host, sysnr string) {
	if raw == "" {
		return "", ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", ""
	}
	host = u.Hostname()
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return host, ""
	}
	switch {
	case port >= 8000 && port <= 8099:
		sysnr = fmt.Sprintf("%02d", port-8000)
	case port >= 44300 && port <= 44399:
		sysnr = fmt.Sprintf("%02d", port-44300)
	case port >= 50000 && port <= 59999 && port%100 == 0:
		sysnr = fmt.Sprintf("%02d", (port/100)%100)
	}
	return host, sysnr
}

// placeholderHost reports a host under the reserved .invalid top-level
// domain (RFC 2606), such as the sidecar.invalid placeholder of a transport
// command's URL: it never resolves, so it is never an RFC gateway.
func placeholderHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	return h == "invalid" || strings.HasSuffix(h, ".invalid")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
