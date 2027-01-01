# CDS annotation lookup

The ADT endpoint returns one large XML document. Filtering happens locally on the top-level name following DEFINE ANNOTATION.

```mermaid
flowchart LR
    A[Check read access] --> B[GET annotation definitions]
    B --> C[Extract definitions text]
    C --> D[Match declaration names]
    D --> E[Bound result and report truncation]
```

| Input | Behavior |
| --- | --- |
| Omitted name | First declarations in source order |
| `@ObjectModel` | Case-insensitive substring search for ObjectModel |
| No matches | Empty definitions array |

A result holds at most 20 declarations and 16,000 Unicode characters. The final declaration can be partial when the character limit is reached.
