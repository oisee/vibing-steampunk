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

The handler gets an action-bound `mcpext.Env`. `ADT(ctx, Request)` sends one
ADT request; `RFC(ctx, fm, params)` invokes one function module;
`RunJob(ctx, JobRequest)` uses the core XBP job runner, including its cleanup.
`System()` gives SID, client and user when known, without credentials.
`Setting(key)` returns a read-only JSON value from
`systems.<system>.extensions.<extension>.<key>` in `.vsp.json`.
`Logf` writes under `--verbose`. An extension may implement `Versioned` to
show its version in info and `--version`. `APIVersion` is informational; there
is no runtime handshake. `mcpext` also provides parameter/result helpers and
`mcpexttest.Env` records calls for handler tests; `mcpexttest.Check(t, exts...)`
checks registration and read-only routing.

`Request` carries a method, local ADT path, query, body, `Stateful` flag,
and only `Accept` and `Content-Type` headers. For a create, provide `Package`;
for an existing object, provide `ObjectURL` so the core resolves its package.
A stateful write and its package lookup use the same session, preserving lock
windows. There is no host, system number or destination override.

## What the core guarantees

- **Built-ins come first.** Extension actions are tried after every built-in
  router. An extension that declares a type or action a built-in router
  matches, or the same name or action as another extension, stops `vsp.Run`
  with an error naming both parties. Nothing depends on argument order.
- **The core runs the checks.** Before a handler runs, `--read-only` refuses a
  `Mutate` or `Execute` action. Each Env call is gated against the action's
  declared class and operation. Read ADT calls permit GET/HEAD and a small
  list of read-only POSTs, such as data preview and syntax check. Other
  methods are refused. Mutating ADT calls use the core mutation and package
  gates; under `--allowed-packages`, an unknown package is refused.
- **RFC reads are allowlisted.** Read actions can call `RFC_PING`,
  `RFC_SYSTEM_INFO`, `RFC_GET_FUNCTION_INTERFACE`, `DDIF_FIELDINFO_GET`, and
  `RFC_READ_TABLE`. Non-empty `OPTIONS` on `RFC_READ_TABLE` checks
  `OpFreeSQL`, so `--block-free-sql` refuses it. Mutate/Execute RFC calls
  check the action's declared operation on every call.
- **Jobs are Execute only.** `RunJob` checks `OpWorkflow` before dialing and
  is refused under `--read-only`.
- **Transport import is forbidden.** vsp never runs
  `CTS_API_IMPORT_CHANGE_REQUEST`, `TMS_MGR_IMPORT_TR_REQUEST`,
  `TMS_TP_IMPORT`, or any TMS_/CTS_ function containing `_IMPORT`, regardless
  of the declared class or operation.
- **The read-only invariant covers extensions.** `TestReadOnlyInvariant`
  registers a fake extension and walks its actions by their declared class,
  as it walks the built-in ones.
- **Help.** `SAP(action="help")` lists the extensions;
  `SAP(action="help", target="<name>")` shows an extension's help and actions.

## Trust and stability

Extensions are trusted native code in the vsp process; the gates catch
mistakes in calls through Env, they are not a sandbox. Review and pin the
extensions compiled into a binary. `pkg/mcpext` is additive-only in v0;
every API change is recorded in the CHANGELOG.

## Not supported

Extensions are compiled in, not loaded at run time: Go plugins do not work on
Windows. CLI subcommands, async tasks, raw connections and ZADT_VSP access
are outside v0. In particular, a transport-import extension cannot be served
by v0.
