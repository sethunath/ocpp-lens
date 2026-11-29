.PHONY: web build test itest itest-up itest-down docker smoke

PG_TEST_URL := postgres://postgres:test@127.0.0.1:55432/postgres?sslmode=disable
HASURA_TEST_URL := http://127.0.0.1:55480
# The Hasura CitrineOS ships with.
HASURA_IMAGE := hasura/graphql-engine:v2.40.3

web:
	cd web && npm ci && npm run build

build:
	go build -o ocpp-lens ./cmd/ocpp-lens

test:
	go test ./...

docker:
	docker build -t ocpp-lens:dev .

# Builds the image and checks health, login and the API on the bundled samples.
smoke:
	bash scripts/container-smoke.sh

# Integration tests against throwaway Postgres and Hasura containers, removed afterwards.
itest: itest-up
	OCPP_LENS_PG_TEST_URL='$(PG_TEST_URL)' OCPP_LENS_HASURA_TEST_URL='$(HASURA_TEST_URL)' go test -count=1 ./... ; s=$$?; $(MAKE) -s itest-down; exit $$s

itest-up: itest-down
	docker network create ocpp-lens-itest >/dev/null
	docker run -d --name ocpp-lens-pgtest --network ocpp-lens-itest -e POSTGRES_PASSWORD=test -p 127.0.0.1:55432:5432 postgres:16-alpine >/dev/null
	until docker exec ocpp-lens-pgtest psql -U postgres -h 127.0.0.1 -c 'select 1' >/dev/null 2>&1; do sleep 1; done
	docker run -d --name ocpp-lens-hasuratest --network ocpp-lens-itest -p 127.0.0.1:55480:8080 \
		-e HASURA_GRAPHQL_DATABASE_URL=postgres://postgres:test@ocpp-lens-pgtest:5432/postgres \
		-e HASURA_GRAPHQL_ADMIN_SECRET=test -e HASURA_GRAPHQL_ENABLE_CONSOLE=false $(HASURA_IMAGE) >/dev/null
	until curl -sf $(HASURA_TEST_URL)/healthz >/dev/null; do sleep 1; done

itest-down:
	docker rm -f ocpp-lens-pgtest ocpp-lens-hasuratest >/dev/null 2>&1 || true
	docker network rm ocpp-lens-itest >/dev/null 2>&1 || true
