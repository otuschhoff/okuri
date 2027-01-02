package store

import (
	"context"
	"fmt"

	"github.com/otuschhoff/okuri/db"
)

// InitSQLiteSchema creates all 13 active dispatch, packing, master-data, forwarder,
// and preference-calculation tables and indexes on a pure-Go SQLite [db.Handle].
// It is idempotent (CREATE TABLE/INDEX IF NOT EXISTS).
func InitSQLiteSchema(ctx context.Context, h *db.Handle) error {
	if h == nil || h.Writer() == nil {
		return db.ErrNilDB
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS dConsignment (
			idConsignment INTEGER PRIMARY KEY AUTOINCREMENT,
			xidConsignment TEXT NOT NULL UNIQUE,
			sTableId TEXT NOT NULL DEFAULT '',
			sCompany TEXT NOT NULL,
			nConsignmentNumber INTEGER NOT NULL,
			dConsignmentDate TEXT NOT NULL,
			sState TEXT NOT NULL,
			idMainDocument INTEGER NOT NULL DEFAULT 0,
			sGRCustomerVATNumber TEXT NOT NULL DEFAULT '',
			xidGRCustomerAddress TEXT NOT NULL DEFAULT '',
			sDestinationCountry TEXT NOT NULL,
			sTradeType TEXT NOT NULL DEFAULT '',
			sTradeCountry TEXT NOT NULL DEFAULT '',
			sGRSupplierNumber TEXT NOT NULL DEFAULT '',
			sDRSupplierNumber TEXT NOT NULL DEFAULT '',
			nDocuments INTEGER NOT NULL DEFAULT 0,
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_dConsignment_company_num ON dConsignment (sCompany, nConsignmentNumber)`,
		`CREATE INDEX IF NOT EXISTS idx_dConsignment_state_date ON dConsignment (sState, dConsignmentDate)`,

		`CREATE TABLE IF NOT EXISTS dConsignmentLog (
			idConsignmentLog INTEGER PRIMARY KEY AUTOINCREMENT,
			idConsignment INTEGER NOT NULL,
			dDate TEXT NOT NULL,
			nActionType INTEGER NOT NULL,
			sInfo TEXT NOT NULL DEFAULT '',
			sAdditionalInfo TEXT NOT NULL DEFAULT '',
			sUser TEXT NOT NULL DEFAULT '',
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_dConsignmentLog_cons ON dConsignmentLog (idConsignment, dDate)`,

		`CREATE TABLE IF NOT EXISTS dDocumentItem (
			idDocumentItem INTEGER PRIMARY KEY AUTOINCREMENT,
			xidDocumentItem TEXT NOT NULL UNIQUE,
			sCompany TEXT NOT NULL,
			idDocument INTEGER NOT NULL,
			fItemNumber TEXT NOT NULL,
			bDocumentItemOk INTEGER NOT NULL DEFAULT 0,
			sPart TEXT NOT NULL,
			sIndex TEXT NOT NULL DEFAULT '',
			sPartDescription1 TEXT NOT NULL DEFAULT '',
			sPartDescription2 TEXT NOT NULL DEFAULT '',
			sPartDescription3 TEXT NOT NULL DEFAULT '',
			sPartDescription4 TEXT NOT NULL DEFAULT '',
			nPartType INTEGER NOT NULL DEFAULT 0,
			fQuantity TEXT NOT NULL,
			sQuantityUnit TEXT NOT NULL,
			fSplitQuantity TEXT NOT NULL DEFAULT '0.0000',
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_dDocumentItem_doc ON dDocumentItem (idDocument, fItemNumber)`,

		`CREATE TABLE IF NOT EXISTS dDocumentItemSerialNumber (
			xidDocumentItemSerialNumber TEXT PRIMARY KEY,
			xidDocumentItem TEXT NOT NULL,
			sSerialNumber TEXT NOT NULL,
			sSerialNumberII TEXT NOT NULL DEFAULT '',
			sDescription TEXT NOT NULL DEFAULT '',
			bCIP INTEGER NOT NULL DEFAULT 0,
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_dDocItemSN_item ON dDocumentItemSerialNumber (xidDocumentItem)`,

		`CREATE TABLE IF NOT EXISTS dPacking (
			xidPacking TEXT PRIMARY KEY,
			sCompany TEXT NOT NULL,
			xidOwner TEXT NOT NULL,
			xidParent TEXT NOT NULL DEFAULT '',
			nLevel INTEGER NOT NULL DEFAULT 0,
			sPacking TEXT NOT NULL DEFAULT '',
			nNumeration INTEGER NOT NULL DEFAULT 0,
			bPart INTEGER NOT NULL DEFAULT 0,
			sPart TEXT NOT NULL DEFAULT '',
			fQuantity TEXT NOT NULL DEFAULT '0.0000',
			nCount INTEGER NOT NULL DEFAULT 0,
			fGrossWeight TEXT NOT NULL DEFAULT '0.0000',
			fTare TEXT NOT NULL DEFAULT '0.0000',
			fContentWeight TEXT NOT NULL DEFAULT '0.0000',
			fLength TEXT NOT NULL DEFAULT '0.00',
			fWidth TEXT NOT NULL DEFAULT '0.00',
			fHeight TEXT NOT NULL DEFAULT '0.00',
			idContent INTEGER NOT NULL DEFAULT 0,
			sContentId TEXT NOT NULL DEFAULT '',
			sQuantityUnit TEXT NOT NULL DEFAULT '',
			sDescription TEXT NOT NULL DEFAULT '',
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_dPacking_owner ON dPacking (xidOwner, nLevel, nNumeration)`,

		`CREATE TABLE IF NOT EXISTS dPackingData (
			nIdentification INTEGER PRIMARY KEY AUTOINCREMENT,
			xidPackingData TEXT NOT NULL UNIQUE,
			xidPacking TEXT NOT NULL,
			sNVE TEXT NOT NULL DEFAULT '',
			sLabel TEXT NOT NULL DEFAULT '',
			sTrackingNumber TEXT NOT NULL DEFAULT '',
			nNumeration INTEGER NOT NULL DEFAULT 0,
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_dPackingData_pack ON dPackingData (xidPacking)`,

		`CREATE TABLE IF NOT EXISTS bAddress (
			idAddress INTEGER PRIMARY KEY AUTOINCREMENT,
			xidAddress TEXT NOT NULL UNIQUE,
			xidOwner TEXT NOT NULL DEFAULT '',
			sType TEXT NOT NULL DEFAULT '',
			nOrder INTEGER NOT NULL DEFAULT 0,
			sCompany TEXT NOT NULL,
			sOwnerId TEXT NOT NULL DEFAULT '',
			sFirstName TEXT NOT NULL DEFAULT '',
			sName1 TEXT NOT NULL,
			sName2 TEXT NOT NULL DEFAULT '',
			sName3 TEXT NOT NULL DEFAULT '',
			sStreet1 TEXT NOT NULL DEFAULT '',
			sStreet2 TEXT NOT NULL DEFAULT '',
			sHouseNumber TEXT NOT NULL DEFAULT '',
			sZip TEXT NOT NULL DEFAULT '',
			sCity TEXT NOT NULL DEFAULT '',
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bAddress_company_name ON bAddress (sCompany, sName1)`,

		`CREATE TABLE IF NOT EXISTS bPart (
			idPart INTEGER PRIMARY KEY AUTOINCREMENT,
			sCompany TEXT NOT NULL,
			sPart TEXT NOT NULL,
			sMatchCode TEXT NOT NULL DEFAULT '',
			sSelection TEXT NOT NULL DEFAULT '',
			sDescription1 TEXT NOT NULL DEFAULT '',
			sDescription2 TEXT NOT NULL DEFAULT '',
			sDescription3 TEXT NOT NULL DEFAULT '',
			sDescription4 TEXT NOT NULL DEFAULT '',
			nPartType INTEGER NOT NULL DEFAULT 0,
			sQuantityUnit TEXT NOT NULL,
			fWeight TEXT NOT NULL DEFAULT '0.0000',
			fCapacity TEXT NOT NULL DEFAULT '0.0000',
			fCapacityWeight TEXT NOT NULL DEFAULT '0.0000',
			sComment TEXT NOT NULL DEFAULT '',
			sCommodityCode TEXT NOT NULL DEFAULT '',
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bPart_company_part ON bPart (sCompany, sPart)`,

		`CREATE TABLE IF NOT EXISTS bCommodityCodeSOVA (
			xidCommodityCodeSOVA TEXT PRIMARY KEY,
			dValidFrom TEXT NOT NULL,
			dValidTo TEXT,
			sCommodityCode TEXT NOT NULL,
			sDutyUnit TEXT NOT NULL DEFAULT '',
			sIdentification TEXT NOT NULL DEFAULT '',
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bCommodityCodeSOVA_code ON bCommodityCodeSOVA (sCommodityCode, dValidFrom)`,

		`CREATE TABLE IF NOT EXISTS bForwarder (
			idForwarder INTEGER PRIMARY KEY AUTOINCREMENT,
			sCompany TEXT NOT NULL DEFAULT '',
			sForwarder TEXT NOT NULL DEFAULT '',
			idAddress INTEGER NOT NULL DEFAULT 0,
			sMatchCode TEXT NOT NULL DEFAULT '',
			sCustomerNumber TEXT NOT NULL DEFAULT '',
			sTrackingLink TEXT NOT NULL DEFAULT '',
			sDescription TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bForwarder_code ON bForwarder (sCompany, sForwarder)`,
		`CREATE TABLE IF NOT EXISTS bForwarderCargoTariff (
			idForwarderCargoTariff INTEGER PRIMARY KEY AUTOINCREMENT,
			sCompany TEXT NOT NULL DEFAULT '',
			sForwarder TEXT NOT NULL DEFAULT '',
			sCargoTariff TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bFwdTariff_fwd ON bForwarderCargoTariff (sCompany, sForwarder)`,
		`CREATE TABLE IF NOT EXISTS bForwarderZone (
			idForwarderZone INTEGER PRIMARY KEY AUTOINCREMENT,
			idForwarderCargoTariff INTEGER NOT NULL DEFAULT 0,
			sZoneNumber TEXT NOT NULL DEFAULT '',
			sDescription TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS bForwarderRouting (
			xidForwarderRouting TEXT PRIMARY KEY,
			sCompany TEXT NOT NULL,
			sForwarder TEXT NOT NULL,
			dValidFrom TEXT NOT NULL,
			dValidTo TEXT,
			sCountry TEXT NOT NULL DEFAULT '',
			sCountryISO TEXT NOT NULL,
			sZipFrom TEXT NOT NULL DEFAULT '',
			sZipTo TEXT NOT NULL DEFAULT '',
			sRoutingNumber TEXT NOT NULL DEFAULT '',
			sIATACode TEXT NOT NULL DEFAULT '',
			nTourNumber INTEGER NOT NULL DEFAULT 0,
			nRegionCode INTEGER NOT NULL DEFAULT 0,
			sAbbreviation TEXT NOT NULL DEFAULT '',
			sDescription TEXT NOT NULL DEFAULT '',
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bFwdRouting_lookup ON bForwarderRouting (sCompany, sCountryISO, sZipFrom, sZipTo)`,

		`CREATE TABLE IF NOT EXISTS bForwarderZoneCost (
			idForwarderZoneCost INTEGER PRIMARY KEY AUTOINCREMENT,
			idForwarderZone INTEGER NOT NULL,
			sServiceType TEXT NOT NULL,
			fValueFrom TEXT NOT NULL DEFAULT '0.0000',
			fValueTo TEXT NOT NULL DEFAULT '0.0000',
			fDistanceFrom TEXT NOT NULL DEFAULT '0.0000',
			fDistanceTo TEXT NOT NULL DEFAULT '0.0000',
			fPrice TEXT NOT NULL DEFAULT '0.0000',
			fPriceAdd TEXT NOT NULL DEFAULT '0.0000',
			fValueAdd TEXT NOT NULL DEFAULT '0.0000',
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bFwdZoneCost_zone ON bForwarderZoneCost (idForwarderZone, sServiceType)`,

		`CREATE TABLE IF NOT EXISTS pPart (
			idPart INTEGER PRIMARY KEY AUTOINCREMENT,
			idOwner INTEGER NOT NULL DEFAULT 0,
			nOwnerTableId INTEGER NOT NULL DEFAULT 0,
			sCompany TEXT NOT NULL,
			sPart TEXT NOT NULL,
			sDescription1 TEXT NOT NULL DEFAULT '',
			sDescription2 TEXT NOT NULL DEFAULT '',
			sDescription3 TEXT NOT NULL DEFAULT '',
			sDescription4 TEXT NOT NULL DEFAULT '',
			sSelection TEXT NOT NULL DEFAULT '',
			sMatchCode TEXT NOT NULL DEFAULT '',
			sCommodityCode TEXT NOT NULL DEFAULT '',
			sQuantityUnit TEXT NOT NULL,
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_pPart_company_part ON pPart (sCompany, sPart)`,

		`CREATE TABLE IF NOT EXISTS pBOM (
			idBOM INTEGER PRIMARY KEY AUTOINCREMENT,
			idOwner INTEGER NOT NULL,
			nOwnerTableId INTEGER NOT NULL DEFAULT 0,
			sCompany TEXT NOT NULL,
			sSupplier TEXT NOT NULL DEFAULT '',
			sSupplierPart TEXT NOT NULL DEFAULT '',
			sCommodityCode TEXT NOT NULL DEFAULT '',
			fDemandQty TEXT NOT NULL DEFAULT '0.0000',
			fUnitPrice TEXT NOT NULL DEFAULT '0.0000',
			sQuantityUnit TEXT NOT NULL,
			xsInsertUser TEXT NOT NULL DEFAULT '',
			xdInsertTime TEXT NOT NULL DEFAULT '',
			xbChanged INTEGER NOT NULL DEFAULT 0,
			xsChangeUser TEXT NOT NULL DEFAULT '',
			xdChangeTime TEXT,
			xRowVersion BLOB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_pBOM_owner ON pBOM (idOwner, sCompany)`,
	}

	for _, stmt := range stmts {
		if _, err := h.Writer().ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("init sqlite schema: %w", err)
		}
	}
	return nil
}
