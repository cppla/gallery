.PHONY: build test race vet vuln check docker docker-test magnet-transport-test browser-test verify clean
build:
	CGO_ENABLED=0 go build -trimpath -o bin/gallery ./cmd/gallery

test:
	go test ./...

# The full internal/gallery race run can exceed Go's default 10-minute package timeout on CI.
race:
	go test -race -count=1 -timeout=20m ./...

vet:
	go vet ./...

vuln:
	GOTOOLCHAIN=go1.27.5 go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...

check: vet race vuln

docker:
	sh scripts/build-image.sh --load -t gallery:local

magnet-transport-test:
	docker run --rm --network none -v "$(CURDIR)/scripts/test-magnet-transports.py:/test-magnet-transports.py:ro" \
		--entrypoint python3 gallery:local /test-magnet-transports.py /usr/local/bin/gallery --restart --legacy-aria2 /usr/bin/aria2c

docker-test: magnet-transport-test
	python3 scripts/test-deployment.py --mode docker --image gallery:local
	python3 scripts/test-security-regressions.py --mode docker --image gallery:local
	python3 scripts/test-lifecycle.py --mode docker --image gallery:local
	python3 scripts/test-consistency.py --mode docker --image gallery:local
	python3 scripts/test-fixture-cleanup.py --image gallery:local
	python3 scripts/test-shutdown.py --mode docker --image gallery:local
	python3 scripts/test-compose.py
	python3 scripts/test-env-docker.py
	python3 scripts/test-single-mount-docker.py

browser-test:
	node scripts/test-upload-hash.cjs
	node scripts/test-resume-ack.cjs
	node scripts/test-ui.cjs bin/gallery
	node scripts/test-upload-queue.cjs bin/gallery
	node scripts/test-browse-performance.cjs bin/gallery
	python3 scripts/test-thumbnail-csp.py --mode docker --image gallery:local --report test-results/thumbnail-csp.json
	node scripts/test-lifecycle.cjs bin/gallery
	python3 scripts/test-resume-ack-runtime.py --mode docker --image gallery:local
	python3 scripts/test-resume-ack-runtime.py --suite editor --mode docker --image gallery:local

# Explicit sequencing also keeps browser fixtures serialized under make -j.
verify:
	$(MAKE) check
	$(MAKE) build
	$(MAKE) docker
	$(MAKE) docker-test
	$(MAKE) browser-test

clean:
	go clean ./...
