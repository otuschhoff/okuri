package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newMockAddressServer(hits *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/de/Streets"):
			_, _ = w.Write([]byte(`[{"name":"Pittlerstr.","postalCode":"63225","locality":"Langen","federalState":{"name":"Hessen"}}]`))
		case strings.HasPrefix(r.URL.Path, "/de/Localities"):
			_, _ = w.Write([]byte(`[{"postalCode":"63225","name":"Langen","federalState":{"name":"Hessen"}}]`))
		case r.URL.Path == "/api/v1/2220033.json":
			_, _ = w.Write([]byte(`{"postalCode":"2220033","addresses":[{"ja":{"prefecture":"神奈川県","address1":"横浜市港北区","address2":"新横浜"},"en":{"prefecture":"Kanagawa","address1":"Kouhoku-ku, Yokohama-shi","address2":"Shinyokohama"}}]}`))
		case strings.HasPrefix(r.URL.Path, "/search/"):
			_, _ = w.Write([]byte(`{"features":[{"properties":{"label":"Avenue des Champs-Élysées 75008 Paris","name":"Avenue des Champs-Élysées","postcode":"75008","city":"Paris","context":"75, Paris"}}]}`))
		case r.URL.Path == "/postcodes/SW1A1AA":
			_, _ = w.Write([]byte(`{"status":200,"result":{"postcode":"SW1A 1AA","admin_district":"Westminster","region":"London","country":"England"}}`))
		case r.URL.Path == "/it/20121":
			_, _ = w.Write([]byte(`{"post code":"20121","places":[{"place name":"Milano","state":"Lombardia"}]}`))
		case r.URL.Path == "/api/search":
			if strings.Contains(r.URL.RawQuery, "400001") {
				_, _ = w.Write([]byte(`[{"type":"cod","name":"400001","sub":"Cal. Moților · nr. 1-39 · Cluj-Napoca, Cluj","cod_postal":"400001"}]`))
			} else {
				_, _ = w.Write([]byte(`[{"type":"strada","name":"Cal. Victoriei","sub":"nr. 95-105 · Sector 1 · București","cod_postal":"010068"}]`))
			}
		case r.URL.Path == "/bzk/locatieserver/search/v3_1/free":
			_, _ = w.Write([]byte(`{"response":{"docs":[{"weergavenaam":"Damrak 1, 1012JS Amsterdam","straatnaam":"Damrak","huis_nlt":"1","postcode":"1012JS","woonplaatsnaam":"Amsterdam","provincienaam":"Noord-Holland"}]}}`))
		case r.URL.Path == "/adresser/v1/sok":
			_, _ = w.Write([]byte(`{"adresser":[{"adressetekst":"Akershusstranda 23","postnummer":"0150","poststed":"OSLO","kommunenavn":"OSLO"}]}`))
		case r.URL.Path == "/ws/01001000/json/":
			_, _ = w.Write([]byte(`{"cep":"01001-000","logradouro":"Praça da Sé","bairro":"Sé","localidade":"São Paulo","uf":"SP"}`))
		case r.URL.Path == "/pincode/560001":
			_, _ = w.Write([]byte(`[{"Status":"Success","PostOffice":[{"Name":"Bangalore GPO","District":"Bangalore","State":"Karnataka","Pincode":"560001"}]}]`))
		case r.URL.Path == "/api/":
			_, _ = w.Write([]byte(`{"features":[{"properties":{"name":"Teheran-ro","type":"street","postcode":"06164","city":"Seoul","district":"Gangnam-gu","countrycode":"KR"}},{"properties":{"name":"Other","type":"street","postcode":"99999","city":"Elsewhere","countrycode":"US"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestAddressLookupProviders(t *testing.T) {
	var hits atomic.Int32
	srv := newMockAddressServer(&hits)
	defer srv.Close()

	client := newAddressLookupClient(addressLookupEndpoints{
		openPLZ:      srv.URL,
		jpPostal:     srv.URL,
		frBAN:        srv.URL,
		postcodes:    srv.URL,
		roPostal:     srv.URL,
		nlPDOK:       srv.URL,
		noKartverket: srv.URL,
		brViaCEP:     srv.URL,
		inIndiaPost:  srv.URL,
		photon:       srv.URL,
		zippopotam:   srv.URL,
	})
	client.httpClient = srv.Client()

	cases := []struct {
		name         string
		country      string
		postal       string
		street       string
		wantProvider string
		wantCity     string
		wantStreet   string
		wantLocalSub string
	}{
		{"DE OpenPLZ street", "DE", "63225", "Pittler", providerOpenPLZ, "Langen", "Pittlerstr.", ""},
		{"JP postal bilingual", "JP", "222-0033", "", providerJPPostal, "Kouhoku-ku, Yokohama-shi", "Shinyokohama", "神奈川県"},
		{"FR BAN", "FR", "75008", "Champs", providerFRBAN, "Paris", "Avenue des Champs-Élysées", ""},
		{"GB Postcodes.io", "GB", "SW1A 1AA", "", providerPostcodes, "Westminster", "", ""},
		{"IT Zippopotam", "IT", "20121", "", providerZippopotam, "Milano", "", ""},
		{"RO street search", "RO", "", "Calea Victoriei 95", providerROPostal, "București", "Cal. Victoriei", ""},
		{"RO 6-digit postcode", "RO", "400001", "", providerROPostal, "Cluj-Napoca", "Cal. Moților", ""},
		{"NL PDOK", "NL", "1012JS", "", providerNLPDOK, "Amsterdam", "Damrak 1", ""},
		{"NO Kartverket", "NO", "0150", "", providerNOKartverket, "OSLO", "Akershusstranda 23", ""},
		{"BR ViaCEP", "BR", "01001-000", "", providerBRViaCEP, "São Paulo", "Praça da Sé, Sé", ""},
		{"IN India Post", "IN", "560001", "", providerINIndiaPost, "Bangalore", "Bangalore GPO", ""},
		{"KR Photon filtered", "KR", "06164", "Teheran", providerPhoton, "Seoul", "Teheran-ro", ""},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := client.Lookup(ctx, tc.country, tc.postal, tc.street, "")
			if err != nil {
				t.Fatalf("lookup failed: %v", err)
			}
			if resp.Provider != tc.wantProvider || len(resp.Suggestions) != 1 {
				t.Fatalf("unexpected response: %+v", resp)
			}
			got := resp.Suggestions[0]
			if got.City != tc.wantCity || got.Street != tc.wantStreet {
				t.Fatalf("got city=%q street=%q, want city=%q street=%q", got.City, got.Street, tc.wantCity, tc.wantStreet)
			}
			if tc.wantLocalSub != "" && !strings.Contains(got.LocalLabel, tc.wantLocalSub) {
				t.Fatalf("expected local_label to contain %q, got %q", tc.wantLocalSub, got.LocalLabel)
			}
		})
	}

	hitsBefore := hits.Load()
	if _, err := client.Lookup(ctx, "DE", "63225", "Pittler", ""); err != nil {
		t.Fatalf("cached lookup failed: %v", err)
	}
	if hits.Load() != hitsBefore {
		t.Fatalf("expected cache hit; upstream hits grew from %d to %d", hitsBefore, hits.Load())
	}
}

func TestAddressLookupSingleflightCoalescing(t *testing.T) {
	t.Parallel()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		time.Sleep(25 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"Hauptstr.","postalCode":"82061","locality":"Neuried"}]`))
	}))
	defer srv.Close()

	client := newAddressLookupClient(addressLookupEndpoints{openPLZ: srv.URL})
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			resp, err := client.Lookup(context.Background(), "DE", "82061", "Haupt", "")
			if err != nil || len(resp.Suggestions) != 1 {
				t.Errorf("concurrent address lookup failed: %+v err=%v", resp, err)
			}
		})
	}
	wg.Wait()
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced upstream OpenPLZ hit across 10 concurrent callers, got %d", got)
	}
}
