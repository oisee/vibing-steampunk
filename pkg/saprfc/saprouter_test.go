package saprfc

import (
	"strings"
	"testing"
)

func routeInput() Input {
	return Input{URL: "https://gw.example.local:44300", User: "TESTUSER", Password: "p", Client: "100"}
}

// A gateway behind a SAProuter, named the way SAP Logon writes it: the route
// prefix goes to the transport, and only the last hop's host is dialled.
func TestResolve_RouteInRFCHost(t *testing.T) {
	in := routeInput()
	in.RFCHost = "/H/router.example.local/H/gw.example.local"
	in.RFCSysnr = "00"
	p, err := Resolve(in)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p.Router != "/H/router.example.local/H/" || p.Host != "gw.example.local" || p.Port != 3300 {
		t.Errorf("got router=%q host=%q port=%d, want /H/router.example.local/H/, gw.example.local, 3300", p.Router, p.Host, p.Port)
	}
}

// Router hops may carry their own service; the last hop's /S/ is the gateway port.
func TestResolve_RouteWithServicePorts(t *testing.T) {
	in := routeInput()
	in.RFCHost = "/H/r1.example.local/S/3299/H/r2.example.local/H/gw.example.local/S/3301"
	p, err := Resolve(in)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p.Router != "/H/r1.example.local/S/3299/H/r2.example.local/H/" || p.Host != "gw.example.local" || p.Port != 3301 {
		t.Errorf("got router=%q host=%q port=%d", p.Router, p.Host, p.Port)
	}
}

// saprouter beside a plain rfc_host, with or without the trailing /H/.
func TestResolve_RouterSetting(t *testing.T) {
	for _, r := range []string{"/H/router.example.local/H/", "/H/router.example.local", " /H/router.example.local/ "} {
		in := routeInput()
		in.RFCHost, in.SAProuter, in.RFCSysnr = "gw.example.local", r, "00"
		p, err := Resolve(in)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", r, err)
		}
		if p.Router != "/H/router.example.local/H/" || p.Host != "gw.example.local" {
			t.Errorf("saprouter %q: got router=%q host=%q", r, p.Router, p.Host)
		}
	}
}

// The flag wins over the system's saprouter, as the other flags do.
func TestResolve_RouterFlagWins(t *testing.T) {
	in := routeInput()
	in.RFCHost, in.RFCSysnr = "gw.example.local", "00"
	in.SAProuter, in.SAProuterFlag = "/H/old.example.local/H/", "/H/new.example.local/H/"
	p, err := Resolve(in)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p.Router != "/H/new.example.local/H/" {
		t.Errorf("router = %q, want the flag's", p.Router)
	}
}

// Without a route nothing changes: direct dial, as before.
func TestResolve_NoRouteIsDirect(t *testing.T) {
	in := routeInput()
	in.RFCSysnr = "00"
	p, err := Resolve(in)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p.Router != "" || p.Host != "gw.example.local" {
		t.Errorf("got router=%q host=%q, want no router and the URL host", p.Router, p.Host)
	}
}

func TestResolve_RouteRefusals(t *testing.T) {
	for _, tc := range []struct{ host, router, want string }{
		{"/H/router.example.local/P/secret/H/gw.example.local", "", "password"},
		{"/H/router.example.local/H/gw.example.local", "/H/other.example.local/H/", "give the route once"},
		{"/H/router.example.local/H/gw.example.local/S/notaport", "", "invalid port"},
	} {
		in := routeInput()
		in.RFCHost, in.SAProuter = tc.host, tc.router
		_, err := Resolve(in)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Resolve(host=%q router=%q) err = %v, want one mentioning %q", tc.host, tc.router, err, tc.want)
		}
	}
}

// A route repeated in both places is fine when it's the same route.
func TestResolve_SameRouteTwiceIsFine(t *testing.T) {
	in := routeInput()
	in.RFCHost, in.SAProuter, in.RFCSysnr = "/H/router.example.local/H/gw.example.local", "/H/router.example.local", "00"
	if _, err := Resolve(in); err != nil {
		t.Errorf("same route twice: %v", err)
	}
}

// A route password (/W/) belongs where other passwords are kept — .vsp.json and
// the environment — and reaches the transport from there.
func TestResolve_RoutePasswordFromConfigAndEnv(t *testing.T) {
	for _, set := range []func(*Input){
		func(in *Input) { in.RFCHost = "/H/router.example.local/W/s3cret/H/gw.example.local" },
		func(in *Input) { in.RFCHost, in.SAProuter = "gw.example.local", "/H/router.example.local/W/s3cret/H/" },
		func(in *Input) { in.RFCHost, in.SAProuterEnv = "gw.example.local", "/H/router.example.local/W/s3cret" },
	} {
		in := routeInput()
		in.RFCSysnr = "00"
		set(&in)
		p, err := Resolve(in)
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if p.Router != "/H/router.example.local/W/s3cret/H/" || p.Host != "gw.example.local" {
			t.Errorf("got router=%q host=%q", p.Router, p.Host)
		}
	}
}

// On the command line a password would show in the process list: refused, and
// the refusal never repeats it.
func TestResolve_RoutePasswordRefusedInFlags(t *testing.T) {
	for _, set := range []func(*Input){
		func(in *Input) { in.HostFlag = "/H/router.example.local/W/s3cret/H/gw.example.local" },
		func(in *Input) { in.SAProuterFlag = "/H/router.example.local/W/s3cret/H/" },
	} {
		in := routeInput()
		set(&in)
		_, err := Resolve(in)
		if err == nil || !strings.Contains(err.Error(), "command line") {
			t.Errorf("err = %v, want a refusal naming the command line", err)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("the refusal repeats the password: %v", err)
		}
	}
}

// The pre-4.0A /P/ is refused wherever it comes from.
func TestResolve_OldPasswordTokenRefusedEverywhere(t *testing.T) {
	for _, set := range []func(*Input){
		func(in *Input) { in.RFCHost = "/H/router.example.local/P/s3cret/H/gw.example.local" },
		func(in *Input) { in.SAProuterEnv = "/H/router.example.local/P/s3cret" },
		func(in *Input) { in.SAProuter = "/H/router.example.local/p/s3cret" },
	} {
		in := routeInput()
		set(&in)
		_, err := Resolve(in)
		if err == nil || !strings.Contains(err.Error(), "/P/") || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("err = %v, want a /P/ refusal without the password", err)
		}
	}
}

// SAP: "H, S, and W must be uppercase". A lowercase route used to pass here and
// fail only at dial time as an invalid route.
func TestResolve_LowercaseRouteTokensRefused(t *testing.T) {
	for _, r := range []string{"/h/router.example.local/h/gw.example.local", "/H/router.example.local/s/3299/H/gw.example.local", "/H/router.example.local/w/x/H/gw.example.local"} {
		in := routeInput()
		in.RFCHost = r
		_, err := Resolve(in)
		if err == nil || !strings.Contains(err.Error(), "uppercase") {
			t.Errorf("Resolve(%q) err = %v, want an uppercase refusal", r, err)
		}
	}
}

// Every message that shows a route hides its password.
func TestResolve_ConflictMessageRedactsPasswords(t *testing.T) {
	in := routeInput()
	in.RFCHost, in.SAProuter = "/H/router.example.local/W/s3cret/H/gw.example.local", "/H/other.example.local/W/0ther/H/"
	_, err := Resolve(in)
	if err == nil || !strings.Contains(err.Error(), "give the route once") {
		t.Fatalf("err = %v, want the conflict", err)
	}
	if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "0ther") || !strings.Contains(err.Error(), "/W/***") {
		t.Errorf("conflict message does not redact: %v", err)
	}
}

func TestRedactRoute(t *testing.T) {
	got := RedactRoute("/H/a.example.local/W/one/H/b.example.local/w/two/H/gw.example.local")
	if got != "/H/a.example.local/W/***/H/b.example.local/W/***/H/gw.example.local" {
		t.Errorf("RedactRoute = %q", got)
	}
}

// Precedence: the flag, then SAP_SAPROUTER, then .vsp.json.
func TestResolve_RouterPrecedence(t *testing.T) {
	in := routeInput()
	in.RFCHost, in.SAProuter, in.SAProuterEnv = "gw.example.local", "/H/config.example.local/H/", "/H/env.example.local/H/"
	if p, err := Resolve(in); err != nil || p.Router != "/H/env.example.local/H/" {
		t.Errorf("env over config: router=%q err=%v", p.Router, err)
	}
	in.SAProuterFlag = "/H/flag.example.local/H/"
	if p, err := Resolve(in); err != nil || p.Router != "/H/flag.example.local/H/" {
		t.Errorf("flag over env: router=%q err=%v", p.Router, err)
	}
}
