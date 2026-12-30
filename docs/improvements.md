# Legacy Schema Improvement Recommendations

`okuri` preserves 100% compatibility with the existing legacy shipping database schema during initial rollout and online migration (`mssql` → `mssql+sync` → `sqlite`). Once all legacy desktop clients are decommissioned and `okuri` is the sole writer on SQLite (or a modernized SQL backend), the following targeted schema improvements are recommended:

## 1. Normalize Consignment State & Audit Columns
- **Current state:** `dConsignment.State` stores single-character codes (`O`, `R`, `S`, `C`, `X`) without a database-level `CHECK` constraint, and `dConsignmentLog` uses numeric `ActionType` codes without a lookup constraint.
- **Recommendation:** Add explicit `CHECK (State IN ('O','R','S','C','X'))` constraints and index `(Company, State, ConsignmentDate DESC)` to speed up operational queue queries.

## 2. Enforce Foreign Keys & Unique Business Keys
- **Current state:** Relationships between `dConsignment`, `dDocumentItem`, `dDocumentItemSerial`, and `dPacking` rely on application logic rather than enforced foreign keys; duplicate serial numbers are prevented only by service-layer checks.
- **Recommendation:** Add `FOREIGN KEY (ConsignmentId) REFERENCES dConsignment(Id)` constraints with covering indexes and a partial unique index on active serial assignments `(DocumentItemId, SerialNumber)`.

## 3. Replace Legacy `TIMESTAMP`/`ROWVERSION` Binary Counters on Pure SQLite
- **Current state:** SQL Server `xRowVersion` (`rowversion`) columns are preserved as `BLOB` during online migration so incremental delta sync remains lossless.
- **Recommendation:** After cutover to pure SQLite, introduce an integer `version` column updated via `UPDATE ... SET version = version + 1 WHERE id = ? AND version = ?` for native optimistic concurrency control.

## 4. Retire Dormant Archive Tables to Cold Storage
- **Current state:** All dormant legacy tables are replicated losslessly into SQLite and remain exportable via `GET /api/migrate/tables/{name}/export.csv`.
- **Recommendation:** After statutory retention verification, export dormant tables to signed, compressed Parquet/CSV archives in cold object storage and drop unused tables from the live operational SQLite database to reduce hot-backup (`VACUUM INTO`) size and time.

## 5. Structured Carrier Dispatch Tracking Table
- **Current state:** Carrier bridge events and tracking numbers are recorded in the operational event stream and `dConsignmentLog`.
- **Recommendation:** Add a dedicated `okuri_carrier_shipments` table keyed by `(consignment_id, carrier, job_id)` storing tracking number, service code, label SHA-256, and cancellation timestamp with idempotency keys.

## 6. Fixed-Point Monetary & Weight Storage
- **Current state:** Legacy columns mix `DECIMAL`/`FLOAT` representations across `dDocumentItem`, `bForwarderZoneCost`, and `pPart`.
- **Recommendation:** Standardize on scaled 64-bit integer columns (`*_micros` at 10^-6 scale) matching `domain.Decimal`, eliminating floating-point drift across customs preference rollups and freight cost calculations.
