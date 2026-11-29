# ocpp-lens

A read-only viewer that shows one charger's OCPP traffic as a timeline: requests paired with
their responses, response times, unanswered calls, and repetitive Heartbeat/MeterValues runs
collapsed. It is built for CitrineOS operators debugging charger and session problems.

**Status:** early release, looking for feedback. One container with a login, reading saved
files or a CitrineOS database, Hasura or REST endpoint. **OCPP 2.0.1 is not supported yet**;
only OCPP 1.6. Issues and pull requests are welcome.

![Problems list: stepping through refused StartTransactions and opening one](docs/media/problems.gif)

<details>
<summary>More: meter going backwards, raw frames, pinned fields</summary>

A stop replay: only problems, the meter-backwards reading and its raw OCPP frame.

![Stop replay: meter backwards and the raw frame](docs/media/replay.gif)

Filtering to one message type and pinning fields (SoC, power) onto every row.

![Type filter and pinned fields](docs/media/fields.gif)

</details>

The GIFs use the bundled anonymized samples in `testdata/samples`.

## Run with Docker

Run it next to the database: every timeline is a query, and over a long link the reads are
slow. Make a password hash, then start the container:

```bash
docker build -t ocpp-lens .
echo -n 'a long password' | docker run --rm -i ocpp-lens hash-password
# → $2a$12$…

docker run -d --name ocpp-lens -p 127.0.0.1:8080:8080 \
  -e DATABASE_URL='postgres://ocpp_lens:…@db-host:5432/citrine?sslmode=require' \
  -e ADMIN_USER=admin -e ADMIN_PASSWORD_HASH='$2a$12$…' \
  -e MASK_IDTAGS=true \
  ocpp-lens
```

Then open http://127.0.0.1:8080 and log in. `GET /healthz` answers `ok` without a login, for
an orchestrator's health check (the image has no shell, so it has no HEALTHCHECK of its own).

**Put it behind TLS.** The image serves plain HTTP. Publish the port on 127.0.0.1 and reach it
through an SSH tunnel, or put it behind a TLS proxy that sends `X-Forwarded-Proto: https`:
the session cookie is marked `Secure` only then. `X-Forwarded-For` is trusted only from a
loopback address, so login throttling sees real clients only when the proxy and ocpp-lens share
a network namespace (e.g. `--network host`). Otherwise every client shares the proxy's address,
and 5 wrong passwords from anyone lock everyone out for 15 minutes.

## Run from source

```bash
make web && make build
export ADMIN_USER=admin ADMIN_PASSWORD_HASH="$(echo -n 'dev password' | ./ocpp-lens hash-password)"
./ocpp-lens --data testdata/samples      # then open http://127.0.0.1:8080
```

`testdata/samples` holds five anonymized captures of real charger traffic (a clean session,
clock skew, an orphan StopTransaction, a stop replay and a reconnect loop), so you can try it
without a CSMS. `make smoke` builds the image and checks health, login and the API on them.

## Configuration

| Variable | Meaning |
|---|---|
| `DATABASE_URL` | Where to read from (same values as `--source`, see below). Never logged or shown in the UI. `OCPP_LENS_SOURCE` is the older name; setting both to different values is an error. |
| `ADMIN_USER`, `ADMIN_PASSWORD_HASH` | **Required.** The one login. Make the bcrypt hash with `ocpp-lens hash-password`. There is no anonymous mode. |
| `MASK_IDTAGS` | `true` shows idTags as a stable hash (`tag#3f9a1c`, the same card always gives the same tag) and hides DataTransfer `data`, which can carry a vehicle's MAC address. Tags change when the password hash changes. |
| `LISTEN_ADDR` | Listen address. The image sets `0.0.0.0:8080`; the binary defaults to `127.0.0.1:8080`. |
| `OCPP_LENS_HEADERS` | HTTP headers for GraphQL and REST sources, one `Name: value` per line. |

Flags (`--data`, `--source`, `--addr`, `--fields`, `--rules`) win over the variables. A session
lasts 12 hours and ends when the server restarts; 5 wrong passwords from one address lock it
out for 15 minutes.

## Input file format

Every `*.jsonl` file in `--data` is loaded. One JSON object per line, shaped like a CitrineOS
`OCPPMessages` row:

```json
{"id":123,"stationId":"CP-1","correlationId":"abc","origin":"cs","protocol":"ocpp1.6","action":"BootNotification","message":[2,"abc","BootNotification",{}],"timestamp":"2026-11-08T10:15:02.123Z"}
```

- `message` is the full OCPP frame, as a JSON array or a string containing one.
- `origin` is `cs` (charger to CSMS) or `csms` (CSMS to charger).
- `timestamp` must carry a UTC offset (`Z` or `+05:30`).
- `id` is optional and only breaks ties when sorting.

## Reading CitrineOS

`--source` (or `DATABASE_URL`, better when the value holds a password) points at a live
store instead of files. Every read is one charger over at most 7 days, at most 20,000
messages, and gives up after 10 s.

| Source | Value |
|---|---|
| The CitrineOS database | `postgres://ocpp_lens:…@host:5432/citrine` |
| CitrineOS's Hasura endpoint | `graphql+https://host:8090/v1/graphql` |
| Any service implementing [the REST contract](docs/rest-contract.md) | `rest+https://host/ocpp` |

**Postgres.** Create a read-only role. ocpp-lens also runs every query in a READ ONLY
transaction, with at most 2 connections:

```sql
CREATE ROLE ocpp_lens LOGIN PASSWORD '...';
ALTER ROLE ocpp_lens SET default_transaction_read_only = on;
ALTER ROLE ocpp_lens SET statement_timeout = '10s';
GRANT USAGE ON SCHEMA public TO ocpp_lens;
GRANT SELECT ON "OCPPMessages" TO ocpp_lens;
-- optional, for the version check and station picker:
GRANT SELECT ON "ChargingStations" TO ocpp_lens;
```

On RDS and other managed Postgres, create the role as the master user, but run the `GRANT`s
as the role that owns the CitrineOS tables (usually the one CitrineOS connects as): the
master user can't grant on tables it doesn't own.

At startup ocpp-lens checks for an index that starts with (`stationId`, `timestamp`) or
(`stationId`, `correlationId`). It never creates one. Without one it shows a banner with the
statement to run:

```sql
CREATE INDEX CONCURRENTLY ocpp_lens_station_time ON "OCPPMessages" ("stationId", "timestamp");
```

**GraphQL.** Headers come from `OCPP_LENS_HEADERS`, one `Name: value` per line. Prefer a
Hasura role with select-only permission on `OCPPMessages` (and `ChargingStations`, with
aggregations allowed and no row limit; ocpp-lens reports a capped answer as an error) over
the admin secret:

```sh
OCPP_LENS_HEADERS=$'x-hasura-admin-secret: …\nx-hasura-role: ocpp_lens' \
OCPP_LENS_SOURCE=graphql+https://host:8090/v1/graphql ./ocpp-lens
```

ocpp-lens only sends queries. Indexes can't be checked over GraphQL, and when a request
gives up after 10 s Hasura's query may still be running, so give the database role Hasura
uses a `statement_timeout`.

**REST.** Same headers variable. Only `GET` is sent.

## Anomaly rules

The list on the left of the timeline comes from nine rules. Repeats in a row are merged
into one entry with a count.

| Rule | Fires when | Threshold key | Default |
|---|---|---|---|
| `no-response` | a request gets no reply within 30 s | (fixed) | 30 s |
| `refused` | a reply is a CALLERROR, or refuses (Rejected, Blocked, Expired, Invalid, ConcurrentTx) | | |
| `meter-backwards` | the energy register drops within one transaction | | |
| `tx-no-stop` | a new transaction starts on a connector whose last one never stopped | | |
| `stop-lost` | a StopTransaction got a CALLERROR or no reply, so the CSMS may still hold the transaction open (the next start then fails with ConcurrentTx) | | |
| `clock-skew` | a payload timestamp is off the received time by more than | `clockSkewSeconds` | 300 |
| `heartbeat-gap` | the charger sends nothing (no heartbeat or any other message) for longer than this many heartbeat intervals | `heartbeatGapFactor` | 3 |
| `boot-loop` | more than this many boots fall within one hour | `bootsPerHour` | 3 |
| `status-stuck` | a connector keeps one status this long during a transaction | `statusStuckHours` | 6 |

The heartbeat interval is the one the last BootNotification reply set; without a boot in
range it is the median gap between heartbeats. To change thresholds, pass a file holding
only the keys you want to change:

```sh
echo '{"bootsPerHour": 5}' > rules.json
./ocpp-lens --source … --rules rules.json
```

With a message-type filter on, tracks and rules need every message, so the tracks are
marked incomplete and no anomalies are listed.

## Licence

Apache-2.0
