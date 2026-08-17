# 祁连山华隆保护站 — 巡护调度系统

A self-contained Go backend for the Hualong Protection Station patrol dispatch
system. It coordinates daily task assignment for rangers, drone crews, and
emergency supply depots across five workflows:

1. **巡护任务派发** — patrol task dispatch with per-ranger conflict locking.
2. **事件分级上报** — severity-graded event reporting (fire/poaching require
   photo + location; fire events have a 15-minute response deadline).
3. **物资领用补领** — material requisition with dispatcher approval and
   purpose recording.
4. **轨迹打卡核验** — ranger check-in verification (every 2 hours, within the
   assigned patrol grid).
5. **交接班归档** — shift handover requiring return-to-station and equipment
   verification.

Additional capabilities:
- **Airspace conflict prevention** — drones and rangers cannot occupy the same
  grid simultaneously.
- **Offline recovery** — when the patrol terminal is offline, check-ins and
  events are buffered locally and replayed in timestamp order on reconnect.
  Replay is idempotent (no duplicate reports) and failed entries are routed to
  a manual-review queue (no missing reports).
- **Background workers** — a fire-response monitor marks overdue fire events,
  and an offline-sync worker periodically replays buffered data.

## Requirements

- Go 1.26

## Project layout

```
cmd/server/          HTTP server entry point
internal/domain/     domain models and state machines
internal/store/      in-memory persistence layer
internal/dispatch/   application orchestration + offline buffer
internal/httpapi/    HTTP handlers and router
internal/worker/     background monitors (fire deadline, offline sync)
```

## Configuration

The server reads `config.json` (path overridable with `-config`). Defaults:

| Key                     | Default | Meaning                              |
| ----------------------- | ------- | ------------------------------------ |
| `addr`                  | `:54598`| listen address                       |
| `checkin_interval`      | `2h`    | required check-in cadence            |
| `fire_response_deadline`| `15m`   | fire event response deadline         |
| `offline_sync_interval` | `30s`   | offline replay worker tick           |
| `fire_monitor_interval` | `5s`    | fire deadline monitor tick           |

## Running locally

```sh
go run ./cmd/server
```

The server listens on `http://localhost:54598`.

## Main HTTP API

| Method | Path                                   | Description                          |
| ------ | -------------------------------------- | ------------------------------------ |
| GET    | `/api/health`                          | health + pending counts              |
| POST   | `/api/rangers`                         | register a ranger                    |
| GET    | `/api/rangers`                         | list rangers                         |
| GET    | `/api/grids/{id}`                      | grid occupancy                       |
| POST   | `/api/tasks`                           | dispatch a patrol task               |
| POST   | `/api/tasks/{id}/accept`               | accept a task                        |
| POST   | `/api/tasks/{id}/start`                | start a task                         |
| POST   | `/api/tasks/{id}/complete`             | complete a task (frees grid)         |
| POST   | `/api/tasks/{id}/cancel`               | cancel a task                        |
| POST   | `/api/checkins`                        | record a check-in                    |
| POST   | `/api/events`                          | report an event                      |
| POST   | `/api/events/{id}/acknowledge`         | acknowledge an event                 |
| POST   | `/api/events/{id}/respond`             | respond to an event                  |
| POST   | `/api/events/{id}/close`               | close an event                       |
| POST   | `/api/materials`                       | request material                     |
| POST   | `/api/materials/{id}/approve`          | approve a requisition                |
| POST   | `/api/materials/{id}/reject`           | reject a requisition                 |
| POST   | `/api/materials/{id}/issue`            | issue material                       |
| POST   | `/api/materials/{id}/return`           | return material                      |
| POST   | `/api/shifts`                          | initiate a shift handover            |
| POST   | `/api/shifts/{id}/verify`              | verify equipment                     |
| POST   | `/api/shifts/{id}/complete`            | complete a shift handover            |
| POST   | `/api/sync`                            | enqueue + replay offline entries     |
| GET    | `/api/manual-review`                   | list failed offline entries          |
| POST   | `/api/manual-review/{id}/resolve`      | resolve a manual-review entry        |

## Testing

```sh
go test -timeout=120s -count=1 ./...
```

## Docker

The Dockerfile is a multi-stage build supporting amd64 and arm64.

```sh
docker build -t hualong-dispatch .
docker run -p 54598:54598 hualong-dispatch
```

Build for both platforms with Buildx:

```sh
docker buildx build --platform linux/amd64,linux/arm64 -t hualong-dispatch .
```

## Example: dispatch and check-in

```sh
# Register a ranger
curl -s localhost:54598/api/rangers \
  -H 'Content-Type: application/json' \
  -d '{"id":"r1","name":"Li","home_grid":"G1"}'

# Dispatch a task
curl -s localhost:54598/api/tasks \
  -H 'Content-Type: application/json' \
  -d '{"grid_id":"G1","assignee_type":"ranger","assignee_id":"r1","dispatcher_id":"disp1"}'

# Report a fire
curl -s localhost:54598/api/events \
  -H 'Content-Type: application/json' \
  -d '{"reporter_id":"r1","grid_id":"G1","severity":"fire","has_photo":true,"has_location":true,"description":"smoke"}'
```
