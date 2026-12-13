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
    ADT(ctx context.Context, req Request) (*Response, error)
    RFC(ctx context.Context, fm string, params map[string]any) (map[string]any, error)
    RunJob(ctx context.Context, job JobRequest) (*JobResult, error)
    System() SystemInfo
    Setting(key string) (json.RawMessage, bool)
    Logf(format string, args ...any)
}
```

- `ADT` sends one request on the server's own ADT session. `Request` has a
  method (GET, HEAD, POST, PUT, DELETE), a local `/sap/bc/adt/` path (no
  `..`, no host), a query (no `sap-*` parameter: client, user and language
  are the server's), a body, only the `Accept` and `Content-Type` headers,
  `Stateful`, and for the package check `ObjectURL` (an existing object) or
  `Package` (a create only). `LockHandle` marks a write inside the
  extension's own stateful lock chain.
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
`pkg/mcpext/mcpexttest` a fake Env that records every call. Set its
`Action` to apply the core's class rules (below) in a handler test.
`mcpexttest.Check(t, exts...)` puts extensions through registration, the
`--read-only` routing, help, and one run of each Read handler on a gated fake
Env.

## The gates

The core runs every check; an extension cannot skip one. Before the handler,
`--read-only` refuses a `Mutate` or `Execute` action and the declared `Op`
goes through `--allowed-ops`/`--disallowed-ops`. Then each Env call is
checked again, against the declared `Class` and `Op` of the action that is
running. The checks happen before anything is sent.

| Call | Read action | Mutate or Execute action |
|------|-------------|--------------------------|
| `ADT` | GET and HEAD, plus a core list of read POSTs (data preview, check runs, where-used, node structure, navigation, pretty printer, type hierarchy, code completion). Anything else is refused. Data preview also needs `OpFreeSQL`, so `--block-free-sql` refuses it. | GET and HEAD as for a read. A write runs the core mutation gate: the declared `Op` against the safety configuration, then, with `--allowed-packages`, the package check. The core resolves the package from `ObjectURL`, or checks `Package` on a create. A package it cannot verify is refused. In a stateful request the lookup runs in the same session, so it cannot break a lock (#91). |
| `RFC` | Only `RFC_PING`, `RFC_SYSTEM_INFO`, `RFC_GET_FUNCTION_INTERFACE`, `DDIF_FIELDINFO_GET` and `RFC_READ_TABLE`. | Any function module, after the declared `Op` is checked on every call, so `--disallowed-ops` works per operation. |
| `RunJob` | Refused. | Execute only, and checked as `OpWorkflow`: refused under `--read-only` and with `--disallowed-ops W`. |

For every class, `RFC_READ_TABLE` with non-empty `OPTIONS` is a free query
and checks `OpFreeSQL`.

The declared `Op` is validated when vsp starts. A Read action declares a read
operation (`OpRead`, `OpSearch`, `OpQuery`, `OpFreeSQL`, `OpIntelligence`).
A Mutate or Execute action declares one that `--read-only` blocks
(`OpCreate`, `OpUpdate`, `OpDelete`, `OpActivate`, `OpWorkflow`), or
`OpTransport`, which also needs `--enable-transports`.

### vsp never runs a transport import

`CTS_API_IMPORT_CHANGE_REQUEST`, `TMS_MGR_IMPORT_TR_REQUEST`, `TMS_TP_IMPORT`
and every `CTS_*` or `TMS_*` function module whose name contains `_IMPORT`
are refused for every class, before any other check, whatever the flags
say. The same denylist guards the built-in `SAP(action="rfc", op=call)`,
`vsp rfc call` and `CallRFC`. Adding a request to the import queue is
allowed; the import stays a human step in STMS. An extension that imports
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
- **No extensions, no change.** `vsp.Run()` with no extensions serves the
  same tools and help as the release binary, byte for byte (the tool and help
  goldens).

## Trust and stability

Extensions are trusted native code in the vsp process; the gates catch
mistakes in calls through Env, they are not a sandbox. Review and pin the
extensions compiled into a binary.

`pkg/mcpext` v0 is additive-only: new methods and fields may come, nothing
is removed or changes meaning, and every API change is recorded in the
CHANGELOG.

## Not supported

Extensions are compiled in, not loaded at run time: Go plugins do not work on
Windows. Outside v0: CLI subcommands, async tasks, raw or dedicated
connections, ZADT_VSP access, and an exported mutation gate. In particular, a transport-import extension cannot be served
by v0.
