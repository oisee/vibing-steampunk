# Listing ABAP cross traces

`SAP(action="analyze", params={"type":"list_cross_traces","user":"TESTUSER"})` lists captured requests. The optional user filter becomes the uppercase `traceUser` query parameter.

```mermaid
sequenceDiagram
    participant MCP
    participant Client
    participant ADT
    MCP->>Client: ListCrossTraces
    Client->>Client: Check OpRead
    Client->>ADT: GET /sap/bc/adt/crosstrace/traces
    ADT-->>Client: traces XML
    Client-->>MCP: JSON-ready rows
```

| XML element | Meaning |
|---|---|
| traceId | Captured request ID |
| requestType | Request category |
| requestName | Service or request name |
| numberOfRecords | Number of records for the request |

The [list reader](https://github.com/fr0ster/mcp-abap-adt-clients/blob/cbf57f6d44a3b0cb0a9d9baec793b406641d2c13/packages/adt-clients/src/runtime/traces/crossTrace.ts) documents the empty root. The populated test uses synthetic values with the [published parser's entry fields](https://glama.ai/mcp/servers/ethanhan2014/sap-adt-mcp/tools/list_cross_traces). An empty root returns `[]`.
