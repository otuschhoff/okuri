package carrierbridge_test

import (
	"strings"
	"testing"

	"github.com/otuschhoff/okuri/carrierbridge"
)

func TestAnalyzeParcels_OrientationAgnosticGirth(t *testing.T) {
	t.Parallel()

	// Rotated dimensions (400 x 1500 x 300 mm = 40 x 150 x 30 cm):
	// longest=150, middle=40, shortest=30 -> L + 2W + 2H = 150 + 80 + 60 = 290 cm.
	prof := carrierbridge.AnalyzeParcels([]carrierbridge.ParcelDimensions{
		{LengthMM: 400, WidthMM: 1500, HeightMM: 300, GrossWeightKg: 14.5},
	})
	if prof.MaxLongestCM != 150 || prof.MaxSecondLongestCM != 40 || prof.MaxLengthGirthCM != 290 || prof.MaxPieceWeightKg != 14.5 {
		t.Errorf("unexpected orientation-agnostic profile: %+v", prof)
	}
}

func TestCheckParcelEligibility_BoundariesFreightAndSurcharges(t *testing.T) {
	t.Parallel()

	// 1. Standard carton (45x44x42 cm, 1.2 kg) passes all carriers with zero warnings.
	normal := []carrierbridge.ParcelDimensions{{LengthMM: 450, WidthMM: 440, HeightMM: 420, GrossWeightKg: 1.2}}
	for _, carrier := range []string{"FedEx", "UPS", "DHL"} {
		reason, warns := carrierbridge.CheckParcelEligibility(carrier, false, normal)
		if reason != "" || len(warns) != 0 {
			t.Errorf("%s normal carton got reason=%q warns=%v, want clean pass", carrier, reason, warns)
		}
	}

	// 2. Exact boundary: 68.0 kg passes FedEx parcel (with heavy-piece surcharge warning), 68.1 kg requires Freight!
	at68 := []carrierbridge.ParcelDimensions{{LengthMM: 600, WidthMM: 500, HeightMM: 500, GrossWeightKg: 68.0}}
	if reason, warns := carrierbridge.CheckParcelEligibility("FedEx", false, at68); reason != "" || len(warns) == 0 {
		t.Errorf("FedEx 68.0 kg boundary: reason=%q warns=%v, want eligible+warning", reason, warns)
	}
	over68 := []carrierbridge.ParcelDimensions{{LengthMM: 600, WidthMM: 500, HeightMM: 500, GrossWeightKg: 68.1}}
	if reason, _ := carrierbridge.CheckParcelEligibility("FedEx", false, over68); !strings.Contains(reason, "68 kg") {
		t.Errorf("FedEx 68.1 kg parcel should be ineligible, got %q", reason)
	}
	// Same 68.1 kg piece IS eligible on a FedEx Freight service (isFreight=true)!
	if reason, _ := carrierbridge.CheckParcelEligibility("FedEx", true, over68); reason != "" {
		t.Errorf("FedEx 68.1 kg Freight should be eligible, got %q", reason)
	}

	// 3. Girth boundary: 150 x 50 x 50 cm -> girth = 150 + 100 + 100 = 350 cm:
	//    Exceeds FedEx parcel limit (330 cm -> rejected!), allowed on UPS parcel (400 cm) with Large Package warning!
	girth350 := []carrierbridge.ParcelDimensions{{LengthMM: 1500, WidthMM: 500, HeightMM: 500, GrossWeightKg: 10.0}}
	if reason, _ := carrierbridge.CheckParcelEligibility("FedEx", false, girth350); !strings.Contains(reason, "330 cm") {
		t.Errorf("FedEx 350 cm girth should be rejected, got %q", reason)
	}
	if reason, warns := carrierbridge.CheckParcelEligibility("UPS", false, girth350); reason != "" || len(warns) == 0 || !strings.Contains(warns[0], "Large package") {
		t.Errorf("UPS 350 cm girth should pass with Large Package warning, got reason=%q warns=%v", reason, warns)
	}

	// 4. Exceeding UPS 400 cm girth (170 x 60 x 60 cm -> 410 cm) rejected for UPS parcel.
	girth410 := []carrierbridge.ParcelDimensions{{LengthMM: 1700, WidthMM: 600, HeightMM: 600, GrossWeightKg: 10.0}}
	if reason, _ := carrierbridge.CheckParcelEligibility("UPS", false, girth410); !strings.Contains(reason, "400 cm") {
		t.Errorf("UPS 410 cm girth should be rejected, got %q", reason)
	}
}
