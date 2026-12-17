package embedded

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func apcHandlerSource(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "src", "zcl_vsp_apc_handler.clas.abap"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The handler finds its services beyond the four it always has, and only
// active classes named ZCL_VSP_*_SERVICE that implement ZIF_VSP_SERVICE: an
// arbitrary class cannot put itself on the WebSocket.
func TestAPCHandlerDiscoversServicesByNameAndInterface(t *testing.T) {
	src := apcHandlerSource(t)
	disc := strings.ToUpper(strings.Join(methodStatements(abapStatements(src), "DISCOVER_SERVICES"), "\n"))
	for _, want := range []string{
		"FROM SEOMETAREL",
		"REFCLSNAME = 'ZIF_VSP_SERVICE'",
		"RELTYPE = '1'",
		"VERSION = '1'",
		`CLSNAME LIKE 'ZCL\_VSP\_%\_SERVICE' ESCAPE '\'`,
		"ORDER BY CLSNAME",
		"CREATE OBJECT LO_SERVICE TYPE (LS_CLASS-CLSNAME)",
		"ADD_SERVICE( IO_SERVICE = LO_SERVICE IV_BUILTIN = ABAP_FALSE )",
	} {
		if !strings.Contains(disc, want) {
			t.Errorf("discover_services lacks %s:\n%s", want, disc)
		}
	}
	// The optional services are not named any more: they are found.
	up := strings.ToUpper(src)
	for _, name := range []string{"ZCL_VSP_GIT_SERVICE", "ZCL_VSP_TRANSPORT_SERVICE", "ZCL_VSP_FORM_SERVICE"} {
		if strings.Contains(up, name) {
			t.Errorf("the handler names %s; it should find it", name)
		}
	}
}

// A service class runs its constructor in every user's APC session, so only
// classes from the handler's own package (where vsp install put ZADT_VSP,
// whatever its name) and from the packages an administrator lists in TVARVC
// ZVSP_SERVICE_PACKAGES are taken. An empty list must not widen to every
// package: an empty range in IN matches all.
func TestAPCHandlerDiscoversOnlyInAllowedPackages(t *testing.T) {
	disc := strings.ToUpper(strings.Join(methodStatements(abapStatements(apcHandlerSource(t)), "DISCOVER_SERVICES"), "\n"))
	for _, want := range []string{
		"FROM TADIR",
		"OBJ_NAME = 'ZCL_VSP_APC_HANDLER'",
		"FROM TVARVC",
		"NAME = 'ZVSP_SERVICE_PACKAGES'",
		"OPTI = 'EQ'",
		"IF LT_PACKAGES IS INITIAL\nRETURN",
		"OBJ_NAME = @LS_CLASS-CLSNAME",
		"LV_PACKAGE NOT IN LT_PACKAGES",
	} {
		if !strings.Contains(disc, want) {
			t.Errorf("discover_services lacks %s:\n%s", want, disc)
		}
	}
	// The package is checked before the class is created: its constructor is
	// what must not run.
	if strings.Index(disc, "LV_PACKAGE NOT IN LT_PACKAGES") > strings.Index(disc, "CREATE OBJECT") {
		t.Error("discover_services must check the package before creating the class")
	}
	if strings.Contains(disc, "$ZADT_VSP") {
		t.Error("the handler's package is looked up, not named: vsp install takes any $ package")
	}
}

// One bad service must not take the bridge down: whatever its constructor or
// get_domain( ) raises, that class is skipped and named in the welcome.
func TestAPCHandlerSkipsAFailingService(t *testing.T) {
	stmts := abapStatements(apcHandlerSource(t))
	disc := strings.ToUpper(strings.Join(methodStatements(stmts, "DISCOVER_SERVICES"), "\n"))
	try := strings.Index(disc, "TRY")
	create := strings.Index(disc, "CREATE OBJECT LO_SERVICE")
	add := strings.Index(disc, "ADD_SERVICE( IO_SERVICE = LO_SERVICE")
	catch := strings.Index(disc, "CATCH CX_ROOT INTO")
	if try < 0 || create < 0 || add < 0 || catch < 0 || !(try < create && create < add && add < catch) {
		t.Fatalf("create and add_service (which calls get_domain) must sit in one TRY ... CATCH cx_root:\n%s", disc)
	}
	if !strings.Contains(disc[catch:], "ADD_SKIPPED(") {
		t.Error("a class that fails must be recorded as skipped")
	}
	start := strings.ToUpper(strings.Join(methodStatements(stmts, "IF_APC_WSP_EXTENSION~ON_START"), "\n"))
	if !strings.Contains(start, `"SKIPPED":`) || !strings.Contains(start, `"DUPLICATE_DOMAINS":`) {
		t.Errorf("the welcome must report skipped classes and duplicate domains:\n%s", start)
	}
	// The domain is read once, when the service is added; route_message,
	// on_start and on_close use the stored one, so a get_domain( ) that
	// raises later cannot break every request.
	for _, m := range []string{"ROUTE_MESSAGE", "IF_APC_WSP_EXTENSION~ON_START", "IF_APC_WSP_EXTENSION~ON_CLOSE"} {
		if body := strings.ToUpper(strings.Join(methodStatements(stmts, m), "\n")); strings.Contains(body, "GET_DOMAIN(") {
			t.Errorf("%s calls get_domain( ); use the domain stored by add_service", m)
		}
	}
	closeBody := strings.ToUpper(strings.Join(methodStatements(stmts, "IF_APC_WSP_EXTENSION~ON_CLOSE"), "\n"))
	if !strings.Contains(closeBody, "CATCH CX_ROOT") {
		t.Error("on_close must not let one service's on_disconnect stop the others")
	}
}

// A claim on a domain that is already served refuses only that domain. A
// built-in service keeps its domain and the class claiming it is skipped;
// two discovered services on one domain take that domain out, which then
// answers DUPLICATE_DOMAIN while every other domain is served.
func TestAPCHandlerDuplicateDomainRefusesOnlyThatDomain(t *testing.T) {
	stmts := abapStatements(apcHandlerSource(t))
	ctor := strings.ToUpper(strings.Join(methodStatements(stmts, "CLASS_CONSTRUCTOR"), "\n"))
	if strings.Contains(ctor, "APPEND") || strings.Count(ctor, "IV_BUILTIN = ABAP_TRUE") != 4 || !strings.Contains(ctor, "DISCOVER_SERVICES( )") {
		t.Errorf("class_constructor must add the four built-in services through add_service and then discover:\n%s", ctor)
	}
	add := strings.ToUpper(strings.Join(methodStatements(stmts, "ADD_SERVICE"), "\n"))
	builtin := strings.Index(add, "IF LS_KNOWN-BUILTIN = ABAP_TRUE")
	del := strings.Index(add, "DELETE GT_SERVICES WHERE DOMAIN = LV_DOMAIN")
	if builtin < 0 || del < 0 || builtin > del {
		t.Errorf("add_service must keep a built-in domain and take out only a domain two discovered services claim:\n%s", add)
	}
	if !strings.Contains(add, "INTO TABLE GT_DUPLICATES") || strings.Count(add, "CLASS_NAME(") < 2 {
		t.Errorf("add_service must record the duplicate domain with both classes:\n%s", add)
	}
	if strings.Contains(ctor, "RAISE") || strings.Contains(add, "RAISE") {
		t.Error("a duplicate must not raise from the class constructor: the class would be unusable for the session")
	}
	route := strings.ToUpper(strings.Join(methodStatements(stmts, "ROUTE_MESSAGE"), "\n"))
	if strings.HasPrefix(route, "IF GV_SERVICES_ERROR") || strings.Contains(route, "GV_SERVICES_ERROR") {
		t.Errorf("route_message must not refuse every request for one duplicate domain:\n%s", route)
	}
	dup := strings.Index(route, "READ TABLE GT_DUPLICATES")
	code := strings.Index(route, "IV_CODE = 'DUPLICATE_DOMAIN'")
	loop := strings.Index(route, "LOOP AT GT_SERVICES")
	if dup < 0 || code < dup || loop < code || !strings.Contains(route[dup:code], "DOMAIN = IS_MESSAGE-DOMAIN") ||
		!strings.Contains(route[code:loop], "\nRETURN\n") {
		t.Errorf("route_message must answer DUPLICATE_DOMAIN for a request to a duplicate domain, before the services:\n%s", route)
	}
	start := strings.ToUpper(strings.Join(methodStatements(stmts, "IF_APC_WSP_EXTENSION~ON_START"), "\n"))
	if strings.Contains(start, "DUPLICATE_DOMAIN'") && strings.Contains(start, "SEND_ERROR(") {
		t.Error("the welcome must succeed with duplicate domains listed, not fail")
	}
}
