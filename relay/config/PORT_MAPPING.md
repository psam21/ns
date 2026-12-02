# Port Mapping for Multi-Environment Setup

This document outlines the port assignments for running development, testing, and production environments simultaneously on the same host.

## Port Assignments

### Development Environment
- **WebSocket**: `8081` (WS_ADDR)
- **Metrics**: `8182` (METRICS.PORT)
- **Database**: `5433` (PostgreSQL)

### Testing Environment
- **WebSocket**: `8082` (WS_ADDR)
- **Metrics**: `8183` (METRICS.PORT)
- **Database**: `5434` (PostgreSQL)

### Production Environment
- **WebSocket**: `8080` (WS_ADDR)
- **Metrics**: `8180` (METRICS.PORT)
- **Database**: `5432` (PostgreSQL)

## Configuration Files

- **Development**: `config/development.yaml`
- **Testing**: `config/test.yaml`
- **Production**: `config/production.yaml`

## Docker Compose Files

- **Development DB**: `docker/compose/docker-compose.development.yml`
- **Testing DB**: `docker/compose/docker-compose.test.yml`
- **Production**: `docker/compose/docker-compose.standalone.yml`

## Usage Examples

### Start Development Environment
```bash
# Start development database
docker-compose -f docker/compose/docker-compose.development.yml up -d

# Run relay with development config
./relay --config config/development.yaml
```

### Start Testing Environment
```bash
# Start testing database
docker-compose -f docker/compose/docker-compose.test.yml up -d

# Run relay with test config
./relay --config config/test.yaml
```

### Start Production Environment
```bash
# Start production database
docker-compose -f docker/compose/docker-compose.standalone.yml up -d

# Run relay with production config
./relay --config config/production.yaml
```

## Access URLs

### Development
- **WebSocket**: `ws://localhost:8081`
- **Metrics**: `http://localhost:8182/metrics`

### Testing
- **WebSocket**: `ws://localhost:8082`
- **Metrics**: `http://localhost:8183/metrics`

### Production
- **WebSocket**: `ws://localhost:8080`
- **Metrics**: `http://localhost:8181/metrics`

## Port Conflict Prevention

All ports are carefully assigned to avoid conflicts:
- WebSocket ports: 8080, 8081, 8082
- Metrics ports: 8180, 8181, 8182, 8183
- Database ports: 5432, 5433, 5434

## Environment Variables

You can override ports using the `NOSTR_*` environment variables.

The older `SHUGUR_*` names were accepted as a compatibility alias during a
migration window that has now closed (#111). They are **no longer read**: a
`SHUGUR_*` variable is ignored and the configuration falls back to its default.
The window was closed only after production ran canonical-only, a legacy-only
restart was verified to work while emitting a deprecation warning, and the
aliases had been announced since 2026-08-28.

```bash
# Development
export NOSTR_WS_ADDR=":8081"
export NOSTR_METRICS_PORT="8182"
export NOSTR_DB_PORT="5433"

# Testing
export NOSTR_WS_ADDR=":8082"
export NOSTR_METRICS_PORT="8183"
export NOSTR_DB_PORT="5434"

# Production
export NOSTR_WS_ADDR=":8080"
export NOSTR_METRICS_PORT="8181"
export NOSTR_DB_PORT="5432"
```

For nested settings, the canonical full-path form is also accepted. For example, `NOSTR_RELAY_THROTTLING_MAX_CONNECTIONS` maps to `relay.throttling.max_connections`, while `NOSTR_MAX_CONNECTIONS` remains supported for compatibility with existing installers.