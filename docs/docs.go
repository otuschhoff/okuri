// Package docs embeds user-facing markdown help guides under docs/help/ directly into
// the okuri binary so the embedded In-App Help Center works offline with zero filesystem
// dependencies.
package docs

import (
	"embed"
	"io/fs"
	"path"
	"sort"
	"strings"
)

//go:embed help/*.md
var helpFS embed.FS

// HelpArticle describes one embedded user guide under docs/help/.
type HelpArticle struct {
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Markdown string `json:"markdown,omitempty"`
}

// ListHelpArticles returns metadata for all embedded markdown help guides sorted by title.
func ListHelpArticles() []HelpArticle {
	entries, err := fs.ReadDir(helpFS, "help")
	if err != nil {
		return []HelpArticle{}
	}
	out := make([]HelpArticle, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
			continue
		}
		slug := strings.TrimSuffix(entry.Name(), path.Ext(entry.Name()))
		if art, ok := GetHelpArticle(slug); ok {
			art.Markdown = ""
			out = append(out, art)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Title < out[j].Title
	})
	return out
}

// GetHelpArticle returns a single embedded help article by slug (filename without .md).
// Rejects path traversal attempts so callers can safely pass URL path parameters.
func GetHelpArticle(slug string) (HelpArticle, bool) {
	clean := strings.TrimSpace(slug)
	if clean == "" || strings.ContainsAny(clean, `/\.`) {
		return HelpArticle{}, false
	}
	raw, err := helpFS.ReadFile("help/" + clean + ".md")
	if err != nil {
		return HelpArticle{}, false
	}
	md := string(raw)
	title, summary := extractHeadingAndSummary(md, clean)
	return HelpArticle{
		Slug:     clean,
		Title:    title,
		Summary:  summary,
		Markdown: md,
	}, true
}

func extractHeadingAndSummary(md, fallback string) (string, string) {
	title := fallback
	summary := ""
	for rawLine := range strings.SplitSeq(md, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "# ") && title == fallback {
			title = strings.TrimSpace(strings.TrimPrefix(line, "# "))
			continue
		}
		if !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "```") && !strings.HasPrefix(line, "|") && !strings.HasPrefix(line, "---") {
			summary = line
			break
		}
	}
	return title, summary
}
