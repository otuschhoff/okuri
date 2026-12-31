package web

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

const (
	brPostalDigits = 8
	inPostalDigits = 6

	providerNLPDOK       = "pdok-nl"
	providerNOKartverket = "kartverket-no"
	providerBRViaCEP     = "viacep-br"
	providerINIndiaPost  = "indiapost-in"
)

// --- Netherlands (Dutch Government PDOK BAG Locatieserver) ---

type nlPDOKResponse struct {
	Response struct {
		Docs []struct {
			Weergavenaam   string `json:"weergavenaam"`
			Straatnaam     string `json:"straatnaam"`
			HuisNlt        string `json:"huis_nlt"`
			Postcode       string `json:"postcode"`
			Woonplaatsnaam string `json:"woonplaatsnaam"`
			Provincienaam  string `json:"provincienaam"`
		} `json:"docs"`
	} `json:"response"`
}

func (c *addressLookupClient) lookupNetherlandsPDOK(
	ctx context.Context,
	postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	q := joinNonEmpty(" ", firstNonEmpty(street, freeQuery), postal)
	if q == "" {
		return AddressLookupResponse{Provider: providerNLPDOK}, nil
	}
	params := url.Values{}
	params.Set("q", q)
	params.Set("fq", "type:(weg OR adres)")
	params.Set("rows", "8")
	u := fmt.Sprintf("%s/bzk/locatieserver/search/v3_1/free?%s", strings.TrimRight(c.endpoints.nlPDOK, "/"), params.Encode())

	var payload nlPDOKResponse
	if err := c.fetchJSON(ctx, u, &payload); err == nil && len(payload.Response.Docs) > 0 {
		out := make([]AddressSuggestion, 0, len(payload.Response.Docs))
		for _, d := range payload.Response.Docs {
			st := joinNonEmpty(" ", d.Straatnaam, d.HuisNlt)
			zip := firstNonEmpty(d.Postcode, postal)
			out = append(out, AddressSuggestion{
				Street:  st,
				Zip:     zip,
				City:    d.Woonplaatsnaam,
				State:   d.Provincienaam,
				Country: "NL",
				Label:   firstNonEmpty(d.Weergavenaam, formatSuggestionLabel(st, zip, d.Woonplaatsnaam, d.Provincienaam)),
			})
		}
		return AddressLookupResponse{Provider: providerNLPDOK, Suggestions: out}, nil
	}
	return c.lookupPhoton(ctx, "NL", postal, street, freeQuery)
}

// --- Norway (Kartverket Geonorge Official Address API) ---

type noKartverketResponse struct {
	Adresser []struct {
		Adressetekst string `json:"adressetekst"`
		Adressenavn  string `json:"adressenavn"`
		Postnummer   string `json:"postnummer"`
		Poststed     string `json:"poststed"`
		Kommunenavn  string `json:"kommunenavn"`
	} `json:"adresser"`
}

func (c *addressLookupClient) lookupNorwayKartverket(
	ctx context.Context,
	postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	params := url.Values{}
	if s := firstNonEmpty(street, freeQuery); s != "" {
		params.Set("sok", joinNonEmpty(" ", s, postal))
	} else if digits := digitsOnly(postal); digits != "" {
		params.Set("postnummer", digits)
	}
	if len(params) == 0 {
		return AddressLookupResponse{Provider: providerNOKartverket}, nil
	}
	params.Set("treffPerSide", "8")
	u := fmt.Sprintf("%s/adresser/v1/sok?%s", strings.TrimRight(c.endpoints.noKartverket, "/"), params.Encode())

	var payload noKartverketResponse
	if err := c.fetchJSON(ctx, u, &payload); err == nil && len(payload.Adresser) > 0 {
		out := make([]AddressSuggestion, 0, len(payload.Adresser))
		for _, a := range payload.Adresser {
			st := firstNonEmpty(a.Adressetekst, a.Adressenavn)
			out = append(out, AddressSuggestion{
				Street:  st,
				Zip:     a.Postnummer,
				City:    a.Poststed,
				State:   a.Kommunenavn,
				Country: "NO",
				Label:   formatSuggestionLabel(st, a.Postnummer, a.Poststed, a.Kommunenavn),
			})
		}
		return AddressLookupResponse{Provider: providerNOKartverket, Suggestions: out}, nil
	}
	return c.lookupPhoton(ctx, "NO", postal, street, freeQuery)
}

// --- Brazil (ViaCEP Official CEP API + Photon fallback) ---

type brViaCEPResponse struct {
	CEP        string `json:"cep"`
	Logradouro string `json:"logradouro"`
	Bairro     string `json:"bairro"`
	Localidade string `json:"localidade"`
	UF         string `json:"uf"`
	Erro       bool   `json:"erro"`
}

func (c *addressLookupClient) lookupBrazilViaCEP(
	ctx context.Context,
	postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	digits := digitsOnly(postal)
	if len(digits) == brPostalDigits && street == "" && freeQuery == "" {
		u := fmt.Sprintf("%s/ws/%s/json/", strings.TrimRight(c.endpoints.brViaCEP, "/"), digits)
		var payload brViaCEPResponse
		if err := c.fetchJSON(ctx, u, &payload); err == nil && !payload.Erro && payload.Localidade != "" {
			st := joinNonEmpty(", ", payload.Logradouro, payload.Bairro)
			return AddressLookupResponse{
				Provider: providerBRViaCEP,
				Suggestions: []AddressSuggestion{{
					Street:  st,
					Zip:     firstNonEmpty(payload.CEP, digits[:5]+"-"+digits[5:]),
					City:    payload.Localidade,
					State:   payload.UF,
					Country: "BR",
					Label:   formatSuggestionLabel(st, payload.CEP, payload.Localidade, payload.UF),
				}},
			}, nil
		}
	}
	return c.lookupPhoton(ctx, "BR", postal, street, freeQuery)
}

// --- India (India Post PIN Code API + Photon fallback) ---

type inPostalResponse []struct {
	Status     string `json:"Status"`
	PostOffice []struct {
		Name     string `json:"Name"`
		District string `json:"District"`
		State    string `json:"State"`
		Pincode  string `json:"Pincode"`
	} `json:"PostOffice"`
}

func (c *addressLookupClient) lookupIndiaPost(
	ctx context.Context,
	postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	digits := digitsOnly(postal)
	if len(digits) == inPostalDigits && street == "" && freeQuery == "" {
		u := fmt.Sprintf("%s/pincode/%s", strings.TrimRight(c.endpoints.inIndiaPost, "/"), digits)
		var payload inPostalResponse
		if err := c.fetchJSON(ctx, u, &payload); err == nil && len(payload) > 0 && len(payload[0].PostOffice) > 0 {
			out := make([]AddressSuggestion, 0, len(payload[0].PostOffice))
			for _, po := range payload[0].PostOffice {
				area := strings.TrimSpace(po.Name)
				city := firstNonEmpty(po.District, area)
				out = append(out, AddressSuggestion{
					Street:  area,
					Zip:     firstNonEmpty(po.Pincode, digits),
					City:    city,
					State:   po.State,
					Country: "IN",
					Label:   formatSuggestionLabel(area, firstNonEmpty(po.Pincode, digits), city, po.State),
				})
			}
			return AddressLookupResponse{Provider: providerINIndiaPost, Suggestions: out}, nil
		}
	}
	return c.lookupPhoton(ctx, "IN", postal, street, freeQuery)
}
