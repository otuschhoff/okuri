package web

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/docs"
)

func TestHelpAndTrackingExceptionsEndpointsConformity(t *testing.T) {
	t.Parallel()
	handler, sessions := newSettingsTestServer(t, true)
	viewerCookie, _ := makeSessionAuth(t, sessions, auth.RoleViewer)

	// Unauthenticated rejected with 401.
	for _, path := range []string{"/api/help", "/api/help/shipping-and-carrier-dispatch", "/api/tracking-ids/exceptions"} {
		if rec := doAuthedGET(t, handler, nil, path); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without auth = %d, want 401", path, rec.Code)
		}
	}

	// GET /api/help returns embedded help articles.
	recList := doAuthedGET(t, handler, viewerCookie, "/api/help")
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /api/help = %d: %s", recList.Code, recList.Body.String())
	}
	var articles []docs.HelpArticle
	if err := json.Unmarshal(recList.Body.Bytes(), &articles); err != nil || len(articles) == 0 {
		t.Fatalf("unexpected help articles: %+v err=%v", articles, err)
	}

	// GET /api/help/shipping-and-carrier-dispatch returns full markdown.
	recDoc := doAuthedGET(t, handler, viewerCookie, "/api/help/shipping-and-carrier-dispatch")
	if recDoc.Code != http.StatusOK {
		t.Fatalf("GET /api/help/shipping-and-carrier-dispatch = %d", recDoc.Code)
	}
	var art docs.HelpArticle
	if err := json.Unmarshal(recDoc.Body.Bytes(), &art); err != nil || art.Markdown == "" {
		t.Fatalf("unexpected help article detail: %+v err=%v", art, err)
	}

	// Unknown / traversal slug returns 404.
	if rec404 := doAuthedGET(t, handler, viewerCookie, "/api/help/does-not-exist"); rec404.Code != http.StatusNotFound {
		t.Errorf("GET /api/help/does-not-exist = %d, want 404", rec404.Code)
	}

	// GET /api/tracking-ids/exceptions gracefully returns empty list when v2 store is unconfigured.
	recExc := doAuthedGET(t, handler, viewerCookie, "/api/tracking-ids/exceptions")
	if recExc.Code != http.StatusOK {
		t.Fatalf("GET /api/tracking-ids/exceptions = %d: %s", recExc.Code, recExc.Body.String())
	}
}
