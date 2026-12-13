# Extensions

An extension adds `SAP()` actions to vsp from a Go module of its own, for
object types and workflows that do not belong in vsp's core. It is compiled
into a binary of its own; the release binary carries none and is unchanged.

```go
package main

import (
	"github.com/oisee/vibing-steampunk/pkg/vsp"

	"example.com/vsp-forms/forms"
)

func main() { vsp.Run(forms.New()) }
```

That binary has every built-in command and action, plus the extensions'.
Several extensions combine: `vsp.Run(a.New(), b.New())`.

## Writing one

An extension implements `mcpext.Extension` (package `pkg/mcpext`): a name, a
help text, and its actions. Each `mcpext.Action` declares

- `Action` and `Type` -- the call it serves, `SAP(action="read", target="SEGM <name>")`;
  `Type` is empty for an action without a target;
- `Class` -- `Read`, `Mutate` or `Execute`, what it does to the system;
- `Op` -- the operation the safety configuration is checked against: a read
  operation for `Read`, one that changes the system (`OpCreate`, `OpUpdate`,
  `OpDelete`, `OpActivate`, `OpWorkflow`, or `OpTransport`, which also needs
  `--enable-transports`) for `Mutate` and `Execute`;
- `Handler` -- the code, called with the object name and the call's params.

## The Env

The handler gets an `mcpext.Env` bound to the action being run. It is the
only way an extension reaches SAP; it hands out no ADT or RFC client, no HTTP
client, cookie, credential or safety configuration.

```go
type Env interface {
    ADT(ctx context.Context, req Request) (*Response, error)            // raw ADT, read-only
    CreateObject(ctx context.Context, req CreateRequest) error
    WriteSource(ctx context.Context, req WriteRequest) (*WriteResult, error)
    Activate(ctx context.Context, objectURL, name string) (*ActivateResult, error)
    Delete(ctx context.Context, objectURL, transport string) error
    RFC(ctx context.Context, fm string, params map[string]any) (map[string]any, error)
    RunJob(ctx context.Context, job JobRequest) (*JobResult, error)
    System() SystemInfo
    Setting(key string) (json.RawMessage, bool)
    Logf(format string, args ...any)
}
```

- `ADT` sends one **read** request on the server's own ADT session: GET,
  HEAD, or one of the core's read POSTs, for every class. `Request` has a
  method, a local `/sap/bc/adt/` path (no `..`, no host, no percent escape
  but `%2f`), a query (no
  `sap-*` parameter: client, user and language are the server's), a body,
  only the `Accept` and `Content-Type` headers, and `Stateful`. The
  `Response` carries the status, the body, and only these headers:
  `Content-Type`, `Content-Length`, `Location`, `ETag`, `Last-Modified`, and
  `sap-adt-*` headers that carry no cookie, token, session or auth material.
  Set-Cookie and the CSRF token stay with the core.
- **Raw ADT is read-only.** An extension writes to the repository only
  through the typed methods, which call the core's own client methods, the
  ones behind the built-in tools:
  - `CreateObject` is the core's `CreateObject` (`CreateRequest`: ADT type
    such as `PROG/P`, name, package, description, transport, parent);
  - `WriteSource` is the core's `WriteSource`: lock, write, unlock and
    activate in one call, with mode `upsert` (default), `create` or `update`;
  - `Activate` activates one object, behind the full mutation gate
    (activation operation, then the package of the object). Its object URL
    must be a plain ADT path, and neither it nor the name may hold `"`, `<`,
    `>`, `&`, `'` or a backslash;
  - `Delete` is the core's gated delete: lock, DELETE, unlock.

  So `checkMutation`, the package allowlist, the transport checks, the lock
  session (#91) and the core's own operation types apply exactly as for the
  built-in tools.
- `RFC` calls one function module on the server's own gateway with its own
  logon. There is no host, system number or destination override.
- `RunJob` runs a report as a background job through the core's XBP job
  runner (the one behind `SAP(action="rfc", op=run)`), cleanup included.
- `System` gives the SID (when pinned with `--expect` or verified), client
  and user. It sends nothing.
- `Setting(key)` returns `systems.<system>.extensions.<extension>.<key>` from
  `.vsp.json` for the server's own system, read-only. Another extension's
  block is not reachable.
- `Logf` writes a line to stderr under `--verbose`.

An extension may implement `Versioned` to show its version in `info` and
`--version`. `mcpext.APIVersion` is informational; there is no runtime
handshake, because an extension is compiled against the vsp it runs in.

`pkg/mcpext` also has parameter and result helpers, and
`pkg/mcpext/mcpexttest` a fake Env that records every call, typed writes in
`WriteCalls`. Set its `Action` to apply the core's class rules (below) in a
handler test. `mcpexttest.Check(t, exts...)` puts extensions through
registration, the `--read-only` routing, help, and one run of each Read
handler on a gated fake Env.

## The gates

The core runs every check; an extension cannot skip one. Before the handler,
`--read-only` refuses a `Mutate` or `Execute` action and the declared `Op`
goes through `--allowed-ops`/`--disallowed-ops`. Then each Env call is
checked again, against the declared `Class` and `Op` of the action that is
running. The checks happen before anything is sent.

| Call | Read action | Mutate or Execute action |
|------|-------------|--------------------------|
| `ADT` | GET and HEAD, plus a core list of read POSTs (data preview, check runs, where-used, node structure, navigation, pretty printer, type hierarchy, code completion), matched without case. Anything else is refused. Data preview also needs `OpFreeSQL`, so `--block-free-sql` refuses it. A path under `/sap/bc/adt/cts/` (any case) needs the transport read permission (`--enable-transports` or `--allow-transportable-edits`). | The same: raw ADT is read-only for every class. |
| `CreateObject`, `WriteSource`, `Activate`, `Delete` | Refused. | The declared `Op`, then the core method's own gate: its operation (`C`, `U`, `A`, `D`: so `--disallowed-ops A` refuses `Activate` whatever the action declared), `--read-only`, the package allowlist (resolved from the object, fail closed), and the transport (`--allow-transportable-edits`, `--allowed-transports`). |
| `RFC` | Only `RFC_PING`, `RFC_SYSTEM_INFO`, `RFC_GET_FUNCTION_INTERFACE`, `DDIF_FIELDINFO_GET` and `RFC_READ_TABLE`. | Any function module not on the denylists, after the declared `Op` and `OpWorkflow` (as for `SAP(action="rfc", op=call)`). Refused under `--allowed-packages`: a function module call cannot be checked against a package, so it fails closed. |
| `RunJob` | Refused. | Execute only, and checked as `OpWorkflow`: refused under `--read-only` and with `--disallowed-ops W`. Refused under `--allowed-packages`: a job runs whatever its report does, in any package (a scratch report written to `$TMP` and then run could do anything), so it fails closed. Never an import-dispatcher report (below). |

For every class, an RFC name is trimmed, upper-cased and must match
`^[A-Z0-9_/]+$`. `RFC_READ_TABLE` with non-empty `OPTIONS` is a free query
and checks `OpFreeSQL`. Function modules that run code, commands, jobs or
transactions they are handed, or write programs, are refused for every
class: `RFC_ABAP_INSTALL_AND_RUN(_EX)`, `SXPG_COMMAND_EXECUTE(_LONG)`,
`SXPG_CALL_SYSTEM`, every `BAPI_XBP_*` (background jobs go through
`RunJob`), `JOB_OPEN`, `JOB_SUBMIT`, `JOB_CLOSE`,
`SUBST_START_REPORT_IN_BATCH`, anything containing `CALL_TRANSACTION`,
`RPY_*_INSERT`, `RPY_*_UPDATE` and other program writers
(`RS_FUNCTIONMODULE_INSERT`, `RS_FUNCTION_POOL_INSERT`, `INSERT_REPORT`).
Programs are written through `WriteSource`.

These denylists are exact names (plus the `BAPI_XBP_`, `CALL_TRANSACTION`
and `RPY_` patterns named above) and best-effort: they catch the generic
entry points vsp knows of, not every function module that could do the same
thing. They are mistake prevention for trusted code, not a sandbox.

The declared `Op` is validated when vsp starts. A Read action declares a read
operation (`OpRead`, `OpSearch`, `OpQuery`, `OpFreeSQL`, `OpIntelligence`).
A Mutate or Execute action declares one that `--read-only` blocks
(`OpCreate`, `OpUpdate`, `OpDelete`, `OpActivate`, `OpWorkflow`), or
`OpTransport`, which also needs `--enable-transports`.

### vsp never runs a transport import

These function modules start or schedule an import and are refused for every
class, before any other check and before logon, whatever the flags say:
`CTS_API_IMPORT_CHANGE_REQUEST`, `TMS_MGR_IMPORT_TR_REQUEST`,
`TMS_UI_IMPORT_TR_REQUEST`, `TMS_TP_IMPORT` and `TRINT_TP_INTERFACE` (raw
tp, import included). The reports that drive an import, `RDDIMPDP` and
`RDDIMPDP_CLIENT_<nnn>`, are refused the same way on every report and job
path. The lists are exact, not a pattern: reading the import queue (for
example `TMS_MGR_READ_IMPORT_QUEUE`) and adding a request to it (for example
`TMS_MGR_FORWARD_TR_REQUEST`) are not imports, and only the ordinary class
gates apply to them. The import itself stays a human step in STMS.

The same lists guard the built-in `SAP(action="rfc", op=call)` and
`op=run`, `vsp rfc call` and `vsp rfc run`, `CallRFC` and `RunReport` over
ZADT_VSP, and the XBP job runner itself. An extension that imports
transports cannot be served by v0, and that is intended.

## Other guarantees

- **Built-ins come first.** Extension actions are tried after every built-in
  router. An extension that declares a type or action a built-in router
  matches, or the same name or action as another extension, stops `vsp.Run`
  with an error naming both parties. Nothing depends on argument order.
- **The read-only invariant covers extensions.** `TestReadOnlyInvariant`
  registers a fake extension and walks its actions by their declared class,
  as it walks the built-in ones. Its Read action tries to write through the
  Env, and the invariant fails if any of those writes reaches SAP.
- **Help.** `SAP(action="help")` lists the extensions;
  `SAP(action="help", target="<name>")` shows an extension's help and actions.
  An extension cannot be named after a built-in help topic or alias (`tips`,
  `best_practices`, `overview`, ...): `vsp.Run` refuses it, and the built-in
  topic is answered first in any case.
- **No extensions, no change.** `vsp.Run()` with no extensions serves the
  same tools and help as the release binary, byte for byte (the tool and help
  goldens).

## Trust and stability

Extensions are trusted native code in the vsp process; the gates catch
mistakes in calls through Env, they are not a sandbox. Review and pin the
extensions compiled into a binary.

Some things cannot be policed by name. `RunJob` of a custom report runs
whatever that report does: the core refuses the reports it knows drive an
import, but it cannot tell what a Z report does, and an Execute action that
creates a report and then runs it can do anything the job user may do. The
same holds for a function module of the extension's own. The gates make the
declared class and operation hold for what goes through Env; whether an
extension's own ABAP does what it says is a matter of review.

`pkg/mcpext` v0 is additive-only for callers: new methods and fields may
come, nothing is removed or changes meaning, and every API change is
recorded in the CHANGELOG. A method added to `Env` would break an `Env`
implemented outside vsp, so an outside implementation (a test double, an
adapter) embeds `mcpext.UnimplementedEnv`, or builds on `mcpexttest.Env`,
which embeds it. A method added later then answers `ErrNotImplemented`
until the implementation overrides it.

## Not supported

Extensions are compiled in, not loaded at run time: Go plugins do not work on
Windows. Outside v0: CLI subcommands, async tasks, raw or dedicated
connections, ZADT_VSP access, and an exported mutation gate.

## The first four extensions on v0

What the extensions proposed with #340 can and cannot do on v0:

| Extension | Can do on v0 | Cannot do on v0 | Why |
|---|---|---|---|
| classic-badi | Read the classic BAdI tables through `RFC_READ_TABLE` and ADT GETs. From one Execute action: write a scratch report in `$TMP` with `WriteSource` (created and activated), run it with `RunJob`, read the job log, `Delete` it. | Run its own XBP sequence (`BAPI_XBP_*`), use raw ADT writes, or run its job or make non-read RFC calls under `--allowed-packages`. | `RunJob` replaces the XBP sequence and keeps the cleanup in core; writes are typed and gated by the core. |
| idoc-types | The same: metadata through `RFC_READ_TABLE`, `DDIF_FIELDINFO_GET` and `RFC_GET_FUNCTION_INTERFACE`; scratch report with `WriteSource`, `RunJob`, `Delete`. | Call IDoc BAPIs from a Read action, run its job under `--allowed-packages`, or hold a long dedicated RFC connection. | The read-FM allowlist; jobs fail closed under `--allowed-packages`; dedicated connections are not in v0. |
| transport-import | Read system info, TPALOG and E070 rows (with `OPTIONS` only without `--block-free-sql`). From a Mutate or Execute action (not under `--allowed-packages`), read the import queue and add requests to it. | Start or schedule any import, run the import dispatcher, run async tasks, add CLI subcommands. | vsp never runs a transport import: the denylist runs first for every class. |
| forms | ADT reads. `Activate` of a form object whose package the core resolves from its ADT URL, inside `--allowed-packages`. | Write form objects: raw ADT writes are gone, `WriteSource` covers source-based objects (PROG, CLAS, INTF, ...), not forms, and the ZADT_VSP form service is not in v0. Activate an object whose package cannot be resolved under `--allowed-packages`. | Raw ADT is read-only; the package gate fails closed; ZADT_VSP and CLI subcommands are not in v0. |
