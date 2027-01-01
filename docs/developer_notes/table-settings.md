# Table technical settings

The table owns the package. Its technical settings have a separate lock and an independent XML document. A PUT replaces the settings, so the edit reads the inactive version under that lock.

```mermaid
flowchart LR
    A[Check update, read, package and transport] --> B[Lock TABL/DTT]
    B --> C[Read inactive settings and ETag]
    C --> D[Merge supplied fields]
    D --> E[PUT with If-Match]
    E --> F[Unlock]
    C -->|error| F
    D -->|error| F
```

| Target | Result |
| --- | --- |
| read TABL_SETTINGS | Current settings as JSON |
| edit TABL_SETTINGS | Inactive settings saved for separate table activation |

The lock, read, write and unlock share one stateful session. A missing ETag stops the write. The optional cloud field `isWritableByAMDP` keeps its explicit false value when present.
