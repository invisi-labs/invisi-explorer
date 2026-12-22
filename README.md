# Invisi Explorer

Independent public explorer for Invisi Protocol. The Go backend owns the browser API and its rebuildable public query index; the React/TypeScript frontend is served by this service. Protocol RPC supplies chain facts, Provenance supplies source-recognition decisions and evidence, and Broadcaster supplies optional public service information.

Explorer neither shares a database with these services nor receives their signing keys, proof witnesses, private tracking IDs or submission journals. Provenance remains responsible for independent chain authentication, screening, proofs and signed recognition checkpoints.

```text
Browser → Explorer frontend / browser API
                    ├── Protocol RPC (chain facts)
                    ├── Provenance JSON-RPC (recognition and evidence)
                    └── Broadcaster JSON-RPC (optional public service information)
```

## Development

Requirements: the Go version in `go.mod` and Node 24. The service uses the same Go / `net/http` / `urfave/cli/v3` conventions as the sibling services; the UI uses React 19, TypeScript and Vite.

```sh
go build -trimpath -o bin/invisi-explorer ./cmd/invisi-explorer
bin/invisi-explorer --help
cd web
npm ci
npm run dev
```

Vite serves the UI at `http://127.0.0.1:5173` and proxies `/api` to the standalone backend at `http://127.0.0.1:18670`. `VITE_API_PROXY_TARGET` can select another **Explorer backend**. It is not a Protocol RPC or Provenance endpoint. Public upstreams are configured on the backend, keeping the browser API same-origin.

See [cammand.md](cammand.md) for initialization, upstream scope configuration and production operation, [api.md](api.md) for the public API, and [web/README.md](web/README.md) for frontend behavior and tests.

## Verification

Set `TEST_DATABASE_URL` to a disposable PostgreSQL 16 database to run the
PostgreSQL tests alongside SQLite. Tests create and drop their own schemas.

```sh
go vet ./...
go test -race -timeout 10m ./...
go build -trimpath -o bin/invisi-explorer ./cmd/invisi-explorer
cd web
npm ci
npm test
npm run build
```

## Service separation

The browser sources were moved from `invisi-provenance/web`. Explorer now owns `/api/v1/*` and static hosting. Provenance continues to serve `/v1` discovery and `/v1/chains/{chainId}` JSON-RPC; its old browser routes are removed.

Deploy Explorer and point the explorer hostname/reverse proxy to its listener. Configure its upstream scopes against the existing RPC and Provenance services. Retain Provenance's database, issuer identity, cursor/signing keys and published history in their existing service directory. Do not copy them into Explorer or reinitialize the issuer during migration. Explorer uses its own database and can rebuild public query data from its upstreams.

Chain execution, provenance recognition and broadcast acceptance remain independent. A Provenance outage must not turn an available transaction into a failed execution or an unrecognized verdict. Broadcaster availability is optional. Public Note/Credit state and amounts retain their separate domains, and Explorer does not infer decrypted owners, private balances or commitment-to-nullifier associations.

## Container

`docker build -t invisi-explorer:local .` builds both UI and service. The runtime is unprivileged, includes CA certificates, and listens on port 18670 when run with its default command. Mount a writable, separately initialized Explorer data directory at `/var/lib/invisi-explorer`; configure static files at `/opt/invisi/explorer`. Initialization and upstream configuration remain explicit, as in the other Invisi services.


For example, after building the image:

```sh
docker volume create invisi-explorer-data
docker run --rm -v invisi-explorer-data:/var/lib/invisi-explorer invisi-explorer:local init
docker run --rm -v invisi-explorer-data:/var/lib/invisi-explorer invisi-explorer:local settings set --web-dir /opt/invisi/explorer
# Add explicit chain/token configuration with the CLI before running.
docker run --rm -p 18670:18670 -v invisi-explorer-data:/var/lib/invisi-explorer invisi-explorer:local
```

## Releases

The [v1.3.5 GitHub Release](https://github.com/invisi-labs/invisi-explorer/releases/tag/v1.3.5) contains `invisi-explorer_v1.3.5_{linux,darwin}_{amd64,arm64}.tar.gz` and `SHA256SUMS-v1.3.5.txt`. Each archive includes the executable, built frontend under `web/dist`, license and documentation. Verify the downloaded archives with `sha256sum -c SHA256SUMS-v1.3.5.txt` (macOS: `shasum -a 256 -c SHA256SUMS-v1.3.5.txt`).

Run from the extracted archive directory so the default `web/dist` resolves correctly:

```sh
tar -xzf invisi-explorer_v1.3.5_linux_amd64.tar.gz
cd invisi-explorer_v1.3.5_linux_amd64
./invisi-explorer --version
./invisi-explorer --dir ./data init
# Configure explicit chain/token scopes as described in cammand.md.
./invisi-explorer --dir ./data run
```

When running from another directory, persist an absolute frontend path with `./invisi-explorer --dir /path/to/data settings set --web-dir /path/to/extracted/web/dist`.

The release image is `ghcr.io/invisi-labs/invisi-explorer:1.3.5` for Linux amd64 and arm64. Use it in the container examples above in place of `invisi-explorer:local`; keep the explicit static directory setting `/opt/invisi/explorer`. Image digests and source revisions are recorded in the release notes.

Maintainers can reproduce the four archives with `./scripts/build-release.sh v1.3.5 dist` (Go, Node 24 and Python 3.12+), then run `python3 scripts/smoke-archives.py v1.3.5 dist`. The build installs frontend dependencies and rebuilds assets rather than consuming existing `web/dist`. Stable `vX.Y.Z` tags trigger the publish workflow: test the tagged Go/frontend source, build and smoke-test archives, publish the multiarchitecture GHCR image, smoke-test its HTTP assets and license, and attach archives/checksums plus the exact changelog section to GitHub Releases. Manual dispatch accepts an existing stable tag; an optional full revision publishes only a separately named deployment image. Clean-source CI builds both image architectures and archives without sibling checkouts or ignored host assets.

The transaction relay directory separates three public sources: Protocol RPC registration, Explorer connectivity observations, and Broadcaster-declared capabilities. Registered public HTTPS endpoints are checked by a bounded background worker, independently of chain indexing. Page reads use a persistent local cache and never contact a relay. Endpoint, chain, Core deployment and fee-recipient bindings are checked; discovered endpoint access rejects private addresses and redirects. Registration enablement is separate from reachability and paused submissions. Token discovery uses the complete paginated `broadcaster_getTokens` catalog when available; older services remain explicitly unknown. Cached or stale dependency observations are identified with timestamps. Retained-journal operating statistics are private to the authenticated Broadcaster operator console; Explorer does not request or publish them. The directory does not collect quotes, submit transactions, fetch arbitrary metadata URLs, or infer historical totals.

### Provenance polling budget

Background root synchronization and pending recognition hydration share a read budget by upstream origin (including all chain paths). The client allows at most 100 requests in any minute under the default provider limit of 120, reserving capacity for status/root refreshes. Pending rows remain queued when capacity is exhausted and resume on later polls. HTTP 429 / `RATE_LIMITED` responses pause that origin according to the bounded `Retry-After` value; diagnostics retain only numeric classifications and public reasons. Public requests do not spend this polling budget or trigger upstream recognition requests.
