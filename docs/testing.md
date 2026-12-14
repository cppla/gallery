# Testing

All deployment tests use generated files in new temporary directories or dedicated disposable Docker volumes. The smoke runner does not accept a production URL or an existing data directory. It starts and stops its own service/container, and checks that an outside-root sentinel is unchanged.

## Complete local gate

After installing the Go toolchain, Docker, Node.js and the browser dependencies described below, run `make verify`. It runs vet, race tests and the Go vulnerability scan, builds the native program and Docker image, then executes the HTTP, security, lifecycle, cross-feature consistency, shutdown, Compose, environment and single-mount suites. Browser suites run sequentially, including upload scheduling, large-directory browsing, resumable recovery and text editing. This is the local gate; remote Linux execution and hosted CI status are recorded separately.

`python3 scripts/test-consistency.py --mode docker --image gallery:local --report test-results/consistency.json` checks complete file lifecycles for generated names containing Unicode, spaces, quotes, percent signs, embedded dots and the `preview-` prefix. It compares both directory APIs, original/downloaded/extracted bytes, copy/move and recycle/restore, custom covers, returned links colliding with application routes, text encoding preservation and rejected writes. Use `--mode binary --binary bin/gallery` on the remote Linux build. The corresponding Go tests cover resumable filenames and lower-level failure paths; browser tests verify the actual textarea conversions.

## Native Go

```sh
go vet ./...
GOTOOLCHAIN=go1.27.5 go install golang.org/x/vuln/cmd/govulncheck@v1.9.0
"$(go env GOPATH)/bin/govulncheck" ./...
go test -race -count=1 ./...
go build -trimpath -o bin/gallery ./cmd/gallery
python3 scripts/test-deployment.py --mode binary --binary ./bin/gallery --require-media --report test-results/native.json
```

Install `ffmpeg`, ImageMagick, Poppler (`pdftoppm`) and `exiftool` before `--require-media`. Omitting that flag permits the PDF-tool-unavailable response on a minimal host; it is not a complete media test.

## Local Docker

Pushes and pull requests run Go and browser checks, including Go cross-compilation for Linux amd64, arm64 and ARMv7 (`GOARCH=arm GOARM=7`). To build Docker images for all three architectures on GitHub, manually run the **Release image** workflow. To test an ARMv7 image locally after building and loading it, run `DOCKER_DEFAULT_PLATFORM=linux/arm/v7 python3 scripts/test-deployment.py --mode docker --image gallery:armv7 --report test-results/docker-armv7.json`.

```sh
docker build -t gallery:local .
python3 scripts/test-deployment.py --mode docker --image gallery:local --report test-results/docker.json
python3 scripts/test-compose.py
python3 scripts/test-env-docker.py --report test-results/env-docker.json
python3 scripts/test-single-mount-docker.py --report test-results/single-mount-docker.json
```

The runner publishes a random loopback-only port, mounts generated data/state/configuration, runs the container without capabilities and with a read-only root filesystem, then removes only its own test container. The image's ffmpeg generates a sample video; media previews are required to pass. The Compose smoke test additionally creates its own project and volumes, verifies the checked-in secret/config mounts and runtime security options, and removes only that generated project's volumes.

The environment-only test passes every service option through `-e` and mounts no configuration or password file. It creates an existing-data fixture owned by UID/GID 33 with directory mode 0755 and file mode 0644, plus a new state volume. It verifies that root bootstrap initializes only the state mount directory, then the Go process runs as 33:33 with no supplementary groups, all capability sets empty and `NoNewPrivs=1`. A negative test binds the same test volume at both `/data` and `/state` and verifies rejection before ownership changes. It also checks environment permissions and upload limits, persistence across restart, environment option precedence, and unchanged existing data ownership.

For the single-administrator deployment, `test-single-mount-docker.py` uses a disposable data bind mount, no state mount, UID/GID 33 and container-local `/tmp/gallery-state`. It checks that the image declares no automatic volumes and the running container has only the data mount. It verifies environment-based authentication, file writes, disabled account management, persistent media caches under `/data/.cache/gallery/`, the configured 256 MiB image budget and 1024 MiB file / 1024 MiB request limits. It fully removes and recreates the test container, confirms fresh container-local state, and checks reuse of the persisted thumbnail and metadata files. Cache paths must remain hidden and inaccessible through file APIs; Go tests also check ZIP exclusion and rejected cache mutations. A URL-encoded form at 16 MiB succeeds and one extra byte returns 413. A 17 MiB multipart file still uploads successfully with both standard and mixed-case media types, with stored size and SHA-256 verified. This does not claim to transfer a full 1 GiB file.

## Remote Linux: compile source on the server

Transfer a clean source snapshot without `.git`, local data/state, secrets or investigation files. Then execute on the remote host:

```sh
cd /path/to/gallery-source
GOMAXPROCS=2 go mod download
GOMAXPROCS=2 go test -p 1 ./...
GOMAXPROCS=2 go build -p 1 -trimpath -o bin/gallery ./cmd/gallery
python3 scripts/test-deployment.py --mode binary --binary ./bin/gallery --require-media --report test-results/linux.json
```

On a small host, `-p 1` limits compiler/test parallelism. Successful cross-compilation on a Mac is not evidence that the application ran on remote Linux; retain the remote build/test output and deployment report separately.

## Browser UI

Install Node.js, Google Chrome, FFmpeg and Poppler (`pdftoppm`), then run:

```sh
npm install --prefix .cache/ui-test --no-audit --no-fund playwright@1.58.2
go build -trimpath -o bin/gallery ./cmd/gallery
node scripts/test-ui.cjs
```

The browser test uses the installed Chrome channel and generated fixtures, starts its own service, and checks real UI flows, including the public logo and favicon on the login page. It writes `test-results/ui.json`, `login-brand.png`, `desktop.png` and `mobile.png`. It does not navigate to an existing deployment or inspect user files. `PLAYWRIGHT_MODULE` can point to an existing Playwright installation.

`python3 scripts/test-thumbnail-csp.py --mode docker --image gallery:local --report test-results/thumbnail-csp.json` starts an isolated service and local proxy to verify generated PNG/PDF/video/folder thumbnails under normal loading and restrictive image CSP. It checks same-origin thumbnail fallback, cache reuse, retry/error/body limits and cancellation without changing a production policy. `--mode binary --binary bin/gallery` uses local media tools. The exchange-directory mode supports the same browser checks against a remote test build through a loopback SSH tunnel; its report distinguishes remote checks from cache-file comparisons unavailable on the browser host.

Security regressions in `auth_security_test.go`, `operations_security_test.go` and `media_security_test.go` exercise anonymous-session floods, authentication budgets and credential revocation, filtered subtree relocation, stalled/cancelled uploads, upload concurrency and cleanup, and pre-decode image memory accounting. An oversized upload may be rejected while its body is still being sent; the HTTP test client must read and verify the server's error response rather than treat a send-side disconnect as a passing result.

The second security regression set adds `auth_identity_test.go`, `operations_filter_test.go`, `operations_response_test.go` and `media_queue_test.go`. It checks Unicode account collisions, exact-account password cache warming, all future write targets (including physical targets through relative symlinks), whole-request traversal limits, real TCP slow-reader isolation, bounded media admission, cancellation, source replacement and concurrent thumbnail reuse. The low-file-descriptor test runs in an isolated subprocess and does not lower the test runner's descriptor limit.

`path_resolution_test.go` checks component-by-component link resolution against filesystem identity, protected and excluded paths, future destinations, invalid parent traversal, loops and non-directory components. It also verifies that copying or moving a relative link preserves its target when the destination directory itself is reached through nested links. These tests use small generated directories and run against the fixed implementation without a new deployment option.

`upload_fields_test.go` checks multipart metadata ordering, exact and excess field/name/byte budgets, repeated and empty values, and cleanup without modifying existing files. `TestNativeDocumentPublishesEffectiveUploadConcurrency` checks that the browser receives the server's effective upload capacity, including configuration fallback.

`form_limit_test.go` also checks normalized MIME classification: mixed-case multipart keeps its upload budget, mixed-case JSON is parsed, and a MIME parameter mentioning JSON does not turn an ordinary form into JSON. `auth_logout_test.go` covers protected POST logout and rejected requests retaining the existing session, plus login media-type compatibility. The HTTP suite verifies that GET logout and POST without a CSRF token are rejected before a valid POST revokes the session.

Run `node scripts/test-upload-queue.cjs bin/gallery` for the upload queue browser regression. It starts isolated local services and uploads small generated files, controlling response release to verify concurrency, immediate slot refill, ordering for the same destination, pause/resume, cancellation, retry and additional queued files. `PLAYWRIGHT_CHANNEL=bundled` selects Playwright's installed Chromium; the default uses local Chrome. CI runs this suite in its own `upload-ui` job. Controlled completion rounds establish scheduling behavior, not a universal network speed multiplier.

Run `node scripts/test-browse-performance.cjs bin/gallery` for incremental directory loading, six virtualized layouts, desktop/mobile card geometry, full-directory sorting/search/selection, on-demand image metadata, navigation cancellation and thumbnail scheduling. The largest generated directory contains 1505 entries; another contains 201 small portrait/landscape PNGs to check layout changes after thumbnails load. The test controls response release to verify the first batch before completion, no selection of a misleading partial result, four concurrent thumbnails, bounded retries and cancellation. These controlled waits are scheduling checks, not network benchmarks. Reports and screenshots are saved under `test-results/browse-performance*` and uploaded by the CI browser job.

For a local before/after comparison, build the baseline from a separate checkout and run `node scripts/test-browse-performance.cjs bin/gallery --baseline /absolute/path/to/baseline-binary`. Both programs receive the same fixture in sequential browser sessions. The report records DOM card counts, eager metadata requests, initial HTML bytes and individual timing samples. HTML bytes exclude subsequent API responses and media traffic; one timing sample does not establish a general speedup. Run the browser suites sequentially.

`browse_stream_test.go` covers stream batch boundaries, legacy listing compatibility, filtered previews and scoped users, lazy metadata, initial/midstream failures, cancellation, and refreshed write deadlines. The deployment suite exercises both the original complete JSON listing and the new NDJSON stream and metadata endpoints.

Run `python3 scripts/test-security-regressions.py --mode docker --image gallery:local` for isolated cache permission, filesystem alias and ZIP admission checks. Docker fixtures live in Linux tmpfs and the service runs as UID 33; `--mode binary --binary ./bin/gallery` uses a generated temporary directory and drops to UID 33 if launched as root. The suite revokes and restores fixture permissions, checks cached/conditional/HEAD/Range replies and metadata, tests filtered case aliases, then holds four generated 8 MiB ZIP downloads and verifies the fifth receives 503 and disconnected requests reclaim their temporary files. Add `--wait-idle` to wait for the actual 60-second ZIP write idle limit; it is not a disk exhaustion test. Reports include the filesystem's observed case behavior, source fingerprint and binary/image identity. Case-insensitive alias coverage must be exercised on a case-insensitive filesystem as well as the Linux control.

The Docker regression also requires the project's Go toolchain on the test host: it builds the small `scripts/testdata/hold-downloads/main.go` fixture and runs it on the container's loopback network. This avoids Docker Desktop port-forwarding buffers consuming the download before a paused host client can exert backpressure. The helper reads temporary credentials from stdin, leaves four response bodies unread with small TCP receive buffers, and closes sockets when its parent exits. Its executable uses only the generated test container's executable `/tmp` tmpfs; production deployment settings are unchanged.

The same runtime suite also checks per-account session admission and replacement cache invalidation. It fills one read-only account's 32 session slots through real login requests, checks another account can still log in and logout releases capacity, and replaces generated equal-size PNGs through upload plus ZIP extraction with identical member timestamps. Source bytes, thumbnail bytes, metadata dimensions and conditional ETag responses must follow the replacement. No user files or production accounts are involved.

## Covered behaviours

`audit_test.go` checks real upload collision destinations, failed uploads, partial batch results, attempted/authenticated identities, credential/content privacy, bounded fields and incomplete stream/write/flush outcomes. `request_body_test.go` uses real TCP connections with short test deadlines to check ordinary JSON/form idle and total deadlines, trailing bodies, early refusals, byte budgets and keep-alive after complete requests/uploads. `username_validation_test.go` covers 100/101 UTF-8 byte boundaries, all configuration sources and rejected settings preserving valid credentials and sessions. These tests do not attempt resource exhaustion.

The HTTP suite checks directory data, directory tree, file streaming and byte ranges, Unicode paths, text reading/editing, file and folder creation, multipart/folder upload, upload collision handling, rename, duplicate, copy, move, ZIP create/extract/download, recursive downloadable enumeration, deletion, image/PDF/video and folder previews, JSON settings and scoped-user management, cookie login/logout and CSRF, diagnostics, unauthenticated access, cross-origin writes, forbidden paths, symbolic-link escape, ZIP slip, size limits and inert script uploads.

The Go test suite covers lower-level operations and failure paths. Browser verification additionally checks the actual independent frontend, including client-side code not executed by the Python suite. No test result should be inferred from the existence of a script or CI workflow: record the command, platform, revision/source hash and actual result.

## Acknowledgment and archive regressions

`node scripts/test-lifecycle.cjs bin/gallery` covers browser acknowledgment failures in addition to the existing resumable-upload lifecycle. `python3 scripts/test-resume-ack-runtime.py --mode docker --image gallery:local --report test-results/resume-ack-runtime.json` runs the core lost-request/lost-response recovery against an isolated Docker service with a single data bind mount. It uses local Chrome by default; `PLAYWRIGHT_CHANNEL=bundled` selects installed Playwright Chromium.

For a remote native build, start the same Python runner with `--mode binary --binary bin/gallery --exchange-dir /absolute/new/private-directory`. It creates a fresh service and a mode-0600 `client.json` containing temporary fixture credentials. Connect an SSH loopback tunnel to the port in that file, replace only `base` with the local tunnel URL, and pass the JSON on stdin to `node scripts/test-resume-ack-runtime.cjs report.json`. A random sentinel verifies the generated fixture before uploads begin. Create `stop` in the exchange directory when finished; the service, generated data, and exchange directory are removed. The prepared fixture also expires after 15 minutes. Never use real accounts or production directories for this workflow.

`test-lifecycle.py` checks reversed parent/child ZIP selections and exact contents, configured folder covers, fallback candidates and empty-folder placeholders over HTTP in both Docker and native modes. `zip_selection_paths_test.go` adds nested/sibling/root/duplicate selections and aggregate budgets. `folder_preview_test.go` checks bounded candidate enumeration, early stopping, filters, cancellation and decoder errors; its benchmark isolates candidate scanning and does not measure an entire production request.

## Results

`python3 scripts/test-shutdown.py --mode docker --image gallery:local --report test-results/shutdown.json` verifies that SIGTERM leaves active downloads and multipart uploads alive long enough to finish, checks exact content hashes and clean exit, and removes the isolated container. Use `--mode binary --binary bin/gallery` for native Linux. The client continues transferring while shutdown waits; it does not wait for exit before draining the connection. Short-deadline Go tests separately exercise forced closure and listener failures.

`python3 scripts/test-resume-ack-runtime.py --suite editor --mode docker --image gallery:local --report test-results/editor-save.json` reuses the isolated browser fixture for text-save timing regressions. The browser sends real save requests and controls their delivery to cover later edits, switching files, queued saves and failures. For a remote fixture prepared with `--exchange-dir`, pass the tunneled client JSON to `node scripts/test-editor-save.cjs --stdin --report report.json`; the random fixture sentinel is checked before mutations.

The lifecycle HTTP suite also verifies safe filename round-trips through ordinary/resumable upload, ZIP creation and extraction. Dedicated Go tests retain traversal, protected-target, type and filter rejection coverage. These checks do not relax path authorization or change upload byte limits.

Validation evidence for this rewrite is recorded in `docs/validation.md` after execution. The GitHub workflow is configured by this repository; its hosted status is separate from local and remote test results.
