package docs_test

import (
	"strings"
	"testing"

	"github.com/otuschhoff/okuri/docs"
)

func TestEmbeddedHelpArticles(t *testing.T) {
	t.Parallel()

	list := docs.ListHelpArticles()
	if len(list) == 0 {
		t.Fatalf("expected at least one embedded help article in docs/help/")
	}
	found := false
	for _, a := range list {
		if a.Slug == "shipping-and-carrier-dispatch" {
			found = true
			if a.Title == "" || a.Summary == "" {
				t.Errorf("expected title and summary on article: %+v", a)
			}
			if a.Markdown != "" {
				t.Errorf("ListHelpArticles should omit markdown body")
			}
		}
	}
	if !found {
		t.Fatalf("missing shipping-and-carrier-dispatch article in %+v", list)
	}

	art, ok := docs.GetHelpArticle("shipping-and-carrier-dispatch")
	if !ok || !strings.Contains(art.Markdown, "Billable Weight") {
		t.Fatalf("GetHelpArticle returned unexpected content: ok=%v len=%d", ok, len(art.Markdown))
	}

	// Path traversal & missing slugs must return false safely.
	for _, bad := range []string{"", "../design-spec", "help/shipping-and-carrier-dispatch", "nonexistent", "a.b"} {
		if _, exists := docs.GetHelpArticle(bad); exists {
			t.Errorf("GetHelpArticle(%q) should have returned false", bad)
		}
	}
}
