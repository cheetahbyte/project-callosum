# Model discovery (#19, spec 0045)

Shared contract: runtime.ModelCatalog{Version int, Upstreams []string, Models []CatalogModel, Failures []CatalogFailure, Error string} per spec, rt.ModelCatalog(ctx) ModelCatalog. CLI models --json returns it, including global errors. Host bridge models returns type models with catalog field containing same object.

- Lead: inference, runtime, local CLI, specs and root README. Direct runtime and loopback tests first; integrated Go and desktop checks last.
- Host: internal/hosted and cmd/callosum bridge only. Exercise local host operation and bridge against host configuration. Depends on runtime contract.
- Desktop: apps/desktop only. Test Swift catalog decoding, filtering, effort and routing; implement picker and docs. Depends on JSON contracts above.
