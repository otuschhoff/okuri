package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

const rateBenchmarksLimit = 5

func (s *Server) registerCarrierRateRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/consignments/{id}/rates", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleGetConsignmentRates)))
}

func (s *Server) handleGetConsignmentRates(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositivePathID(w, r, "invalid consignment id")
	if !ok {
		return
	}
	c, err := s.deps.Consignments.GetConsignment(r.Context(), id)
	if err != nil {
		writeDomainError(w, err)
		return
	}

	packing, _ := s.deps.Packing.ListPackingByOwner(r.Context(), c.GUID)
	docs, _ := s.deps.MasterData.ListConsignmentDocuments(r.Context(), c.ID, c.MainDocumentID)
	destZip, destCity := s.resolveConsignmentDestLocation(r, c)
	hints := extractCommercialRateHints(docs)
	criteria := parseRateFilterCriteria(r, hints.currency)

	parcels := parcelsFromPacking(packing)
	notes := make([]string, 0, 6)
	if len(parcels) == 0 {
		if hints.grossKg > 0 {
			parcels = []carrierbridge.ParcelDimensions{{GrossWeightKg: hints.grossKg}}
			notes = append(notes, "No physical handling units recorded yet — using commercial document gross weight (pack boxes to calculate volumetric weight).")
		} else {
			notes = append(notes, "No physical handling units or weight recorded yet — pack parcels on the scale for accurate carrier rating.")
		}
	}

	weight := carrierbridge.ComputeWeightSummary(parcels, carrierbridge.DefaultVolumetricDivisor)
	if weight.DimensionalApplied {
		notes = append(notes, fmt.Sprintf("Volumetric weight (%.2f kg) exceeds actual scale weight (%.2f kg) — carriers bill %.2f kg.", weight.VolumetricWeightKg, weight.ActualWeightKg, weight.BillableWeightKg))
	}

	destCountry := strings.ToUpper(strings.TrimSpace(c.DestinationCountry))
	origin := s.deps.MasterData.ResolveCompanyOrigin(r.Context(), c.Company)
	customsRequired := resolveCustomsRequired(origin.CountryCode, origin.PostalCode, destCountry, destZip, criteria.CustomsMode)
	if customsRequired {
		notes = append(notes, fmt.Sprintf("Customs export handling active (%s) — Commercial Invoice, HS codes, and customs value required.", destCountry))
	}
	if strings.EqualFold(hints.incoterm, "FCA") {
		notes = append(notes, "Incoterm FCA — verify whether the recipient specifies a preferred carrier or collect account number.")
	}

	rawQuotes, liveNotes := s.collectRateQuotes(r, c, origin, destCountry, destZip, destCity, customsRequired, criteria, parcels, weight.BillableWeightKg)
	notes = append(notes, liveNotes...)
	visibleQuotes, hiddenQuotes := carrierbridge.FilterAndPruneQuotes(rawQuotes, origin.CountryCode, destCountry, customsRequired, criteria, parcels...)

	writeJSON(w, http.StatusOK, carrierbridge.ShipmentRatesResponse{
		ConsignmentID:       c.ID,
		ConsignmentNumber:   c.ConsignmentNumber,
		DestinationCountry:  destCountry,
		DestinationZip:      destZip,
		Incoterm:            hints.incoterm,
		CustomsRequired:     customsRequired,
		DefaultInvoiceValue: hints.invoiceValue,
		DefaultCurrency:     hints.currency,
		Criteria:            criteria,
		Weight:              weight,
		Quotes:              visibleQuotes,
		HiddenQuotes:        hiddenQuotes,
		Notes:               notes,
	})
}

func parseRateFilterCriteria(r *http.Request, defaultCurrency string) carrierbridge.RateFilterCriteria {
	q := r.URL.Query()
	maxDays, _ := strconv.Atoi(strings.TrimSpace(q.Get("max_days")))
	if maxDays < 0 {
		maxDays = 0
	}
	insVal, _ := strconv.ParseFloat(strings.TrimSpace(q.Get("insurance_value")), 64)
	if insVal < 0 {
		insVal = 0
	}
	insCurr := strings.ToUpper(strings.TrimSpace(q.Get("insurance_currency")))
	if insCurr == "" {
		insCurr = defaultCurrency
	}
	if insCurr == "" {
		insCurr = "EUR"
	}
	customsMode := strings.ToLower(strings.TrimSpace(q.Get("customs")))
	switch customsMode {
	case "required", modeNone, modeAuto:
	default:
		customsMode = modeAuto
	}
	requireTracking := true
	if rawTrk := strings.TrimSpace(q.Get("tracking")); rawTrk == "0" || strings.EqualFold(rawTrk, "false") {
		requireTracking = false
	}
	requirePickup := true
	if rawPU := strings.TrimSpace(q.Get("pickup")); rawPU == "0" || strings.EqualFold(rawPU, "false") {
		requirePickup = false
	}
	return carrierbridge.RateFilterCriteria{
		MaxDeliveryDays:   maxDays,
		InsuranceValue:    insVal,
		InsuranceCurrency: insCurr,
		CustomsMode:       customsMode,
		RequireTracking:   requireTracking,
		RequirePickup:     requirePickup,
	}
}

func resolveCustomsRequired(originCountry, originZip, destCountry, destZip, customsMode string) bool {
	switch customsMode {
	case "required":
		return true
	case modeNone:
		return false
	default:
		dest := strings.ToUpper(strings.TrimSpace(destCountry))
		if dest == "" {
			return false
		}
		orig := strings.ToUpper(strings.TrimSpace(originCountry))
		if orig == "" {
			return !carrierbridge.IsEUCustomsTerritory(dest, destZip)
		}
		origInEU := carrierbridge.IsEUCustomsTerritory(orig, originZip)
		destInEU := carrierbridge.IsEUCustomsTerritory(dest, destZip)
		if origInEU && destInEU {
			return false
		}
		if orig == dest && origInEU == destInEU {
			return false
		}
		return true
	}
}

func (s *Server) resolveConsignmentDestLocation(r *http.Request, c domain.Consignment) (string, string) {
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) {
		if cs, ok := s.deps.V2Store.GetCustomerForConsignment(r.Context(), c.ID); ok && (strings.TrimSpace(cs.Zip) != "" || strings.TrimSpace(cs.City) != "") {
			return strings.TrimSpace(cs.Zip), strings.TrimSpace(cs.City)
		}
	}
	if addr, err := s.deps.MasterData.ResolveConsignmentRecipient(r.Context(), c); err == nil {
		return strings.TrimSpace(addr.Zip), strings.TrimSpace(addr.City)
	}
	return "", ""
}

type commercialRateHints struct {
	incoterm     string
	grossKg      float64
	invoiceValue float64
	currency     string
}

func parsePositiveFloat(raw string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

func extractCommercialRateHints(docs []store.ConsignmentDocument) commercialRateHints {
	var out commercialRateHints
	for _, doc := range docs {
		if out.incoterm == "" {
			out.incoterm = strings.ToUpper(strings.TrimSpace(doc.Incoterm))
		}
		if out.grossKg == 0 {
			out.grossKg = parsePositiveFloat(doc.GrossWeight)
		}
		if out.invoiceValue == 0 {
			out.invoiceValue = parsePositiveFloat(doc.TotalSum)
		}
		if out.currency == "" {
			out.currency = strings.ToUpper(strings.TrimSpace(doc.Currency))
		}
	}
	return out
}

func parcelsFromPacking(nodes []domain.Packing) []carrierbridge.ParcelDimensions {
	out := make([]carrierbridge.ParcelDimensions, 0, len(nodes))
	for _, n := range nodes {
		if n.IsPart {
			continue
		}
		l, _ := strconv.ParseFloat(n.Length.String(), 64)
		w, _ := strconv.ParseFloat(n.Width.String(), 64)
		h, _ := strconv.ParseFloat(n.Height.String(), 64)
		g, _ := strconv.ParseFloat(n.GrossWeight.String(), 64)
		out = append(out, carrierbridge.ParcelDimensions{
			LengthMM:      l,
			WidthMM:       w,
			HeightMM:      h,
			GrossWeightKg: g,
		})
	}
	return out
}

func (s *Server) collectRateQuotes(
	r *http.Request,
	c domain.Consignment,
	origin store.CompanyOrigin,
	destCountry string,
	destZip string,
	destCity string,
	customsRequired bool,
	criteria carrierbridge.RateFilterCriteria,
	parcels []carrierbridge.ParcelDimensions,
	billableKg float64,
) ([]carrierbridge.RateQuote, []string) {
	quotes := make([]carrierbridge.RateQuote, 0, rateBenchmarksLimit+8)
	var liveNotes []string

	// Tier 1: Live contracted carrier REST API rates (DHL Express, FedEx, UPS).
	if s.deps.RateClient != nil && destCountry != "" && len(parcels) > 0 && origin.CountryCode != "" {
		liveQuotes, notes := s.deps.RateClient.FetchLiveRates(r.Context(), carrierbridge.LiveRateRequest{
			CompanyCode: strings.TrimSpace(c.Company),
			Origin: carrierbridge.RateAddress{
				CountryCode: origin.CountryCode,
				PostalCode:  origin.PostalCode,
				CityName:    origin.City,
			},
			Destination: carrierbridge.RateAddress{
				CountryCode: destCountry,
				PostalCode:  destZip,
				CityName:    destCity,
			},
			Parcels:           parcels,
			CustomsRequired:   customsRequired,
			RequirePickup:     criteria.RequirePickup,
			InsuranceValue:    criteria.InsuranceValue,
			InsuranceCurrency: criteria.InsuranceCurrency,
		})
		quotes = append(quotes, liveQuotes...)
		liveNotes = append(liveNotes, notes...)
	}

	// Tier 2: Static forwarder routing matrix (for contracted LTL/freight rate cards).
	quotes = append(quotes, s.collectStaticZoneQuotes(r, c, destCountry, destZip)...)

	// Tier 2.5: Official published carrier list rates stored statically in okuri.db
	// (fallback for carriers without live API pricing yet; automatically superseded once live quotes exist).
	if s.deps.V2Store != nil && s.deps.V2Store.Ready(r.Context()) && origin.CountryCode != "" && destCountry != "" && billableKg > 0 {
		if listQuotes, lErr := s.deps.V2Store.LookupCarrierListRates(r.Context(), origin.CountryCode, destCountry, billableKg, len(parcels)); lErr == nil {
			quotes = append(quotes, listQuotes...)
		}
	}

	// Tier 3: Historical dispatch benchmarks.
	quotes = append(quotes, s.collectHistoricalQuotes(r, destCountry)...)
	return quotes, liveNotes
}

func (s *Server) collectStaticZoneQuotes(
	r *http.Request,
	c domain.Consignment,
	destCountry string,
	destZip string,
) []carrierbridge.RateQuote {
	if s.deps.Dispatch == nil || destCountry == "" || destZip == "" {
		return nil
	}
	matches, err := s.deps.Dispatch.RoutingCache().ResolveRouting(r.Context(), c.Company, destCountry, destZip, time.Now().UTC())
	if err != nil || len(matches) == 0 {
		return nil
	}
	out := make([]carrierbridge.RateQuote, 0, len(matches))
	seen := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		code := strings.TrimSpace(m.Forwarder)
		svc := strings.TrimSpace(m.Description)
		if svc == "" {
			svc = strings.TrimSpace(m.RoutingNumber)
		}
		key := code + "|" + svc
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		carrier := carrierbridge.EstimateCarrierFromService(code + " " + svc)
		label := svc
		if label == "" {
			label = "Static Route " + code
		}
		out = append(out, carrierbridge.RateQuote{
			Carrier:         carrier,
			ForwarderCode:   code,
			ServiceCode:     svc,
			ServiceName:     label,
			Source:          carrierbridge.QuoteSourceStaticZone,
			EstimatedDays:   carrierbridge.EstimateTransitWindow(carrier, label, destCountry),
			TransitDays:     carrierbridge.EstimateTransitDays(label, destCountry),
			TimeDefinite:    carrierbridge.DetectTimeDefinite(label),
			CustomsIncluded: true,
			PickupIncluded:  true,
			TrackingLevel:   carrierbridge.TrackingLevelFull,
			Reason:          fmt.Sprintf("Matched static routing rule (%s %s)", destCountry, destZip),
		})
	}
	return out
}

func (s *Server) collectHistoricalQuotes(r *http.Request, destCountry string) []carrierbridge.RateQuote {
	excl := s.excludedCompanies(r)
	benchmarks, err := s.deps.MasterData.ListHistoricalServiceBenchmarks(r.Context(), destCountry, rateBenchmarksLimit, excl...)
	usedGlobal := false
	if err == nil && len(benchmarks) == 0 && destCountry != "" {
		benchmarks, err = s.deps.MasterData.ListHistoricalServiceBenchmarks(r.Context(), "", rateBenchmarksLimit, excl...)
		usedGlobal = true
	}
	if err != nil || len(benchmarks) == 0 {
		return nil
	}
	out := make([]carrierbridge.RateQuote, 0, len(benchmarks))
	for _, b := range benchmarks {
		serviceLabel := b.CargoTariff
		if serviceLabel == "" {
			serviceLabel = b.ForwarderName
		}
		carrier := b.Carrier
		if carrier == "" {
			carrier = b.ForwarderName
		}
		reason := fmt.Sprintf("Used on %d past shipments to %s", b.ShipmentCount, destCountry)
		if usedGlobal || destCountry == "" {
			reason = fmt.Sprintf("Used on %d past shipments overall", b.ShipmentCount)
		}
		out = append(out, carrierbridge.RateQuote{
			Carrier:         carrier,
			ForwarderCode:   b.ForwarderCode,
			ServiceCode:     b.CargoTariff,
			ServiceName:     serviceLabel,
			Source:          carrierbridge.QuoteSourceHistorical,
			EstimatedDays:   carrierbridge.EstimateTransitWindow(carrier, serviceLabel, destCountry),
			TransitDays:     carrierbridge.EstimateTransitDays(serviceLabel, destCountry),
			TimeDefinite:    carrierbridge.DetectTimeDefinite(serviceLabel),
			CustomsIncluded: true,
			PickupIncluded:  true,
			TrackingLevel:   carrierbridge.TrackingLevelFull,
			HistoricalCount: b.ShipmentCount,
			Reason:          reason,
		})
	}
	return out
}
