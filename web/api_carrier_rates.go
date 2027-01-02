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
	incoterm, docGrossKg := extractCommercialRateHints(docs)

	parcels := parcelsFromPacking(packing)
	notes := make([]string, 0, 6)
	if len(parcels) == 0 {
		if docGrossKg > 0 {
			parcels = []carrierbridge.ParcelDimensions{{GrossWeightKg: docGrossKg}}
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
	customsRequired := destCountry != "" && !carrierbridge.IsEUCountry(destCountry)
	if customsRequired {
		notes = append(notes, fmt.Sprintf("Non-EU export (%s) — Commercial Invoice, HS codes, and customs value required.", destCountry))
	}
	if strings.EqualFold(incoterm, "FCA") {
		notes = append(notes, "Incoterm FCA — verify whether the recipient specifies a preferred carrier or collect account number.")
	}

	quotes, liveNotes := s.collectRateQuotes(r, c, destCountry, destZip, destCity, customsRequired, parcels, weight.BillableWeightKg)
	notes = append(notes, liveNotes...)
	writeJSON(w, http.StatusOK, carrierbridge.ShipmentRatesResponse{
		ConsignmentID:      c.ID,
		ConsignmentNumber:  c.ConsignmentNumber,
		DestinationCountry: destCountry,
		DestinationZip:     destZip,
		Incoterm:           incoterm,
		CustomsRequired:    customsRequired,
		Weight:             weight,
		Quotes:             carrierbridge.RankQuotes(quotes),
		Notes:              notes,
	})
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

func extractCommercialRateHints(docs []store.ConsignmentDocument) (string, float64) {
	incoterm := ""
	grossKg := 0.0
	for _, doc := range docs {
		if incoterm == "" && strings.TrimSpace(doc.Incoterm) != "" {
			incoterm = strings.ToUpper(strings.TrimSpace(doc.Incoterm))
		}
		if grossKg == 0 && strings.TrimSpace(doc.GrossWeight) != "" {
			if v, err := strconv.ParseFloat(strings.TrimSpace(doc.GrossWeight), 64); err == nil && v > 0 {
				grossKg = v
			}
		}
	}
	return incoterm, grossKg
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
	destCountry string,
	destZip string,
	destCity string,
	customsRequired bool,
	parcels []carrierbridge.ParcelDimensions,
	_ float64,
) ([]carrierbridge.RateQuote, []string) {
	quotes := make([]carrierbridge.RateQuote, 0, rateBenchmarksLimit+4)
	var liveNotes []string

	// Tier 1: Live contracted carrier REST API rates (DHL Express, FedEx, UPS).
	if s.deps.RateClient != nil && destCountry != "" && len(parcels) > 0 {
		origin := s.deps.MasterData.ResolveCompanyOrigin(r.Context(), c.Company)
		if origin.CountryCode != "" {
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
				Parcels:         parcels,
				CustomsRequired: customsRequired,
			})
			quotes = append(quotes, liveQuotes...)
			liveNotes = append(liveNotes, notes...)
		}
	}

	quotes = append(quotes, s.collectStaticZoneQuotes(r, c, destCountry, destZip)...)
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
			Carrier:       carrier,
			ForwarderCode: code,
			ServiceCode:   svc,
			ServiceName:   label,
			Source:        carrierbridge.QuoteSourceStaticZone,
			EstimatedDays: carrierbridge.EstimateTransitWindow(carrier, label, destCountry),
			Reason:        fmt.Sprintf("Matched static routing rule (%s %s)", destCountry, destZip),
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
			HistoricalCount: b.ShipmentCount,
			Reason:          reason,
		})
	}
	return out
}
