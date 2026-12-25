# Docker-only toolchain: the host needs only Docker and git.
GO_IMAGE := golang:1.26.11-alpine3.23
NODE_IMAGE := node:24.22.3-alpine3.24
REPO := $(notdir $(CURDIR))
ARGS ?=

# The repo alone, without a Go workspace. A workspace of several repos sets GO_MOUNTS, GO_DIR and GO_WORK in
# ../local.mk, which is not part of any repo (CONTRIBUTING.md).
GO_MOUNTS = -v $(CURDIR):/w/$(REPO)
GO_DIR = /w/$(REPO)
GO_WORK = off
-include ../local.mk

# nodynamic: gen2brain/webp uses its built-in decoder and encoder, never a system libwebp.
DOCKER_GO_FLAGS = --rm \
	$(GO_MOUNTS) \
	-v openholm-gomod:/go/pkg/mod \
	-v openholm-gocache:/root/.cache/go-build \
	-w $(GO_DIR) \
	-e CGO_ENABLED=0 \
	-e GOFLAGS=-tags=nodynamic \
	-e GOWORK=$(GO_WORK)
DOCKER_GO = docker run $(DOCKER_GO_FLAGS) $(GO_IMAGE)

# The S3 driver's test server: SeaweedFS (MinIO's images are no longer published on Docker Hub).
SEAWEEDFS_IMAGE := chrislusf/seaweedfs:4.53
S3_NET := openholm-s3-test
S3_HOST := openholm-s3-seaweedfs
S3_KEY := openholmtest
S3_SECRET := openholmtest-secret

# Postgres for make test-pg: the lowest version Openholm supports is 14, the tests run on 17.
PG_IMAGE := postgres:17-alpine

# The admin runs at the same path as the Go runs, so a node_modules volume shared with a dev setup stays valid. Its
# tests also run preview/bridge.js.
# pnpm itself comes from corepack at the version pinned in admin/package.json.
DOCKER_NODE = docker run --rm \
	-v $(CURDIR)/admin:$(GO_DIR)/admin \
	-v $(CURDIR)/preview:$(GO_DIR)/preview:ro \
	-v openholm-admin-nm:$(GO_DIR)/admin/node_modules \
	-v openholm-pnpm:/pnpm-store \
	-w $(GO_DIR)/admin \
	-e CI=true \
	-e COREPACK_HOME=/pnpm-store/corepack \
	-e COREPACK_ENABLE_DOWNLOAD_PROMPT=0 \
	-e pnpm_config_store_dir=/pnpm-store/store \
	$(NODE_IMAGE)

.PHONY: test test-go test-admin test-s3 test-pg test-pgbouncer openapi get dist release
# make test ARGS="-run TestX ./app/" narrows the go test run.
test: test-go test-admin

test-go:
	$(DOCKER_GO) sh -c 'go vet ./... && go test $(if $(ARGS),$(ARGS),./...)'

# make get PKG=example.com/mod@latest adds a dependency to this module (outside the workspace, so go.mod changes).
get:
	$(DOCKER_GO) sh -c 'GOWORK=off go get $(PKG)'

# SeaweedFS on a throwaway network for the S3 driver tests (they skip without OPENHOLM_TEST_S3_ENDPOINT) and those of media
# migrate, restore, drop-local and sweep (a bucket in memory without it). The container and the network are removed afterwards, also when the tests fail.
test-s3:
	@docker rm -f $(S3_HOST) >/dev/null 2>&1; docker network rm $(S3_NET) >/dev/null 2>&1; true
	docker network create $(S3_NET) >/dev/null
	docker run -d --rm --name $(S3_HOST) --network $(S3_NET) \
		--tmpfs /data -e AWS_ACCESS_KEY_ID=$(S3_KEY) -e AWS_SECRET_ACCESS_KEY=$(S3_SECRET) $(SEAWEEDFS_IMAGE) \
		server -dir=/data -ip.bind=0.0.0.0 -s3 -master.volumeSizeLimitMB=64 -volume.max=0 >/dev/null
	docker run $(DOCKER_GO_FLAGS) --network $(S3_NET) -e OPENHOLM_TEST_S3_ENDPOINT=http://$(S3_HOST):8333 \
		-e OPENHOLM_TEST_S3_ACCESS_KEY=$(S3_KEY) -e OPENHOLM_TEST_S3_SECRET_KEY=$(S3_SECRET) $(GO_IMAGE) \
		sh -c 'i=0; until wget -qO- http://$(S3_HOST):8333/healthz >/dev/null 2>&1; do \
			i=$$((i+1)); [ $$i -gt 120 ] && echo "seaweedfs did not start" && exit 1; sleep 0.5; done; \
			go test -count=1 -v -run "S3|Migrate|RestoreFromTar|HideTrashed|CopyReadBack|DropLocal|Sweep" ./media/storage/ ./media/'; \
	status=$$?; docker rm -f $(S3_HOST) >/dev/null; docker network rm $(S3_NET) >/dev/null; exit $$status

# The Go tests on Postgres: a throwaway postgres container on a private network, and OPENHOLM_TEST_POSTGRES_URL, with which
# every db.Open of a test that leaves the URL empty gets the schema of its path (dropped on the last Close; a test's
# temp path makes it fresh). Names are unique per run; the container and the network are removed afterwards, also
# when the tests fail or the run is interrupted. fsync is off: the data lives in a tmpfs and dies with the container.
# make test-pg ARGS="./db/" narrows the run.
test-pg:
	@pg=openholm-pg-$(REPO)-$$$$; \
	trap 'docker rm -f $$pg >/dev/null 2>&1; docker network rm $$pg >/dev/null 2>&1' EXIT; trap 'exit 130' INT TERM HUP; \
	docker network create $$pg >/dev/null || exit 1; \
	docker run -d --rm --name $$pg --network $$pg --tmpfs /var/lib/postgresql/data \
		-e POSTGRES_USER=openholm -e POSTGRES_PASSWORD=openholm -e POSTGRES_DB=openholm $(PG_IMAGE) \
		-c max_connections=400 -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null || exit 1; \
	i=0; until docker exec $$pg pg_isready -q -h 127.0.0.1 -U openholm -d openholm; do \
		i=$$((i+1)); [ $$i -gt 120 ] && { echo "postgres did not start" >&2; exit 1; }; sleep 0.5; done; \
	docker run $(DOCKER_GO_FLAGS) --network $$pg -e OPENHOLM_TEST_POSTGRES_URL="postgres://openholm:openholm@$$pg:5432/openholm?sslmode=disable" \
		$(GO_IMAGE) go test $(if $(ARGS),$(ARGS),./...)

# The Postgres tests of the database layer, the copies, the jobs and the change log through PgBouncer in transaction
# mode, as a client's installation behind a transaction pooler (Supavisor, PgBouncer) runs: a server connection serves
# one transaction of any client, named prepared statements are off (max_prepared_statements = 0) and the search_path
# startup parameter is dropped (ignore_startup_parameters). With OPENHOLM_TEST_POSTGRES_POOLER_URL every test-mode handle
# signs in through the pooler as a role named after its schema, whose search_path ALTER ROLE set; the role, the schema
# and their drop go to the server directly. Names are unique per run; containers and network are removed afterwards,
# also when the tests fail or the run is interrupted. make test-pgbouncer ARGS="./jobs/" narrows the run.
PGBOUNCER_IMAGE := edoburu/pgbouncer:v1.26.1-p0
PGBOUNCER_PKGS := ./db/ ./app/ ./jobs/ ./changes/
test-pgbouncer:
	@pg=openholm-pgb-$(REPO)-$$$$; bouncer=$$pg-bouncer; \
	trap 'docker rm -f $$pg $$bouncer >/dev/null 2>&1; docker network rm $$pg >/dev/null 2>&1' EXIT; trap 'exit 130' INT TERM HUP; \
	docker network create $$pg >/dev/null || exit 1; \
	docker run -d --rm --name $$pg --network $$pg --tmpfs /var/lib/postgresql/data \
		-e POSTGRES_USER=openholm -e POSTGRES_PASSWORD=openholm -e POSTGRES_DB=openholm $(PG_IMAGE) \
		-c max_connections=400 -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null || exit 1; \
	i=0; until docker exec $$pg pg_isready -q -h 127.0.0.1 -U openholm -d openholm; do \
		i=$$((i+1)); [ $$i -gt 120 ] && { echo "postgres did not start" >&2; exit 1; }; sleep 0.5; done; \
	docker run -d --rm --name $$bouncer --network $$pg \
		-e DATABASE_URL="postgres://openholm:openholm@$$pg:5432/openholm" -e AUTH_TYPE=scram-sha-256 -e AUTH_USER=openholm \
		-e POOL_MODE=transaction -e MAX_PREPARED_STATEMENTS=0 -e IGNORE_STARTUP_PARAMETERS=extra_float_digits,search_path \
		-e MAX_CLIENT_CONN=2000 -e DEFAULT_POOL_SIZE=8 -e MAX_DB_CONNECTIONS=300 -e SERVER_IDLE_TIMEOUT=5 \
		$(PGBOUNCER_IMAGE) >/dev/null || exit 1; \
	i=0; until docker exec $$pg pg_isready -q -h $$bouncer -p 5432 -U openholm -d openholm; do \
		i=$$((i+1)); [ $$i -gt 120 ] && { echo "pgbouncer did not start" >&2; exit 1; }; sleep 0.5; done; \
	docker run $(DOCKER_GO_FLAGS) --network $$pg -e OPENHOLM_TEST_POSTGRES_URL="postgres://openholm:openholm@$$pg:5432/openholm?sslmode=disable" \
		-e OPENHOLM_TEST_POSTGRES_POOLER_URL="postgres://$$bouncer:5432/openholm?sslmode=disable" \
		$(GO_IMAGE) go test -count=1 $(if $(ARGS),$(ARGS),$(PGBOUNCER_PKGS))

# The generated OpenAPI document feeds the admin's types; it is written through a temp file so a failure leaves no empty one.
openapi:
	$(DOCKER_GO) go run ./cmd/openapi > admin/openapi.json.tmp
	mv admin/openapi.json.tmp admin/openapi.json

test-admin: openapi
	@docker volume create openholm-pnpm >/dev/null
	@docker volume create openholm-admin-nm >/dev/null
	$(DOCKER_NODE) sh -c 'corepack enable && pnpm install --frozen-lockfile && pnpm gen && pnpm check && pnpm test'

# make dist builds the admin into admin/dist, which the binary embeds, with LICENSES.txt for its bundled
# packages. Git keeps only a placeholder page there; a release commit holds the built files, because a site that
# requires this module gets only what is in git.
dist: openapi
	@docker volume create openholm-pnpm >/dev/null
	@docker volume create openholm-admin-nm >/dev/null
	$(DOCKER_NODE) sh -c 'corepack enable && pnpm install --frozen-lockfile && pnpm gen && pnpm build && \
		node scripts/check-shared.mjs && pnpm licenses list --prod --json | node scripts/licenses.mjs'

# make release VERSION=v0.1.1 makes a release of the core: a commit with the built admin beside main, and the tag on it.
# The commit is made through a git index of its own, so the branch and the usual index stay as they are, and the
# placeholder page comes back afterwards. A failure leaves no tag. It pushes nothing: a pushed version is public for
# good (the module proxy keeps it), so the push is a step of its own.
release:
	@v='$(VERSION)'; \
	die() { echo "release: $$*" >&2; exit 1; }; \
	printf '%s\n' "$$v" | grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+' || die "usage: make release VERSION=v0.1.1"; \
	[ "$$(git branch --show-current)" = main ] || die "not on main"; \
	s=$$(git status --porcelain) || die "git status failed"; \
	[ -z "$$s" ] || die "the working tree is dirty, commit first"; \
	git fetch -q --tags origin main || die "git fetch failed"; \
	[ "$$(git rev-parse HEAD)" = "$$(git rev-parse FETCH_HEAD)" ] || die "main differs from origin/main: push or pull first"; \
	if git rev-parse -q --verify "refs/tags/$$v" >/dev/null; then die "the tag $$v exists"; fi; \
	grep -qF "const Version = \"$${v#v}\"" version/version.go || die "version/version.go does not say $${v#v}"; \
	trap 'git restore admin/dist/index.html' EXIT; trap 'exit 130' INT TERM HUP; \
	$(MAKE) dist GO_WORK=off || die "the admin did not build"; \
	grep -q 'id="root"' admin/dist/index.html || die "admin/dist holds no built admin"; \
	index="$$(git rev-parse --absolute-git-dir)/release-index"; \
	GIT_INDEX_FILE="$$index" git read-tree HEAD && \
	GIT_INDEX_FILE="$$index" git add -f admin/dist && \
	tree=$$(GIT_INDEX_FILE="$$index" git write-tree) && \
	commit=$$(git commit-tree "$$tree" -p HEAD -m "Built admin for $$v" \
		-m "Signed-off-by: $$(git config user.name) <$$(git config user.email)>") && \
	git tag -a "$$v" -m "Openholm $${v#v}" "$$commit" || die "no release commit"; \
	echo "Tagged $$v. Publish it: git push origin $$v"
