# `okuri` (送り) — Clean-Room Design & Implementation Specification

**Module:** `github.com/otuschhoff/okuri`  
**Target Runtime:** Go `1.27+` backend + Svelte `5` / Tailwind CSS `v4` SPA (embedded via `//go:embed`)  
**Status:** Design Specification (LLM-Executable)  

---

## 1. Objective

`okuri` (*sending / dispatch / waybill*) is a clean-room, single-binary Go web service with an embedded Svelte web UI that replaces a legacy Windows desktop shipping/dispatch fat client and its companion background task runner.

Its primary goals are:
1. **Focus strictly on actively used operational workflows:** Consignment & dispatch management, hierarchical packing & tracking (`NVE`/SSCC), document items & serial-number capture, master data & forwarder routing/zone-cost lookup, external XML carrier label & daily-closing bridge, preference BOM calculation, and shipping PDF/Excel document generation + IPP printing.
2. **Eliminate legacy desktop & credential architecture:** Zero SMB-hosted client binaries, zero hardcoded encryption keys, zero SQL passwords, and zero direct workstation-to-database connections.
3. **Modernize identity & transport security end-to-end:**
   - **Users & Administrators:** **Microsoft Entra ID OIDC (Authorization Code + PKCE)** and **Kerberos HTTP Negotiate (SPNEGO/GSSAPI)** only — no local password database, no basic auth.
   - **Database Connectivity & Zero-Loss SQLite Migration:** Supports running directly against the existing SQL Server database via **Kerberos/GSSAPI** (`krb5` keytab or Windows gMSA) over mandatory **TLS (`encrypt=true`)**, **online full-schema migration** (copying and incrementally syncing **every** table, including unused/dormant tables, so zero data is lost), and **cutting over to run purely on local pure-Go SQLite (`modernc.org/sqlite`)** with WAL durability and hot backups.
4. **Provide a fast, keyboard-first operational Web UI** inspired by `seki` and `opsctl`, supporting **both Dark Mode and Light Mode** (plus automatic `prefers-color-scheme` sync).

### Explicit Non-Goals (Out of Scope for v1)
- Legacy EDIFACT/X.400 gateways, FTAM banking transfers, or direct government customs-authority message certification (if customs filing is later needed, integrate a certified external SaaS API behind a dedicated adapter).
- Legacy desktop report engines or proprietary binary form templates; only actively used shipping/dispatch documents are re-implemented cleanly in HTML-to-PDF / Excel.
- Rewriting thousands of legacy stored procedures; `okuri` interoperates cleanly with the existing relational schema via parameterized queries and targeted transactional writes.

---

## 2. Functional Requirements

### FR-1: Consignment & Dispatch Management (`dConsignment`, `dConsignmentLog`)
- List, search, multi-filter (company, state, destination country, date range, consignment number, customer VAT), sort, and paginate consignments.
- Create, edit, transition state (`sState`), and cancel consignments with strict validation and optimistic concurrency (`xRowVersion`).
- Record every state transition, label print, carrier submission, and manual edit in `dConsignmentLog` (`dDate`, `nActionType`, `sInfo`, `sAdditionalInfo`, `sUser`, `xsInsertUser`) AND in `okuri`'s structured append-only audit trail.

### FR-2: Document Items & Serial Numbers (`dDocumentItem`, `dDocumentItemSerialNumber`)
- View, add, split (`fSplitQuantity`), validate (`bDocumentItemOk`), and edit consignment line items (`sPart`, `sPartDescription1..4`, `fQuantity`, `sQuantityUnit`, `fItemNumber`).
- Capture, bulk-scan (barcode/newline paste), validate uniqueness, and manage item serial numbers (`sSerialNumber`, `sSerialNumberII`, `bCIP`).

### FR-3: Hierarchical Packing, NVE/SSCC & Tracking (`dPacking`, `dPackingData`)
- Manage multi-level packing trees (`xidParent`, `nLevel`, `sPacking`, `nNumeration`, `fQuantity`, `nCount`, `fGrossWeight`, `sDescription`).
- Generate/store package-level shipping identifiers in `dPackingData` (`sNVE`, `sLabel`, `sTrackingNumber`, `nNumeration`) and display carrier tracking status alongside each parcel.

### FR-4: Master Data & Forwarder Routing (`bAddress`, `bPart`, `bCommodityCodeSOVA`, `bForwarderRouting`, `bForwarderZoneCost`)
- Search and maintain addresses (`bAddress`), parts (`bPart`), and tariff/commodity codes (`bCommodityCodeSOVA`, respecting `dValidFrom`/`dValidTo` validity windows).
- Resolve optimal forwarder routing (`bForwarderRouting` by `sCompany`, `sCountryISO`, `sZipFrom`..`sZipTo`, `dValidFrom`..`dValidTo` → `sRoutingNumber`, `sIATACode`, `nTourNumber`, `nRegionCode`) and compute zone shipping costs (`bForwarderZoneCost` by `idForwarderZone`, `sServiceType`, `fValueFrom`..`fValueTo`, `fDistanceFrom`..`fDistanceTo`).

### FR-5: Carrier Label & Daily-Closing Bridge (`carrierbridge`)
Define a clean `CarrierProvider` interface (`CreateLabel`, `ReprintLabel`, `GetLabelStatus`, `CancelLabel`, `DailyClosingFlag`, `DailyClosingFull`, `GetEdiStatus`) supporting two interchangeable backends:
- **Mode A — External SOAP Workflow-Executor Adapter (Drop-In Compatibility):**
  - Invokes the external carrier engine over SOAP 1.1 (`Execute(command, serializedWorkItem)` / `ExecuteWithLog`) using named command constants: `Label:Store`, `Label:Retry`, `Label:Reprint`, `Label:Status`, `Label:Storno`, `DailyClosing:Flag`, `DailyClosing:Full`, and `DailyClosing:EdiStatus`.
  - Optionally writes timestamped `*-OUTG.xml` / `*-RESP.xml` audit archive files and safely reads generated label/manifest PDFs from configured station/carrier directories via `os.Root` (path-traversal-proof).
  - Persists returned tracking numbers (`sTrackingNumber`) and label metadata to `dPackingData` and logs transitions in `dConsignmentLog`.
- **Mode B — Native Carrier REST Providers (Eliminates External Carrier Service):**
  - Direct Go REST adapters for active parcel carriers (**DHL**, **FedEx**, and **UPS**) using OAuth2/API credentials loaded from environment/secret store.
  - Carrier REST APIs perform address/routing validation, allocate tracking numbers, and return carrier-certified label PDFs and end-of-day manifests directly — enabling full retirement of the legacy external carrier service.
- **Live Status Stream:** Broadcast job progress, label readiness, and closing outcomes to connected Web UI clients via Server-Sent Events (SSE).

### FR-6: Preference Calculation & BOM Management (`pPart`, `pBOM`)
- Browse and edit preference parts (`pPart`) and multi-supplier Bills of Materials (`pBOM`: `sSupplier`, `sSupplierPart`, `sCommodityCode`, `fDemandQty`, `fUnitPrice`, `sQuantityUnit`).
- Compute rolled-up BOM origin/value ratios (`sum(fDemandQty * fUnitPrice)` grouped by origin/commodity code) with deterministic decimal arithmetic (never IEEE-754 `float64` for currency/weights/quantities — use fixed-point `int64` scaled units or a vetted decimal type).

### FR-7: Shipping Documents, Excel Export & IPP Printing (`reports`)
- Render active in-house A4 shipping documents (delivery notes, packing lists, commercial invoices, consignment manifests, preference BOM summaries) as pure-Go PDFs using **`github.com/otuschhoff/csspdf`** (HTML template fragments + CSS `@page` rules + `Flow` section orchestration + Go struct `SourceData`, embedded via `//go:embed` with optional external template override directory). This keeps `okuri` a **single static binary** with zero headless-browser or proprietary report-engine dependencies.
- Carrier-certified shipping labels (DHL/FedEx/UPS barcodes) are obtained directly as PDFs from `carrierbridge` (Mode A or Mode B) rather than hand-drawn.
- Export filtered table views and BOM rollups to `.xlsx` (`github.com/xuri/excelize/v2` streaming writer) and `.csv`.
- Support direct browser PDF preview/print and optional server-side IPP/CUPS printing to configured label/document printers with bounded timeouts.

### FR-8: Scheduled Background Jobs (`jobs`)
- Replace the legacy background service runner with an in-process, context-controlled job scheduler (e.g., carrier response folder reconciliation, stale temp-file cleanup, SQLite WAL checkpoint & hot `VACUUM INTO` backups, optional email notifications via OAuth2/TLS SMTP).

### FR-9: Dual-Backend Storage, Full-Schema Online Migration & Pure-SQLite Cutover (`db`, `migrate`)
- **Three Operational Storage Modes (`config.yaml`):**
  1. `mssql`: Runs directly against the existing SQL Server database over Kerberos/GSSAPI + TLS.
  2. `mssql+sync`: Serves live traffic from SQL Server while running a resumable, rate-limited background migration/sync into a local pure-Go SQLite database (`modernc.org/sqlite`).
  3. `sqlite`: Runs **100% locally on pure-Go SQLite** (zero SQL Server or network DB dependency) with WAL mode, hot backups (`VACUUM INTO`), and full read/write support across all `okuri` features.
- **Full-Schema Zero-Data-Loss Copy (All Tables, Active and Dormant):**
  - Dynamically introspects **every** user table in the source SQL Server database (`sys.tables`, `sys.columns`, `sys.types`, `sys.indexes`, `sys.index_columns`, `sys.foreign_keys`, `sys.default_constraints`) — including all unused/legacy tables — and generates lossless SQLite DDL plus a `_okuri_schema_meta` catalog preserving original SQL Server types, precision/scale, nullability, and column order.
  - Performs resumable, keyset-paginated initial bulk copy (`_okuri_sync_state` tracking high-watermarks per table) and streams large binary/BLOB/FILESTREAM columns in bounded chunks to keep heap usage flat.
- **Online Incremental Catch-Up (Delta Sync):**
  - While running in `mssql+sync`, continuously pulls incremental changes from tables with `xRowVersion` (`WHERE xRowVersion > @last_rowversion ORDER BY xRowVersion`), falling back to `xdChangeTime`/`xdInsertTime` or periodic PK/hash diff for tables lacking `xRowVersion`.
- **Verification & Controlled Cutover:**
  - `okuri migrate verify` (and Admin UI view) compares row counts and streaming SHA-256 canonical row checksums across **every** table between MSSQL and SQLite.
  - `okuri migrate cutover` executes a brief read-only drain, runs a final delta sync + full verification, takes a pre-cutover `VACUUM INTO` snapshot, and switches `okuri` cleanly to pure `sqlite` mode.
  - Dormant/archived tables remain locally queryable (read-only archive explorer / CSV export for `RoleAdmin`) so historical data is never lost.

---

## 3. Authentication, Authorization & Database Security

Modeled directly on `seki`'s `web/auth` architecture:

### 3.1 User & Admin Authentication (GSSAPI / Entra ID Only)
- **Zero local accounts or passwords.** Only two identity providers are supported:
  1. **Microsoft Entra ID OIDC (Authorization Code + PKCE):** Validates ID tokens against Entra's JWKS endpoint with strict `iss`, `aud`, `exp`, `nonce`, and `state` checks. Maps configured Entra security group Object IDs (or app roles) to `okuri` roles.
  2. **Kerberos HTTP Negotiate (SPNEGO / GSSAPI):** Uses `github.com/otuschhoff/adkit` + `github.com/otuschhoff/gokrb5/v9` with a dedicated HTTP service keytab (`HTTP/<fqdn>@<REALM>`). Resolves AD group membership (PAC SIDs or LDAP over Kerberos) to `okuri` roles.
- **Sessions:** Bounded in-memory (or encrypted cookie-keyed) server-side session store (`HttpOnly`, `Secure`, `SameSite=Lax`, idle & absolute TTLs, CSRF protection on all state-changing `POST`/`PUT`/`PATCH`/`DELETE` requests).
- **RBAC Roles (`Role uint8`):**
  - `RoleNone (0)`: No access.
  - `RoleViewer (1)`: Read-only inspection of consignments, packing, master data, BOMs, reports, and audit logs.
  - `RoleOperator (2)`: Create/edit consignments, packing, serial numbers, trigger carrier label requests, print documents, and run daily closings.
  - `RoleAdmin (3)`: Full administrative control including master-data edits, forwarder routing/zone costs, printer/carrier-bridge config, and manual job triggers.

### 3.2 Database Connectivity & Storage Backends (`mssql` & Pure-Go `sqlite`)
- **SQL Server (`mssql` / `mssql+sync`):** Connects exclusively via `github.com/microsoft/go-mssqldb` using **Kerberos/GSSAPI authentication** (`krb5` keytab via `adkit`/`gokrb5`, or Windows gMSA/SSPI) with **mandatory TLS (`encrypt=true`, verified server certificate — never `TrustServerCertificate=true` in production)**. The DB principal must hold least-privilege database-scoped permissions only (`SELECT`, `INSERT`, `UPDATE`, `DELETE`, `EXECUTE` on the dispatch DB — never `sysadmin`).
- **Pure-Go SQLite (`sqlite` / `mssql+sync` target):** Uses **`modernc.org/sqlite`** (zero CGO, preserving single static binary cross-compilation) with `PRAGMA journal_mode=WAL`, `PRAGMA synchronous=NORMAL`, `PRAGMA foreign_keys=ON`, `PRAGMA busy_timeout=5000`, and split reader/writer pools (single serialized writer connection + bounded concurrent reader pool) to eliminate `SQLITE_BUSY` contention.
- **Cross-Dialect Compatibility (`db/dialect.go`):**
  - Abstracts parameter binding (`@pN` vs `?N`), pagination (`OFFSET/FETCH` vs `LIMIT/OFFSET`), GUID encoding (canonical RFC 4122 lowercase string), and fixed-point decimals (lossless `INTEGER`/`TEXT` storage — zero `float64`).
  - **Optimistic Concurrency:** Every `UPDATE` enforces `WHERE <pk> = ? AND xRowVersion = ?`, returning `ErrConflict` (`HTTP 409`) when `RowsAffected() == 0`. In MSSQL, `xRowVersion` is incremented by SQL Server's `rowversion`; in SQLite, `okuri` atomically increments an 8-byte big-endian `xRowVersion` counter on every `UPDATE`.
- **Audit Attribution:** Every write populates `xsInsertUser` / `xsChangeUser` (truncated cleanly to column width) and `xdInsertTime` / `xdChangeTime` using the authenticated `Identity.ActorLabel()`.

---

## 4. Web GUI Design (Inspired by `seki` & `opsctl`, with Dark + Light Mode)

### 4.1 Tech Stack & Embedding
- **Frontend:** Svelte `5` (Runes: `$state`, `$derived`, `$effect`, `$props`), TypeScript `5.8+`, Tailwind CSS `v4`, Vite `6`, `@lucide/svelte` icons, Vitest + jsdom for component/unit tests.
- **Single-Binary Delivery:** Compiled static assets (`web/frontend/dist`) are embedded into the Go binary via `//go:embed` (`web/assets.go`) with proper `Cache-Control` headers and SPA fallback.

### 4.2 Visual & Interaction Language
Inspired by `seki` and `opsctl`:
- **Shell Layout:** Persistent compact left `Sidebar` (brand header with `OkuriLogo.svelte` + navigation groups: *Dashboard*, *Consignments*, *Packing & Labels*, *Carrier Bridge*, *Master Data*, *Forwarder Routing*, *PrefCalc BOM*, *Reports*, *Audit*) + top action bar (company selector, global `Cmd/Ctrl+K` `CommandPalette`, **Theme Toggle**, and user identity badge).
- **Operational Density:** Crisp `DataTable` with column sorting, `MultiFilterPicker`, keyboard row navigation, inline `StatusBadge` pills, and non-blocking right-hand `DetailPane` / slide-over drawers (minimizing full-page reloads and modal fatigue).
- **Real-Time Feedback:** Live SSE connection indicator + toast/drawer updates when carrier label PDFs or daily closings complete.

### 4.3 Dual Theme Support (Dark Mode + Light Mode)
Unlike `seki`'s dark-only default, `okuri` must treat **Dark Mode and Light Mode as first-class citizens** via semantic CSS custom properties in `app.css` toggled via `<html data-theme="dark|light">` (with `"system"` default honoring `prefers-color-scheme` and persisted in `localStorage`):

| Semantic Token | Dark Mode (`data-theme="dark"`) | Light Mode (`data-theme="light"`) |
|---|---|---|
| `--bg-canvas` | `#020617` (`slate-950`) | `#f8fafc` (`slate-50`) |
| `--bg-main` | `#0f172a` (`slate-900`) | `#ffffff` (`white`) |
| `--bg-card` | `#1e293b` (`slate-800`) | `#f1f5f9` (`slate-100`) |
| `--border-color` | `#334155` (`slate-700`) | `#cbd5e1` (`slate-300`) |
| `--accent` | `#38bdf8` (`sky-400`) | `#0284c7` (`sky-600`) |
| `--text-main` | `#f8fafc` (`slate-50`) | `#0f172a` (`slate-900`) |
| `--text-muted` | `#94a3b8` (`slate-400`) | `#475569` (`slate-600`) |
| `color-scheme` | `dark` | `light` |

### 4.4 Brand Logo (`docs/logo.svg` → `OkuriLogo.svelte` & `favicon.svg`)
`okuri`'s logo ([docs/logo.svg](./logo.svg)) is a direct visual sibling of `seki`'s `64x64` shield badge: same deep slate gradient (`#0f172a` → `#1e293b`) and sky-blue gradient border (`#7dd3fc` → `#38bdf8` → `#0284c7`), rendered as an **isometric 3D shipping box** with luminous sky-blue packing tape and stylized waybill lines on the left face. It maintains high contrast on both dark and light backgrounds.

---

## 5. Repository & Package Structure

```text
okuri/
├── .golangci.yml              # Strict lint config aligned with meta-requirements
├── Makefile                   # build, test, lint, frontend-build, check-all
├── go.mod / go.sum
├── cmd/
│   └── okuri/
│       └── main.go            # Cobra CLI: serve, healthcheck, verify-db, migrate (init|sync|verify|cutover|backup), version
├── config/
│   ├── config.go              # YAML + env config (storage mode: mssql|mssql+sync|sqlite), strict validation
│   └── config_test.go
├── auth/
│   ├── auth.go                # Role, Identity, context helpers, constant sentinel errors
│   ├── oidc.go                # Entra ID OIDC + PKCE + JWKS cache (singleflight)
│   ├── spnego.go              # Kerberos HTTP Negotiate via adkit/gokrb5
│   ├── session.go             # Bounded session store + CSRF + idle/absolute eviction
│   └── *_test.go
├── db/
│   ├── dialect.go             # Dialect abstraction (MSSQL vs SQLite placeholders, pagination, rowversion, types)
│   ├── mssql.go               # go-mssqldb + Kerberos/GSSAPI + mandatory TLS + pool tuning
│   ├── sqlite.go              # modernc.org/sqlite (pure Go, WAL, split reader/writer pools, hot VACUUM INTO)
│   ├── tx.go                  # Context-aware transaction helper with rollback-on-panic/err
│   └── health.go              # Ping & readiness checks for active backend(s)
├── migrate/
│   ├── schema.go              # Full MSSQL sys.* catalog introspection -> lossless SQLite DDL + _okuri_schema_meta
│   ├── sync.go                # Resumable bulk snapshot + incremental xRowVersion/timestamp delta sync (ALL tables)
│   ├── verify.go              # Streaming per-table row-count & SHA-256 canonical checksum verification
│   ├── cutover.go             # Read-only drain, final delta, verify, pre-cutover backup, atomic mode switch
│   └── *_test.go              # Dialect DDL, incremental delta, resumability, and checksum conformity tests
├── domain/
│   ├── errors.go              # Constant sentinel errors (ErrNotFound, ErrConflict, ErrValidation)
│   ├── money.go               # Fixed-point decimal (int64 scaled) for weights, qty, prices
│   ├── consignment.go         # Consignment, DocumentItem, SerialNumber, Packing, PackingData
│   ├── masterdata.go          # Address, Part, CommodityCode, ForwarderRouting, ZoneCost
│   └── prefcalc.go            # PrefPart, BOMLine, OriginRollup
├── store/
│   ├── consignment_store.go   # Parameterized SQL for dConsignment, dConsignmentLog, dDocumentItem*
│   ├── packing_store.go       # Parameterized SQL for dPacking, dPackingData
│   ├── masterdata_store.go    # Parameterized SQL for bAddress, bPart, bCommodityCodeSOVA, bForwarder*
│   ├── prefcalc_store.go      # Parameterized SQL for pPart, pBOM
│   └── *_test.go              # SQL contract tests + mock/integration suite
├── dispatch/
│   ├── service.go             # Business rules, state machine, optimistic locking, audit logging
│   └── service_test.go
├── carrierbridge/
│   ├── provider.go            # CarrierProvider interface, domain request/response DTOs, command constants
│   ├── soap_adapter.go        # Mode A: SOAP 1.1 workflow-executor client + OUTG/RESP archive + os.Root PDF reader
│   ├── dhl.go                 # Mode B: Native DHL REST Ship/Manifest provider
│   ├── fedex.go               # Mode B: Native FedEx REST Ship/Manifest provider
│   ├── ups.go                 # Mode B: Native UPS REST Ship/Manifest provider
│   ├── queue.go               # Bounded worker pool, retry/backoff, backpressure, SSE notifications
│   └── *_test.go
├── prefcalc/
│   ├── engine.go              # Deterministic BOM rollup & preference threshold evaluation
│   └── engine_test.go
├── reports/
│   ├── pdf.go                 # Pure-Go PDF generation via github.com/otuschhoff/csspdf (HTML + CSS + Flow)
│   ├── templates/             # Embedded csspdf HTML/CSS/Flow assets for delivery note, packing list, invoice, BOM
│   ├── xlsx.go                # Excelize .xlsx export with streaming writer
│   ├── ipp.go                 # Optional IPP/CUPS label & document printing
│   └── *_test.go
├── audit/
│   ├── logger.go              # Structured slog JSON audit stream + dConsignmentLog bridge
│   └── logger_test.go
├── web/
│   ├── server.go              # HTTP server, panic-recovery middleware, security headers, read-only drain hook, SSE hub
│   ├── assets.go              # //go:embed frontend/dist
│   ├── api_consignments.go    # REST handlers for consignments, items, serials, packing
│   ├── api_masterdata.go      # REST handlers for addresses, parts, routing, zone costs
│   ├── api_carrier.go         # REST handlers for label requests, daily closings, PDF download
│   ├── api_prefcalc.go        # REST handlers for pPart, pBOM, rollup calculation
│   ├── api_migrate.go         # RoleAdmin REST handlers for sync status, verify, cutover, backup, archive export
│   ├── api_sse.go             # Bounded per-client SSE broadcaster
│   ├── *_test.go
│   └── frontend/              # Svelte 5 + Tailwind v4 + Vite 6 SPA (Dark + Light mode)
│       ├── public/favicon.svg
│       └── src/
│           ├── app.css
│           ├── App.svelte
│           └── lib/
│               ├── theme.svelte.ts
│               ├── api.ts
│               └── components/
│                   ├── OkuriLogo.svelte
│                   ├── Sidebar.svelte
│                   ├── CommandPalette.svelte
│                   ├── DataTable.svelte
│                   ├── MultiFilterPicker.svelte
│                   ├── DetailPane.svelte
│                   ├── StatusBadge.svelte
│                   ├── LoginView.svelte
│                   ├── DashboardView.svelte
│                   ├── ConsignmentsView.svelte
│                   ├── PackingView.svelte
│                   ├── CarrierBridgeView.svelte
│                   ├── MasterDataView.svelte
│                   ├── RoutingView.svelte
│                   ├── PrefCalcView.svelte
│                   ├── MigrationView.svelte
│                   └── AuditView.svelte
└── docs/
    ├── design-spec.md
    ├── logo.svg
    └── logo.png
```

---

## 6. Legacy Database Compatibility Contract

`okuri` reads and writes the existing SQL Server dispatch schema without breaking legacy triggers (`1,177` triggers exist in the schema) or existing column constraints:

| Legacy Table | Key Columns Used by `okuri` | Concurrency & Audit Columns |
|---|---|---|
| `dConsignment` | `idConsignment` (PK), `xidConsignment` (GUID), `sCompany`, `nConsignmentNumber`, `dConsignmentDate`, `sState`, `idMainDocument`, `sGRCustomerVATNumber`, `xidGRCustomerAddress`, `sDestinationCountry`, `sTradeType`, `sTradeCountry`, `nDocuments` | `xsInsertUser`, `xdInsertTime`, `xbChanged`, `xsChangeUser`, `xdChangeTime`, `xRowVersion` |
| `dConsignmentLog` | `idConsignmentLog` (PK), `idConsignment` (FK), `dDate`, `nActionType`, `sInfo`, `sAdditionalInfo`, `sUser` | `xsInsertUser`, `xRowVersion` |
| `dDocumentItem` | `xidDocumentItem` (GUID), `idDocumentItem` (PK), `sCompany`, `idDocument`, `fItemNumber`, `bDocumentItemOk`, `sPart`, `sPartDescription1..4`, `nPartType`, `fQuantity`, `sQuantityUnit`, `fSplitQuantity` | Standard audit + `xRowVersion` |
| `dDocumentItemSerialNumber` | `xidDocumentItemSerialNumber` (GUID), `xidDocumentItem` (FK), `sSerialNumber`, `sSerialNumberII`, `sDescription`, `bCIP` | Standard audit + `xRowVersion` |
| `dPacking` | `xidPacking` (GUID), `sCompany`, `xidOwner`, `xidParent`, `nLevel`, `sPacking`, `nNumeration`, `bPart`, `fQuantity`, `nCount`, `fGrossWeight`, `sQuantityUnit`, `sDescription` | Standard audit + `xRowVersion` |
| `dPackingData` | `nIdentification` (PK), `xidPackingData` (GUID), `xidPacking` (FK), `sNVE`, `sLabel`, `sTrackingNumber`, `nNumeration` | Standard audit + `xRowVersion` |
| `bAddress` | `idAddress` (PK), `xidAddress` (GUID), `xidOwner`, `sType`, `nOrder`, `sCompany`, `sOwnerId`, `sFirstName`, `sName1..3`, `sStreet1..2`, `sHouseNumber`, `sZip`, `sCity` | Standard audit + `xRowVersion` |
| `bPart` | `idPart` (PK), `sCompany`, `sPart`, `sMatchCode`, `sSelection`, `sDescription1..4`, `nPartType`, `sQuantityUnit`, `fWeight`, `fCapacity`, `fCapacityWeight`, `sCommodityCode` | Standard audit + `xRowVersion` |
| `bCommodityCodeSOVA` | `xidCommodityCodeSOVA` (GUID), `dValidFrom`, `dValidTo`, `sCommodityCode`, `sDutyUnit`, `sIdentification` | Standard audit + `xRowVersion` |
| `bForwarderRouting` | `xidForwarderRouting` (GUID), `sCompany`, `sForwarder`, `dValidFrom`, `dValidTo`, `sCountry`, `sCountryISO`, `sZipFrom`, `sZipTo`, `sRoutingNumber`, `sIATACode`, `nTourNumber`, `nRegionCode`, `sAbbreviation`, `sDescription` | Standard audit + `xRowVersion` |
| `bForwarderZoneCost` | `idForwarderZoneCost` (PK), `idForwarderZone`, `sServiceType`, `fValueFrom`, `fValueTo`, `fDistanceFrom`, `fDistanceTo`, `fPrice`, `fPriceAdd`, `fValueAdd` | Standard audit + `xRowVersion` |
| `pPart` | `idPart` (PK), `idOwner`, `nOwnerTableId`, `sCompany`, `sPart`, `sDescription1..4`, `sSelection`, `sMatchCode`, `sCommodityCode`, `sQuantityUnit` | Standard audit + `xRowVersion` |
| `pBOM` | `idBOM` (PK), `idOwner`, `nOwnerTableId`, `sCompany`, `sSupplier`, `sSupplierPart`, `sCommodityCode`, `fDemandQty`, `fUnitPrice`, `sQuantityUnit` | Standard audit + `xRowVersion` |

**Mandatory SQL Rules:**
1. **100% parameterized queries** (`@p1`, `@p2`, ...) — zero string concatenation for values; allow-listed column maps for dynamic `ORDER BY`.
2. **Never `SELECT *`** — explicitly project only the columns required by the struct so wide tables (`dConsignment` has 244 columns; `dDocumentItem` has 142) do not waste network I/O or memory.
3. **Explicit transactions** for multi-table mutations (e.g., consignment state transition + `dConsignmentLog` insert; packing update + `dPackingData` tracking write).

---

## 7. Code Quality & Engineering Meta-Requirements

Every commit and every LLM-executed implementation phase **must** satisfy the following engineering standards (enforced via `.golangci.yml`, `go test -race ./...`, and code review):

1. **Code Quality & Maintainability:**
   - Write clear, idiomatic, flat Go (early returns, minimal nesting, explicit interfaces defined at the consumer side).
   - **Avoid trivial low-value wrapper functions:** Do not extract 1–3 line helpers that merely rename a standard-library call or obscure control flow; extract a function only when it encapsulates a real domain invariant, non-trivial logic, or genuinely reused behavior.
   - **Recommend improvements proactively:** When implementing against legacy schema quirks (e.g., nullable `char` padding, missing foreign keys, composite `idOwner`+`nOwnerTableId` patterns), document concrete schema/architecture improvement proposals in `docs/improvements.md` without silently breaking backward compatibility.
2. **Conformity (Spec, Standards & Protocol):**
   - Cross-check all SQL column types/nullability, XML carrier-bridge schemas, OIDC/SPNEGO RFC compliance (RFC 6749/7636/4559), HTTP status codes, and REST DTO contracts with automated conformity tests.
3. **Separation of Concerns:**
   - Strict unidirectional dependencies: `web` → `dispatch`/`carrierbridge`/`prefcalc`/`reports` → `store` → `db` + `domain`.
   - `domain` has **zero** external/framework imports; `store` contains **no** HTTP logic; `web` contains **no** raw SQL.
4. **Error Handling & Panic Safety:**
   - Wrap errors with `%w` and domain context; use typed constant sentinel errors (`type domainError string`) compatible with `gochecknoglobals`.
   - **Proactive & graceful panic handling:** Prevent nil-pointer/index/type-assertion panics through defensive checks, **and** install structured `recover()` boundaries at every HTTP handler middleware, every background goroutine (`carrierbridge`, `jobs`, `SSE`), and inside `db.WithTx` (ensuring rollback on panic before logging stack trace and returning `HTTP 500` without crashing the process).
5. **Eliminate Code Duplication:**
   - Share common pagination, filter parsing, JSON error encoding, audit-column stamping, and optimistic-concurrency checks cleanly — without over-abstracting into brittle generic frameworks.
6. **Formatting & Static Analysis:**
   - `gofmt` / `goimports` clean, zero `golangci-lint` warnings (`errcheck`, `govet`, `staticcheck`, `gosec`, `bodyclose`, `contextcheck`, `nilerr`, `gocritic`, `revive`, `gochecknoglobals`, `mnd` for magic numbers), and `svelte-check` + TypeScript strict mode (`strict: true`) with zero errors.
7. **Pragmatic Heap Memory Allocation:**
   - **Do not overdo micro-optimizations** that hurt readability.
   - Pre-size slices/maps when the bound is known (`make([]T, 0, limit)`), stream large exports (`excelize.StreamWriter`, `io.Writer` PDFs) instead of buffering unbounded blobs in RAM, and reuse buffers (`sync.Pool`) only on proven hot paths.
   - **Use the heap intentionally** when a value is too large to copy cheaply (e.g., wide consignment/document structs, large PDF/XML buffers) or must outlive the stack frame that created it; pass small immutable value types (`Identity`, `Role`, `Decimal`, small filter structs) by value.
8. **Scalability & Concurrency Discipline (Coalescing, Caching, Queueing, Pooling):**
   - **Coalescing:** Use `golang.org/x/sync/singleflight` for OIDC JWKS refresh, Kerberos group lookups, and hot read-only master-data lookups (`bCommodityCodeSOVA`, `bForwarderRouting`) to prevent cache stampedes.
   - **Caching:** Bounded, TTL-evicted caches for static/slow-moving reference tables (`bForwarderRouting`, `bForwarderZoneCost`, `bCommodityCodeSOVA`) with explicit invalidation on admin writes.
   - **Queueing:** Bounded worker pool + channel queue for `carrierbridge` XML submissions and IPP print jobs with backpressure (`HTTP 429`/`503` when full — never unbounded goroutine spawning).
   - **Pooling:** Explicitly configured `sql.DB` pool (`SetMaxOpenConns`, `SetMaxIdleConns`, `SetConnMaxLifetime`, `SetConnMaxIdleTime`) and shared `http.Transport` for OIDC/IPP clients.
9. **Context Control:**
   - Thread `context.Context` as the first parameter of every DB, network, filesystem-bridge, and job operation.
   - Enforce explicit per-operation timeouts (DB queries, carrier XML wait, OIDC JWKS fetch, IPP print) and graceful `SIGINT`/`SIGTERM` shutdown draining active HTTP requests, carrier workers, and DB pools cleanly.
10. **Zero Magic Numbers / Strings:**
    - Define named constants for all timeouts, buffer/page limits, SQL column width limits, HTTP header names, consignment states, action type codes (`nActionType`), and file extensions.
11. **Security Hardening:**
    - Strict Content-Security-Policy, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, CSRF protection, strict `http.MaxBytesReader` body limits, path-traversal prevention (`filepath.Clean` + `filepath.Rel` / `os.Root`) on all carrier-bridge XML/PDF paths, and log sanitization (zero tokens/keytab data/PII leaks).

---

## 8. LLM-Executable Implementation Phases

### Execution Protocol for LLM Agents
- Execute phases **strictly in order (`Phase 0` → `Phase 9`)**. Do not start phase `N+1` until phase `N`'s `Verify` command exits `0`.
- Keep every phase's diff focused on its listed packages; never introduce circular imports (`web` → services → `store` → `db` + `domain`).
- Note on Go tooling: `-race` requires CGO, whereas pure-Go static portability requires `CGO_ENABLED=0`. Run `go test -race ./...` and `CGO_ENABLED=0 go build ./cmd/okuri` as **separate** checks.
- Record any legacy-schema improvement recommendations discovered during implementation in `docs/improvements.md` without breaking compatibility.

---

### Phase 0: Repository Scaffold, Linting & Core Domain
- **Depends On:** None
- **Goal:** Establish Go module, strict `.golangci.yml`, `Makefile`, `config` (supporting `mssql`, `mssql+sync`, `sqlite`), and zero-dependency `domain` package.
- **Files:** `go.mod`, `.golangci.yml`, `Makefile`, `cmd/okuri/main.go`, `config/config.go`, `domain/{errors,money,consignment,masterdata,prefcalc}.go` + unit tests.
- **Acceptance Criteria:** Config validates required TLS/Kerberos/OIDC/SQLite settings and rejects insecure combinations (e.g., `TrustServerCertificate=true` in prod, missing auth provider); fixed-point decimal arithmetic passes rounding/overflow tests.
- **Verify:** `go test -race ./... && golangci-lint run && CGO_ENABLED=0 go build ./cmd/okuri`

### Phase 1: Auth (`auth`), Dual DB Runtime (`db`) & Structured Audit (`audit`)
- **Depends On:** Phase 0
- **Goal:** Implement Entra ID OIDC (PKCE + `singleflight` JWKS), SPNEGO/GSSAPI (`adkit`/`gokrb5`), bounded session store + CSRF, RBAC middleware, **both** database runtimes (`db/dialect.go`, Kerberos/TLS `db/mssql.go`, pure-Go `modernc.org/sqlite` `db/sqlite.go` with WAL + split reader/writer pools + `VACUUM INTO` hot backups), panic-safe `db/tx.go`, and `audit/logger.go`.
- **Files:** `auth/{auth,oidc,spnego,session}.go`, `db/{dialect,mssql,sqlite,tx,health}.go`, `audit/logger.go` + full unit tests (mock JWKS, mock SPNEGO, session TTL/eviction, real in-memory SQLite transaction & panic-rollback tests).
- **Acceptance Criteria:** Unauthenticated requests return `401` (`WWW-Authenticate: Negotiate` when SPNEGO enabled); insufficient roles return `403`; zero local password paths exist; both dialects pass identical `WithTx` commit/rollback/panic tests.
- **Verify:** `go test -race ./auth/... ./db/... ./audit/... && golangci-lint run && CGO_ENABLED=0 go build ./cmd/okuri`

### Phase 2: Dual-Dialect SQL Store Adapters (`store`)
- **Depends On:** Phase 1
- **Goal:** Implement parameterized, explicit-column SQL repositories for all 13 active legacy tables using `db/dialect.go` so the exact same repository suite passes on **both** `sqlite` (run automatically in CI) and `mssql` (optional integration tag).
- **Files:** `store/{consignment_store,packing_store,masterdata_store,prefcalc_store}.go` + shared cross-backend contract tests.
- **Acceptance Criteria:** Zero `SELECT *`; allow-listed `ORDER BY` maps; `ErrConflict` returned on stale `xRowVersion` on both MSSQL and SQLite; `xs*`/`xd*` audit columns stamped on every write; bounded pagination enforced.
- **Verify:** `go test -race ./store/... && golangci-lint run`

### Phase 3: Dispatch Service, Routing Cache & PrefCalc Engine (`dispatch`, `prefcalc`)
- **Depends On:** Phase 2
- **Goal:** Implement consignment state machine, bulk serial-number validation, hierarchical packing tree invariants, TTL-cached + `singleflight`-coalesced forwarder routing & zone-cost resolution (with write-through invalidation), and deterministic fixed-point BOM origin/value rollup.
- **Files:** `dispatch/service.go`, `prefcalc/engine.go` + table-driven unit tests against in-memory SQLite store.
- **Acceptance Criteria:** Every state change atomically writes `dConsignmentLog` inside `db.WithTx`; routing cache invalidates on admin updates; BOM rollup uses fixed-point math only.
- **Verify:** `go test -race ./dispatch/... ./prefcalc/... && golangci-lint run`

### Phase 4: Full-Schema Online MSSQL → SQLite Migration & Cutover Engine (`migrate`)
- **Depends On:** Phase 2
- **Goal:** Implement zero-data-loss introspection and online sync of **all** source SQL Server user tables (active and unused/dormant) into local pure-Go SQLite: resumable bulk copy (`_okuri_sync_state`), incremental `xRowVersion`/timestamp delta sync, streaming SHA-256 verification, controlled read-only drain & cutover (`okuri migrate init|sync|verify|cutover|backup`), and read-only archive table export.
- **Files:** `migrate/{schema,sync,verify,cutover}.go` + unit/integration tests (DDL translation for all MSSQL types including `uniqueidentifier`, `decimal`, `rowversion`, `varbinary(max)`; chunked BLOB streaming; checkpoint resume; delta upserts; checksum mismatch rejection).
- **Acceptance Criteria:** 100% of source user tables (active + dormant) are copied with lossless type metadata in `_okuri_schema_meta`; cutover refuses to switch on any row-count or checksum mismatch; `okuri` runs cleanly in pure `sqlite` mode with MSSQL unreachable.
- **Verify:** `go test -race ./migrate/... && golangci-lint run && CGO_ENABLED=0 go build ./cmd/okuri`

### Phase 5: Carrier Bridge Core, Mode A SOAP Adapter & Job Scheduler (`carrierbridge`, `jobs`)
- **Depends On:** Phase 3
- **Goal:** Implement `CarrierProvider` interface, decoupled `EventSink` callback (no `web` import), bounded worker queue with retry/backoff/backpressure, **Mode A** SOAP 1.1 workflow-executor adapter (`Label:Store`, `Label:Retry`, `Label:Reprint`, `Label:Status`, `Label:Storno`, `DailyClosing:Flag`, `DailyClosing:Full`, `DailyClosing:EdiStatus`) with `OUTG`/`RESP` audit archiving and `os.Root` PDF pickup, plus in-process context-controlled `jobs` scheduler (SQLite WAL checkpoint, `VACUUM INTO` hot backup, temp cleanup).
- **Files:** `carrierbridge/{provider,soap_adapter,queue}.go`, `jobs/scheduler.go` + mock SOAP HTTP server tests (timeouts, retries, backpressure, path-traversal rejection, worker panic recovery).
- **Acceptance Criteria:** Bounded concurrency; graceful shutdown drains in-flight jobs; worker panics are recovered cleanly; `os.Root` blocks all path escapes.
- **Verify:** `go test -race ./carrierbridge/... ./jobs/... && golangci-lint run`

### Phase 6: Native Carrier REST Providers — Mode B (`carrierbridge/{dhl,fedex,ups}`)
- **Depends On:** Phase 5
- **Goal:** Implement native Go REST `CarrierProvider` adapters for **DHL**, **FedEx**, and **UPS** (OAuth2 token caching via `singleflight`, shipment creation returning carrier-certified label PDFs, cancellation, status, and daily closing/manifest) so the legacy external carrier service can be retired via config switch alone.
- **Files:** `carrierbridge/{dhl,fedex,ups}.go` + `httptest` contract tests for each carrier API (auth refresh, rate-limit `429` handling, PDF decoding, error mapping).
- **Acceptance Criteria:** Switching from Mode A to Mode B requires configuration change only; zero carrier secrets ever logged.
- **Verify:** `go test -race ./carrierbridge/... && golangci-lint run`

### Phase 7: Pure-Go Shipping PDF Reports (`csspdf`), Excel Export & IPP Printing (`reports`)
- **Depends On:** Phase 3
- **Goal:** Implement pure-Go A4 shipping document templates (delivery note, packing list, commercial invoice, consignment manifest, preference BOM summary) using **`github.com/otuschhoff/csspdf`**, streaming `.xlsx` export (`excelize`), and context-bounded IPP printing.
- **Files:** `reports/{pdf,xlsx,ipp}.go`, `reports/templates/*.{html,css,json}` + golden PDF/XLSX tests.
- **Acceptance Criteria:** Single static binary (`CGO_ENABLED=0`) with zero browser dependencies; large `.xlsx` exports stream with flat heap; all template inputs safely escaped.
- **Verify:** `go test -race ./reports/... && golangci-lint run && CGO_ENABLED=0 go build ./cmd/okuri`

### Phase 8: HTTP Server, REST API & SSE Hub (`web/*.go`)
- **Depends On:** Phases 4, 5, 7
- **Goal:** Wire all REST endpoints (`api_consignments`, `api_masterdata`, `api_carrier`, `api_prefcalc`, `api_migrate`), bounded per-client SSE hub (`api_sse.go`, connected to `carrierbridge` `EventSink`), panic-recovery & security-header middleware, CSRF protection, `http.MaxBytesReader`, and graceful read-only drain hook for `migrate/cutover`.
- **Files:** `web/{server,assets,api_consignments,api_masterdata,api_carrier,api_prefcalc,api_migrate,api_sse}.go` + `httptest` suite covering RBAC (`Viewer`/`Operator`/`Admin`), `409` optimistic-lock conflicts, CSRF rejection, and panic recovery (`500` without crash).
- **Acceptance Criteria:** Every state-changing endpoint enforces RBAC + CSRF; read-only drain mode cleanly rejects mutations with `503` during cutover; SSE hub drops slow consumers without blocking workers.
- **Verify:** `go test -race ./web/... && golangci-lint run`

### Phase 9: Embedded Svelte 5 Web UI (Dark + Light Mode) & Final Hardening (`web/frontend`, `docs/improvements.md`)
- **Depends On:** Phase 8
- **Goal:** Build the Svelte 5 + Tailwind v4 SPA (`OkuriLogo.svelte` from `docs/logo.svg`, `Sidebar`, `CommandPalette`, `DataTable`, `MultiFilterPicker`, `DetailPane`, dark/light/system theme toggle, and all operational views including `MigrationView.svelte` for sync status, checksum verification, cutover, and dormant-table archive export), embed via `//go:embed`, run fuzz/conformity/security checks, add systemd/Windows-service deployment manifests, and document recommended schema upgrades in `docs/improvements.md`.
- **Files:** `web/frontend/**`, `deploy/**`, `docs/improvements.md`.
- **Acceptance Criteria:** Dark and light modes both pass visual & contrast QA; `svelte-check`, Vitest, `go test -race ./...`, `golangci-lint run`, and `CGO_ENABLED=0 go build ./cmd/okuri` all pass with zero warnings; clean-room grep returns zero violations.
- **Verify:** `cd web/frontend && npm run check && npm test && npm run build && cd ../.. && go test -race ./... && golangci-lint run && CGO_ENABLED=0 go build ./cmd/okuri`
