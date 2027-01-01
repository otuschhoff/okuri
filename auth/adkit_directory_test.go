package auth

import "testing"

func TestMatchAgentCandidates(t *testing.T) {
	t.Parallel()

	candidates := []DirectoryUser{
		{
			SAMAccountName:    "WBLAHN",
			UserPrincipalName: "wibke.blahnik@example.test",
			DisplayName:       "Blahnik, Wibke",
			GivenName:         "Wibke",
			Surname:           "Blahnik",
			Email:             "Wibke.Blahnik@example.test",
			Department:        "SCM",
			Enabled:           true,
		},
		{
			SAMAccountName:    "adm_ako",
			UserPrincipalName: "adm_ako@example.test",
			DisplayName:       "adm_ako",
			GivenName:         "ADM",
			Surname:           "AKO",
			Enabled:           true,
		},
		{
			SAMAccountName:    "AKOELS",
			UserPrincipalName: "andreas.koelsch@example.test",
			DisplayName:       "Koelsch, Andreas",
			GivenName:         "Andreas",
			Surname:           "Koelsch",
			Email:             "Andreas.Koelsch@example.test",
			Department:        "IT",
			Enabled:           true,
		},
		{
			SAMAccountName:    "MSHIIN",
			UserPrincipalName: "mshiin@example.test",
			DisplayName:       "Shiina, Makoto",
			GivenName:         "Makoto",
			Surname:           "Shiina",
			Email:             "mshiin@example.test",
			Enabled:           true,
		},
		{
			SAMAccountName:    "olduser",
			UserPrincipalName: "old.user@example.test",
			DisplayName:       "User, Old",
			GivenName:         "Old",
			Surname:           "User",
			Email:             "old.user@example.test",
			Enabled:           false,
		},
	}

	cases := []struct {
		agent      string
		wantSAM    string
		wantMethod string
		wantConf   string
	}{
		{agent: "wblahn", wantSAM: "WBLAHN", wantMethod: "sam_exact", wantConf: "exact"},
		{agent: "wibke.blahnik@example.test", wantSAM: "WBLAHN", wantMethod: "upn_exact", wantConf: "exact"},
		{agent: "blahnik", wantSAM: "WBLAHN", wantMethod: "surname_exact", wantConf: "high"},
		{agent: "ako", wantSAM: "AKOELS", wantMethod: "initials_prefix", wantConf: "medium"},
		{agent: "olduser", wantSAM: "olduser", wantMethod: "sam_exact_disabled", wantConf: "low"},
		{agent: "unknown_xyz", wantSAM: "", wantMethod: "unmatched", wantConf: "none"},
	}

	for _, tc := range cases {
		got := MatchAgentCandidates(tc.agent, candidates)
		if got.User.SAMAccountName != tc.wantSAM || got.Method != tc.wantMethod || got.Confidence != tc.wantConf {
			t.Errorf("MatchAgentCandidates(%q) = {sam=%q method=%q conf=%q}, want {sam=%q method=%q conf=%q}",
				tc.agent, got.User.SAMAccountName, got.Method, got.Confidence,
				tc.wantSAM, tc.wantMethod, tc.wantConf)
		}
	}
}
