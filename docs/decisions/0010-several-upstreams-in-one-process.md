# 10. Several upstreams in one process, each at its own path

Date: 2026-12-08 · Status: accepted

## Context

One proxy served one upstream at `-path`. A deployment with two catalogs, such as one gateway route per team, needed a
second proxy process, and each process loads its own copy of the embedding model (about 250 MB at rest). The tools a
caller may see are already split by the upstream and its authorization (ADR 4), so what differs between the processes
is only the upstream URL and, behind a gateway reached at an internal address, the Host header it expects.

## Decision

`-upstreams` (`TOOLSEARCH_UPSTREAMS`) takes comma-separated `name=URL` pairs. Each named upstream is served at
`-path/name` by the same process, with its own upstream client and its own catalog store, so a caller's catalog of one
upstream is never served for another, even for the same token. The model is loaded once and shared. Names are
lower-case letters, digits, `-` and `_`, since they become a path segment and a metric label value.

`-upstream` keeps its meaning: when it is set, its upstream is served at `-path` exactly as before, named `default` in
metrics, and the named ones are served beside it. When it is not set, a request at `-path` is answered 404 with a note
that names no upstream, rather than one being picked. A configuration with `-upstream` alone is the one-upstream proxy
it was.

`-upstream-hosts` (`TOOLSEARCH_UPSTREAM_HOSTS`) takes `name=host` pairs that set the Host header of a named upstream's
requests, since upstreams behind different public names each expect their own; `-upstream-host` is the default. Every
other setting applies to each upstream alike. The requests served at once (`-max-in-flight`, `-max-in-flight-bytes`)
are one limit across upstreams, since they bound the one process's memory; `-max-catalogs` bounds each upstream's
store on its own. Metrics of the work done for an upstream carry an `upstream` label.

Over stdio there is one session and no path, so `-transport stdio` refuses `-upstreams`.

## Consequences

One process and one model serve several catalogs; memory grows by their catalogs, not by another model. Every metric
recorded per upstream gained the `upstream` label, also with one upstream (`upstream="default"`): queries that select
or group by the old labels keep working, and alerts that should judge upstreams apart group by it.

Settings that differ by upstream beyond the URL and Host, such as the instructions cap or the protocol version, need a
richer format than flags and environment variables give. That is left for a configuration file, when one is needed;
these flags stay as they are.
