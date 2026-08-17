# autofund — European Automotive Electrification Fund Coordination Service

A self-contained Go HTTP backend that coordinates four roles — vehicle manufacturers,
battery & parts suppliers, review agencies, and finance departments — around a single
industrial-support fund. Enterprises submit applications and fund plans; reviewers score
technical feasibility and employment impact within a bounded window; the finance department
allocates from a budget pool and disburses funds, with automatic re-disbursement on failure
or enterprise return.

## Roles & Responsibilities

| Role | Actions |
|---|---|
| Enterprise (manufacturer / supplier) | Submit application, resubmit corrected materials, raise objection, return funds |
| Review agency | Start review, submit scores, request correction, close review window |
| Finance department | Create/close budget pools, allocate funds, initiate & complete disbursement, carryover |
| System (background) | Auto-reject overdue corrections, auto-retry failed/returned disbursements |

## State Machine

```
draft → submitted → under_review → scored → allocated → disbursing → disbursed → closed
                    ↓                ↑         ↓           ↓
              correction_required    objection  rejected    disbursement_failed → (retry)
                    ↓                ↑                     ↓
              (resubmit/overdue→rejected)          returned → (auto re-disburse)
```

## API Endpoints

### Applications
- `POST /api/applications` — submit application
- `GET /api/applications` — list all applications
- `GET /api/applications/{id}` — get application
- `POST /api/applications/{id}/correction` — request material correction (reviewer)
- `POST /api/applications/{id}/resubmit` — resubmit corrected materials (enterprise)
- `POST /api/applications/{id}/objection` — raise review objection (enterprise)
- `GET /api/applications/{id}/audit` — audit trail

### Reviews
- `POST /api/applications/{id}/reviews` — start review (assign reviewer)
- `GET /api/applications/{id}/reviews` — list reviews
- `POST /api/reviews/{id}/score` — submit technical & employment scores
- `POST /api/applications/{id}/close-review` — close review window

### Finance
- `POST /api/applications/{id}/allocate` — allocate funds from budget pool
- `POST /api/applications/{id}/disburse` — initiate disbursement
- `POST /api/disbursements/{id}/complete` — mark disbursement succeeded/failed
- `POST /api/applications/{id}/return` — enterprise returns funds

### Budgets
- `POST /api/budgets` — create budget pool
- `GET /api/budgets` — list budget pools
- `POST /api/budgets/{id}/close` — close budget pool
- `POST /api/budgets/carryover` — carryover remaining funds to next period

### Health
- `GET /health` — health check

## Input / Output

All request and response bodies are JSON. Monetary amounts are in **euro cents** (int64).
Example application submission:

```json
POST /api/applications
{
  "enterprise_id": "volkswagen",
  "enterprise_type": "vehicle_manufacturer",
  "project_name": "EV Platform MEB+",
  "materials": [{"name": "feasibility.pdf", "type": "pdf", "checksum": "sha256:abc"}],
  "fund_plan": {"requested_amount": 50000000, "description": "battery assembly line"},
  "review_window_seconds": 604800,
  "min_reviewers": 2
}
```

## Run Locally

```bash
go run ./cmd/server
# Server starts on :58494
```

Environment variables:
- `AUTOFUND_ADDR` — listen address (default `:58494`)
- `AUTOFUND_DATA_PATH` — JSON persistence file path (empty = in-memory)
- `AUTOFUND_TASK_INTERVAL` — background task interval (default `10s`)

## Test

```bash
go test -timeout=120s -count=1 ./...
```

Tests cover: normal end-to-end flow, input validation, state-transition errors,
concurrent budget allocation, concurrent duplicate-review prevention, disbursement
failure & retry, enterprise return & re-disbursement, overdue correction auto-reject,
budget carryover, file persistence, and panic recovery.

## Docker

```bash
# Build (supports amd64 and arm64)
docker build -t autofund .

# Run
docker run -p 58494:58494 autofund

# Multi-arch build
docker buildx build --platform linux/amd64,linux/arm64 -t autofund .
```

To persist data across restarts, mount a volume:
```bash
docker run -p 58494:58494 -v autofund-data:/data -e AUTOFUND_DATA_PATH=/data/store.json autofund
```
