# ocpp-lens REST contract

A service that implements these four endpoints can be read by ocpp-lens with
`--source rest+https://host/base`. All are `GET` and return JSON. ocpp-lens sends no
other method. Times are RFC 3339 with a UTC offset (`2026-11-08T10:00:00.123Z`).
Extra headers (for example `Authorization: Bearer …`) come from `OCPP_LENS_HEADERS`.
Every call must answer within 10 s, or ocpp-lens reports a timeout.

## `GET /stations`

Every charger the service knows.

```json
[{"id": "CP-001"}, {"id": "CP-002"}]
```

## `GET /bounds?station=CP-001`

The time of the charger's oldest and newest message. Both are `null` when it has none.

```json
{"oldest": "2026-11-01T00:00:03Z", "newest": "2026-11-08T12:00:00Z"}
```

## `GET /messages?station=&from=&to=&actions=&limit=`

The charger's messages with `from <= timestamp < to`, oldest first.

| Parameter | Meaning |
|---|---|
| `station` | Charger id. |
| `from`, `to` | Time range, half open. |
| `actions` | Optional, comma separated. When set, return CALLs with these actions **and every reply to them** (CALLRESULT and CALLERROR with the same message id), even replies stored without an action. |
| `limit` | Return at most this many rows. ocpp-lens asks for one more than it shows; getting more than that tells it the range is too big. |

Each row is a CitrineOS `OCPPMessages` row:

```json
[
  {"id": 9497951, "stationId": "CP-001", "origin": "cs", "protocol": "ocpp1.6",
   "message": [2, "c009…", "Heartbeat", {}], "timestamp": "2026-11-03T10:40:33.463Z"}
]
```

- `origin`: `cs` for charger to CSMS, `csms` for CSMS to charger.
- `message`: the OCPP-J frame as a JSON array, or a string holding one.
- `id`: optional. It orders rows logged in the same millisecond.
- Rows with a `protocol` other than `ocpp1.6` are skipped.

## `GET /action-counts?station=&from=&to=`

CALLs per action in the range, used for the message-type chips.

```json
{"Heartbeat": 120, "StatusNotification": 14}
```
