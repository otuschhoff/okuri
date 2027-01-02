# Shipping, Packing & Carrier Dispatch User Guide

This guide explains the day-to-day operational workflow in **okuri** — from creating a shipment and packing physical parcels to selecting a carrier service, booking shipping labels, running end-of-day closings, and tracking parcels automatically through delivery.

---

## End-to-End Workflow Overview

```mermaid
flowchart LR
    A[1. Create Shipment\nRecipient, Items, Incoterm] --> B[2. Pick & Pack\nBoxes, Dimensions, Scale Weight]
    B --> C[3. Check Rates & Select\nBillable Weight, Carrier, Service]
    C --> D[4. Book & Print\nLabel PDF, Tracking ID, Customs ETD]
    D --> E[5. End-of-Day Closing\nHandover Manifest & Pickup]
    E --> F[6. Automatic Tracking\nIn Transit → Delivered]
```

| Stage | Performed By | Primary Screen in okuri | Status After Step |
|---|---|---|---|
| **1. Create Shipment** | ERP import or Agent | **Shipments** | `Open` |
| **2. Pick & Pack** | Warehouse / Agent | **Shipments** & **Packing** | `Open` / `Released` |
| **3. Rate-Shop & Select** | Agent (assisted by okuri) | **Shipments** (Dispatch panel) | `Released` / `Ready` |
| **4. Book Label & Print** | Agent (1-click) → okuri | **Shipments** / **Carrier Dispatch** | `Ready` (label & tracking stored) |
| **5. End-of-Day Closing** | Agent (1-click per carrier) | **Carrier Dispatch** | `Shipped` / `Exported` |
| **6. Tracking to Delivery** | Automatic (okuri scheduler) | **Tracking IDs** & **Shipments** | `Delivered` |

---

## Step 1 — Create or Open the Shipment

A shipment starts with its commercial and address master data:
- **Recipient & Destination:** Verified street, postal code, city, country (ISO2), and VAT/EORI identifiers where applicable.
- **Line Items:** Part numbers, descriptions, quantities, HS/commodity codes, unit values, and country of origin.
- **Commercial Reference:** Incoterm (such as `DAP`, `FCA`, `DDP`), currency, customer Purchase Order reference, and contact person.

> **Tip:** Click any **Incoterm** badge in the Shipment view to see who pays freight, export clearance, and import duties.

---

## Step 2 — Pick & Pack Physical Handling Units (Before Final Rating)

In real-world parcel and express shipping, **physical packing happens before final rating and label booking**:

1. **Pack items into physical containers** (cartons, ESD boxes, padded pouches, envelopes, or pallets).
2. **Record actual gross weight and box dimensions (`L × W × H` in mm)** per handling unit.
3. **Why before rating?** Express carriers price each parcel on **billable weight**:

   > **Volumetric Weight (kg)** = `(L × W × H in cm) ÷ 5,000`
   > **Billable Weight (kg)** = `max(Actual Gross Weight, Volumetric Weight)`

   - Fragile or anti-static (ESD) electronics often ship in protective boxes whose **volumetric weight exceeds actual scale weight**.
   - Multi-piece shipments (for example, 11 cartons on one shipment) are rated per handling unit, not as a single hypothetical cube.
   - Product catalog weights are useful for *rough pre-packing estimates*, while scale weight + real box dimensions produce accurate carrier quotes.

4. **Review & print packing documents:** Preview the **Delivery Note**, **Packing List**, and (for non-EU exports) **Commercial Invoice** directly from the Shipment's **Documents** table. Draft shipments render dynamically on the fly; once dispatched, okuri freezes and stores an immutable PDF copy permanently.
   - **Delivery Note (*Lieferschein*):** Follows DIN 5008 / European receiving-dock conventions — includes your letterhead and vector logo, **Ship To** address with full country name, **Document Reference** (Delivery Note #, Customer PO, Consignment #, Contact), thousands-grouped item quantities with a **Total** summary row, conditional **Serial Numbers** column (automatically hidden when no item carries serials), logistics summary (Carrier, Incoterm, Handling Units, Weights, Tracking #), a **Proof of Receipt** signature box, and a bottom-pinned § 35a GmbHG statutory footer (bank details omitted on non-financial documents). Multi-page delivery notes automatically add a continuation header and `Page X of Y` counter.
   - **Commercial Invoice & Legacy Immutability:** Any legacy invoice already archived in the ERP database (`InvoiceDoc`) is preserved verbatim and served read-only (`Legacy Archive · Immutable`) — okuri blocks overwriting or parallel e-invoice generation (`409 Conflict`) to preserve GoBD audit compliance. For newly generated invoices, okuri emits a single authoritative **ZUGFeRD PDF/A-3 (EN 16931)** hybrid document embedding `factur-x.xml` (no parallel conflicting XML formats are offered in the UI, preventing duplicate-invoice risk under § 14 UStG).

---

## Step 3 — Check Rates & Choose Carrier / Service

Inside the **Shipment** detail drawer, open **Carrier Rates & Dispatch** to compare service options based on the shipment's destination, actual packed handling units, billable weight, and Incoterm.

### How okuri sources recommendations (4 tiers)

1. **Live Carrier Contract Rates (`Live Rate`)**
   When direct carrier rating APIs are configured, okuri queries DHL Express, FedEx, and UPS in real time with your exact account contract, current monthly fuel surcharges, remote-area fees, optional live shipment insurance, and committed delivery date.
2. **Static Freight Rate Cards (`Rate Card`)**
   For freight forwarders and LTL/pallet carriers that publish annual zone-and-weight tariffs, okuri resolves the matching zone and price from the forwarder routing matrix (**Forwarders & Routing**).
3. **Published Carrier List Rates (`List Rate`)**
   For carriers whose live rating API is not yet enabled (for example FedEx or UPS prior to live API activation), okuri looks up official published Germany door-to-door list rates stored statically in `okuri.db` (`okuri rates import-list`). The moment live pricing is enabled for a carrier, `Live Rate` quotes automatically supersede its static `List Rate` rows.
4. **Historical Dispatch Benchmarks (`Historical`)**
   When no live, rate-card, or published list rate is available for a route, okuri ranks the carriers and service levels most frequently used on past shipments to the same destination country.

### Selection Criteria, Pickup Default & Physical Parcel Limits

- **Sender Pickup (Default On):** All quotes assume door-to-door pickup at the sender's address (`USE_SCHEDULED_PICKUP` for FedEx, shipper contract pickup for DHL, door-to-door business tables for UPS/FedEx list rates). Drop-off-only services are hidden unless you uncheck **Sender Pickup**.
- **Max Delivery Duration, Customs, Insurance & Tracking:** Use the **Criteria** bar inside **Carrier Rates & Dispatch** to cap transit days, request live shipment insurance (pre-filled from the Commercial Invoice value), override EU/non-EU customs clearance, or require full parcel tracking.
- **Physical Size & Weight Enforcement:** okuri checks every individual parcel (orientation-agnostic) against official carrier parcel limits before recommending a service:
  - **FedEx Parcel:** max **68 kg/piece**, max longest side **274 cm**, max `L + 2W + 2H` **330 cm** (larger/heavier pieces automatically require **FedEx Freight**).
  - **UPS Parcel:** max **70 kg/piece**, max longest side **274 cm**, max `L + 2W + 2H` **400 cm** (larger/heavier pieces require **UPS Freight**).
  - **DHL Express Parcel:** max **70 kg/piece**, max longest side **300 cm**.
  - **Additional Handling / Oversize Surcharges:** Parcels within hard limits but exceeding handling thresholds (e.g. `> 25 kg` / `> 31.5 kg`, longest side `> 100–121 cm`, or `L + girth > 300 cm`) remain visible with a **Surcharge Applies** warning.
- **Pareto & Specialty Pruning:** Specialty non-commercial services (such as `MEDICAL EXPRESS`) and strictly more expensive options that add no faster delivery or time-definite morning guarantee are automatically moved under **Show filtered / dominated options** so the selection list stays focused.

### Practical selection factors beyond price
- **Customer-Paid / `FCA` Shipments:** If the Incoterm is `FCA`, verify whether the recipient requires a specific carrier and customer account number.
- **EU vs. Non-EU Customs:** Non-EU exports require complete HS codes, customs value, origin, and Commercial Invoice data. Express carriers (such as DHL Express Worldwide or FedEx International Priority) include integrated electronic customs clearance.
- **Cutoff Times & Urgency:** Express services (`09:00` / `10:00` / `12:00` / `Priority`) guarantee transit windows when standard ground parcel delivery is too slow.

---

## Step 4 — Book Shipping Label & Print

Once you select a carrier and service:

1. Click **Book Label** directly from the Shipment (or submit a booking from **Carrier Dispatch**).
2. **Asynchronous background booking:** okuri places the request in its bounded dispatch queue so the interface stays responsive while communicating with the carrier.
3. **What okuri stores automatically:**
   - The carrier's **Tracking Number(s)** / NVE linked to the shipment and each handling unit.
   - The **Shipping Label PDF**, archived permanently in the immutable document store with SHA-256 integrity verification.
   - Electronic customs invoice data (for non-EU shipments when supported by the carrier integration).
4. **Physical tasks at the packing bench:**
   - Print and affix the shipping label(s) to each carton.
   - Enclose the Delivery Note / Packing List and attach Commercial Invoice pouches if paper copies are required by the destination country.
   - Stage the parcels in the carrier pickup zone.

---

## Step 5 — End-of-Day Handover & Daily Closing

Before or when the carrier driver arrives for pickup:

1. Open **Carrier Dispatch** and run **Daily Closing** for each carrier that has staged parcels (`DHL Express`, `FedEx`, `UPS`).
2. okuri transmits the end-of-day closing batch to the carrier and archives the **Handover Manifest** and **Closing Summary** permanently.
3. Hand the physical parcels to the driver and obtain pickup confirmation if required.
4. Shipments included in the closing automatically advance to **Shipped / Exported**.

---

## Step 6 — Automatic Status Updates & Exception Handling

You do **not** need to manually mark parcels as Shipped or Delivered after handover:

- **Automatic progression:** okuri's background carrier tracking sync polls carrier milestones and updates each shipment's derived status automatically (`Ready` → `Shipped / Exported` → `Delivered`).
- **Full Audit Trail:** Inside any Shipment, open the **Audit Trail** and toggle **`+ Carrier tracking`** to inspect internal actions interleaved with carrier scan milestones (customs clearance, hub arrival, out for delivery, delivered).
- **When manual action *is* needed (Exceptions):**
  - **Address or customs hold:** Review carrier scan details in **Tracking IDs**, coordinate corrected data or documents with the carrier, and re-print updated paperwork if needed.
  - **Cancellation before pickup:** Open/draft or pre-handover shipments may be cancelled (`Cancelled`) via **Status Transitions**; once a parcel is **Delivered**, cancellation is blocked to protect audit integrity.

---

## Administrator Notes

- **Read-Only Preparation Mode:** While **Read-Only Mode** is enabled in **Settings**, agents can inspect shipments, packing trees, historical benchmarks, archived labels, and PDF previews, while all live outbound carrier bookings and database writes are safely blocked.
- **Carrier Transport Mode (Admin-Only):** Administrators configure whether outbound bookings use **Normal** mode (direct carrier REST APIs), **Legacy** mode (SOAP carrier middleware bridge), or **Disabled** under **Settings → Carrier Dispatch Mode**. This transport choice is intentionally hidden from the daily operator interface.
- **Compliance & Integrity:** Every shipment PDF, carrier shipping label, and daily closing manifest is stored with SHA-256 verification and logged in the append-only GoBD hash-chained audit ledger (**Compliance & Audit**).
