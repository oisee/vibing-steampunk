# Listing debugger memory snapshots

`SAP(action="analyze", params={"type":"list_memory_snapshots"})` returns visible snapshot headers. Both user filters are optional.

```mermaid
sequenceDiagram
    participant MCP
    participant Client
    participant ADT
    MCP->>Client: ListMemorySnapshots
    Client->>Client: Check OpRead
    Client->>ADT: GET /sap/bc/adt/runtime/memory/snapshots
    ADT-->>Client: snapshotsList XML
    Client-->>MCP: Rows or job error
```

| Input | ADT filter |
|---|---|
| user | user, uppercased |
| original_user | originalUser, uppercased |

Use the [snapshot list media type](https://github.com/fr0ster/mcp-abap-adt-clients/blob/cbf57f6d44a3b0cb0a9d9baec793b406641d2c13/packages/adt-clients/src/runtime/memory/snapshots.ts). The [response](https://github.com/fr0ster/mcp-abap-adt-clients/blob/cbf57f6d44a3b0cb0a9d9baec793b406641d2c13/packages/adt-clients/corpus/adt/debugger/memory-snapshot-list--01-list-of-the-user.body.xml) carries errors at two levels. Job errors fail the request. Snapshot errors stay on their individual rows. Missing S_MEM_SNAP authorization can produce an empty list.
