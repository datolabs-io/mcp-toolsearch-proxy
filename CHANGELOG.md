# Changelog

## [0.13.0](https://github.com/datolabs-io/mcp-toolsearch-proxy/compare/v0.12.0...v0.13.0) (2026-12-09)


### Features

* **upstream:** log the start of a plain-text HTTP error body ([#43](https://github.com/datolabs-io/mcp-toolsearch-proxy/issues/43)) ([fa987f0](https://github.com/datolabs-io/mcp-toolsearch-proxy/commit/fa987f099be188c4bbbb33af2e227f67a1554df5))

## [0.12.0](https://github.com/datolabs-io/mcp-toolsearch-proxy/compare/v0.11.1...v0.12.0) (2026-12-09)


### Features

* **server:** hand each server's instructions to the model whole, with its tools ([#41](https://github.com/datolabs-io/mcp-toolsearch-proxy/issues/41)) ([a6c57f8](https://github.com/datolabs-io/mcp-toolsearch-proxy/commit/a6c57f880dab18057ea6bb3c29830b260cba79c2))

## [0.11.1](https://github.com/datolabs-io/mcp-toolsearch-proxy/compare/v0.11.0...v0.11.1) (2026-12-08)


### Bug Fixes

* **server:** mark failed batch calls in structured content and retry a failed call handshake once ([#39](https://github.com/datolabs-io/mcp-toolsearch-proxy/issues/39)) ([ef7b6f1](https://github.com/datolabs-io/mcp-toolsearch-proxy/commit/ef7b6f134a5ae1d44e5ffe28e83c3d58865dbd8a))

## [0.11.0](https://github.com/datolabs-io/mcp-toolsearch-proxy/compare/v0.10.1...v0.11.0) (2026-12-08)


### Features

* **server:** serve several upstreams from one process ([#36](https://github.com/datolabs-io/mcp-toolsearch-proxy/issues/36)) ([7447aab](https://github.com/datolabs-io/mcp-toolsearch-proxy/commit/7447aab9377727b6af1d28188d246c5709e6b3c4))

## [0.10.1](https://github.com/datolabs-io/mcp-toolsearch-proxy/compare/v0.10.0...v0.10.1) (2026-12-02)


### Bug Fixes

* **upstream:** pass the caller's context upstream with go-sdk v1.9.0 ([#30](https://github.com/datolabs-io/mcp-toolsearch-proxy/issues/30)) ([b735f2a](https://github.com/datolabs-io/mcp-toolsearch-proxy/commit/b735f2af2cf9b1747f52ed6cfda9a4ab55433593))

## [0.10.0](https://github.com/datolabs-io/mcp-toolsearch-proxy/compare/v0.9.0...v0.10.0) (2026-11-13)


### ⚠ BREAKING CHANGES

* **server:** call_write_tool no longer calls tools that may delete or overwrite, or that lack destructiveHint: false; call them with call_destructive_tool. A client that allowed call_write_tool without asking now lets only additive writes through. Sessions started before the upgrade must reconnect to see call_destructive_tool.

### Features

* **server:** route calls by all four tool annotations ([#17](https://github.com/datolabs-io/mcp-toolsearch-proxy/issues/17)) ([57ffa1c](https://github.com/datolabs-io/mcp-toolsearch-proxy/commit/57ffa1cd5d10b7578afbebfdcdfa3e8a69731069))

## [0.9.0](https://github.com/datolabs-io/mcp-toolsearch-proxy/compare/v0.8.1...v0.9.0) (2026-11-03)


### Features

* **server:** serve over stdio ([#12](https://github.com/datolabs-io/mcp-toolsearch-proxy/issues/12)) ([fcef5fc](https://github.com/datolabs-io/mcp-toolsearch-proxy/commit/fcef5fc19e7c04d6ec98f4894f8e9cb854f3e519))

## [0.8.1](https://github.com/datolabs-io/mcp-toolsearch-proxy/compare/v0.8.0...v0.8.1) (2026-10-31)


### Bug Fixes

* **catalog:** stop flaky refresh and long-call tests ([#8](https://github.com/datolabs-io/mcp-toolsearch-proxy/issues/8)) ([7e4a072](https://github.com/datolabs-io/mcp-toolsearch-proxy/commit/7e4a07280b16c773bd47f68375501d37069ef059))

## [0.8.0](https://github.com/datolabs-io/mcp-toolsearch-proxy/releases/tag/v0.8.0) (2026-10-30)


### Features

* initial public release ([6d82c16](https://github.com/datolabs-io/mcp-toolsearch-proxy/commit/6d82c1674c7f6d2e6682d8e96bccbacbde2ce36e))

## Changelog
