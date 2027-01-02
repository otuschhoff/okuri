<p align="center">
  <img src="./docs/logo.svg" alt="okuri (送り) logo" width="96" height="96" />
</p>

<h1 align="center">okuri (送り)</h1>

<p align="center">
  Single-binary Go + Svelte 5 service for dispatch, consignment management, hierarchical packing, carrier integration, customs documentation, and tamper-evident shipping archival.
</p>

---

## Objective

Replace legacy Windows/IIS/SQL Server dispatch and carrier-middleware stacks with a self-contained, auditable, Linux-native single binary backed by pure-Go SQLite, content-addressed WORM document storage, and modern enterprise SSO (Microsoft Entra ID OIDC + Kerberos SPNEGO).

## Audience

- **Logistics & Dispatch Operators** — create and manage consignments, packing hierarchies, shipping labels, carrier tracking milestones, and customs documents.
- **Compliance, Tax & Audit Teams** — verify tamper-evident GoBD SHA-256 audit hash chains, inspect immutable WORM shipping proofs, export GoBD Z3 audit packages, and enforce GDPR/HGB 10-year retention rules.
- **Platform & Infrastructure Engineers** — operate a zero-CGO single-binary service with online SQL Server-to-SQLite migration, host/CIDR access controls, RFC 5424 SIEM syslog shipping, and InfluxDB telemetry.

## Scope

### Included
- **Shipment & Order Lifecycle:** Shipments (with derived effective status from carrier handover/delivery evidence and strict transition guards), consolidated recipients (reversible legacy alias merges, duplicate detection, 57-country live postal/street autocomplete, and map links), purchase orders (PO extraction), products, carrier orders, tracking IDs, and AD/Entra-matched agents with bidirectional cross-linking and multi-select `⌘K` search.
- **Hierarchical Packing, ZUGFeRD E-Invoices & Store-Once Documents:** Multi-level handling-unit trees (`dPacking` physical containers `bPart = 0` with dimensions, gross/tare weights, and `dPackingData` per-parcel tracking/NVE + nested packed parts `bPart = 1`), interactive Packaging Types Catalog & searchable Handling Units overview (`/api/packing/summary`, `/api/packing/units`, `/packing/{ownerGUID}`), unified shipment document tables with clear provenance (`okuri · ZUGFeRD PDF/A-3`, `okuri · Stored`, `okuri · Dynamic`, `Legacy Archive`, carrier archives), ISO 19005-3 PDF/A-3 hybrid ZUGFeRD 2.5 / Factur-X 1.09 / XRechnung 3.0 commercial e-invoices powered by [`github.com/otuschhoff/zugferd-go`](https://github.com/otuschhoff/zugferd-go) (`/api/consignments/{id}/pdf/commercial_invoice`, `/api/consignments/{id}/einvoice.xml`, `/api/consignments/{id}/einvoice/validate`) with embedded UTF-8 TrueType fonts and automatic domestic/Intra-EU/export VAT classification, store-once immutable PDFs for finalized shipments (with Admin-only template regeneration), Incoterms 2020 tooltips, XLSX exports, and IPP printing.
- **Carrier Integration & Native Tracking:** Normal mode (direct DHL Express / MyDHL API, FedEx, UPS REST providers) and Legacy mode (SOAP middleware bridge, configurable Admin-only in Settings) with live carrier REST rating (`GET /api/consignments/{id}/rates`), `singleflight` request coalescing, differential TTL caching (15m valid / 45s negative), shared `singleflight` OAuth2 token reuse, per-carrier `401`/`403` (30m) and `429 Retry-After` circuit-breaker cooldowns, max-3 per-carrier concurrency caps, proactive tracking milestone sync, and carrier exception alerts (`GET /api/tracking-ids/exceptions`).
- **Forwarders, Routing & Preference Calculation:** Configured carrier forwarders and service tariffs (`/api/forwarders`, `/routing/{code}`), optional static zone/cost matrix lookup, and deterministic origin/preference BOM calculation (`domain.Decimal`, zero floating-point drift).
- **Online Migration & WORM Archival:** Resumable online MSSQL → pure-Go SQLite sync + streaming SHA-256 row verification + zero-loss cutover, plus one-time historical carrier archive ingestion (PDF labels and end-of-day handover manifests) into read-only (`0400`) content-addressed WORM storage.
- **Compliance & Security Controls:** Append-only SHA-256 hash-chained `audit_events` + SQLite immutability triggers, GoBD Z3 ZIP export (`index.xml` + CSVs + `SHA256SUMS.txt`), GDPR Art. 17 anonymization with statutory 10-year HGB/AO retention hold, admin-only audit/agent views, host/CIDR allowlisting, and enterprise SSO without local passwords.

### Out of Scope
- Local password authentication (only Entra ID OIDC Authorization Code + PKCE and Kerberos SPNEGO are supported).
- Full ERP accounting or warehouse slot/bin management.

---

## Documentation

- **User Guide:** [Shipping, Packing & Carrier Dispatch](./docs/help/shipping-and-carrier-dispatch.md) — end-to-end operational workflow covering packing, volumetric vs. billable weight, 3-tier rate-shopping, booking, end-of-day daily closing, and automatic status progression.
- **Architecture & Spec:** [Design Specification](./docs/design-spec.md)

## Usage

### Build from Source

```bash
# 1. Build embedded Svelte 5 frontend
cd web/frontend && npm ci && npm run build && cd ../..

# 2. Build pure-Go single binary (no CGO required)
go build -o okuri ./cmd/okuri
```

### CLI Commands

| Command | Purpose |
|---|---|
| `okuri serve -c /etc/okuri/config.yaml` | Start the HTTPS server, background jobs, and embedded SPA |
| `okuri verify-config -c /etc/okuri/config.yaml` | Validate YAML schema, CIDRs, TLS pins, and security invariants |
| `okuri verify-db -c /etc/okuri/config.yaml` | Probe configured SQLite and/or Kerberos+TLS SQL Server pools |
| `okuri healthcheck -c /etc/okuri/config.yaml` | Probe `/healthz` liveness endpoint |
| `okuri migrate init \| sync \| verify \| cutover \| backup` | Run online MSSQL → SQLite migration, verification, cutover, or `VACUUM INTO` hot backup |
| `okuri archive import-sql -c ... --database <db>` | Idempotently import historical carrier PDF labels & handover manifests into WORM blob storage |
| `okuri archive verify -c /etc/okuri/config.yaml` | Verify SHA-256 integrity of every indexed WORM blob on disk |

### Minimal Configuration Example

```yaml
server:
  listen_addr: ":8443"
  tls_cert_file: "/etc/okuri/tls/server.crt"
  tls_key_file: "/etc/okuri/tls/server.key"
  allowed_hosts: ["okuri.example.internal"]
  allowed_cidrs: ["127.0.0.1/32", "::1/128", "10.0.0.0/8"]
  dev_mode: false
  read_only: false

storage:
  mode: "sqlite" # "mssql", "mssql+sync", or "sqlite"
  sqlite:
    path: "/var/lib/okuri/legacy.db"
    v2_path: "/var/lib/okuri/okuri.db"
    backup_dir: "/var/lib/okuri/backups"
    blob_dir: "/var/lib/okuri/blobs"

auth:
  oidc:
    enabled: true
    tenant_id: "<entra-tenant-guid>"
    client_id: "<entra-app-client-id>"
    client_secret_env: "OKURI_OIDC_CLIENT_SECRET"
    redirect_url: "https://okuri.example.internal:8443/auth/callback"
    admin_groups: ["okuri.admin"]
    operator_groups: ["okuri.operator"]
    viewer_groups: ["okuri.viewer"]
  spnego:
    enabled: true
    domain: "example.internal"
    keytab_path: "/var/lib/okuri/keytab/okuri.keytab"
    service_principal: "HTTP/okuri.example.internal"
    admin_groups: ["CN=IT-Admins,DC=example,DC=internal"]
    operator_groups: ["CN=Logistics-RW,DC=example,DC=internal"]
    viewer_groups: ["CN=Logistics-RO,DC=example,DC=internal"]
  keytab_rotation:
    enabled: true
    interval: "720h"           # 30 days (RFC 3244 kpasswd via adkit)
    retain_previous_kvnos: 1   # keep prior KVNO during ticket propagation
    # Automatically inherits keytab_path, domain, principal (from storage.mssql.principal),
    # and auth.spnego.service_principal when sharing the same keytab.
    # Ensure the keytab directory (e.g. /var/lib/okuri/keytab, 0700 okuri:okuri) is writable
    # by the service user for atomic rename and <keytab>.lock cross-process locking.

logging:
  level: "info"
  format: "json"
  syslog:
    enabled: true
    network: "tcp+tls"
    address: "syslog.example.internal:6514"
    tag: "okuri"
```

---

## Implementation

### Architecture Overview

```text
Browser (Svelte 5 SPA, embedded via //go:embed)
   │  HTTPS (TLS 1.2+, CSP, HSTS, __Host- Secure Cookies, CSRF)
   ▼
cmd/okuri  ──▶  web/ (Access Control: CIDRs/Hosts ──▶ Auth: OIDC/SPNEGO + RBAC ──▶ REST + SSE)
                  ├── v2/            Normalized STRICT SQLite store, GoBD hash ledger, WORM BlobStore, archive importer
                  ├── store/ & db/   Dialect-aware MSSQL (Kerberos + TLS / SHA-256 cert pin) & pure-Go modernc.org/sqlite
                  ├── migrate/       Online bulk + delta sync, streaming SHA-256 verification, zero-loss drain cutover
                  ├── search/        SQLite FTS5 cross-entity index (⌘K palette)
                  ├── carrierbridge/ Normal REST + Legacy SOAP (DHL, FedEx, UPS), live rate-shopping & tracking sync
                  ├── reports/       Pure-Go PDF (csspdf), ZUGFeRD/Factur-X PDF/A-3 (zugferd-go), XLSX, and IPP printing
                  ├── prefcalc/      Deterministic origin/preference BOM calculator
                  ├── jobs/          Panic-recovered background scheduler (WAL checkpoint, hot backups, chain verify, tracking)
                  └── audit/         Structured slog + GoBD ledger sink + non-blocking RFC 5424 syslog
```

### Key Technical Choices
- **Pure-Go Single Binary:** Built with `modernc.org/sqlite`, `github.com/microsoft/go-mssqldb`, `github.com/otuschhoff/adkit` (Kerberos/LDAP/SPNEGO), and embedded Svelte 5 static assets (`web/frontend/dist`).
- **Dual-Pool SQLite Concurrency:** Dedicated single-writer connection (`WAL`, `synchronous=NORMAL`, `foreign_keys=ON`) paired with a bounded read pool (`mmap_size`, `cache_size`, `STRICT` + `WITHOUT ROWID` tables) and daily online `VACUUM INTO` hot backups.
- **Tamper-Evident Compliance:** `audit_events` and `voucher_blobs` are protected by SQLite `BEFORE UPDATE`/`BEFORE DELETE` abort triggers, chained with SHA-256 hashes verified on a daily schedule, and paired with `0400` content-addressed files on disk verified on every download.
- **Frontend:** Svelte 5 + TypeScript + Tailwind CSS with History API deep-linking, virtualized/paged tables (`TblxTable`), resizable sidebar & detail panes, dark/light/system themes, and auto-detected `EN`/`DE`/`JP` localization.

### Verification & Testing

```bash
# Go lint & race-enabled test suite
golangci-lint run ./...
go test -race ./...

# Frontend typecheck, unit tests & production build
cd web/frontend && npm run check && npm test && npm run build
```

For full architectural details, see [docs/design-spec.md](./docs/design-spec.md).

