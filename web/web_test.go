package web

import (
	"bytes"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedUIContainsRequiredFiles(t *testing.T) {
	t.Parallel()
	files := []string{
		"index.html", "header.md", "footer.md", "menu.json",
		"404.md", "pages/add-domain.md",
		"pages/overview.md", "pages/domains.md", "pages/registrars.md", "pages/deadlines.md", "pages/manual.md", "pages/stats.md",
		"assets/js/config.js", "assets/js/core.js", "assets/js/core-list.js", "assets/js/core-forms.js", "assets/js/core-widgets.js", "assets/js/domain-list.js", "assets/js/archive.js", "assets/js/updated.js", "assets/css/tokens.css", "assets/css/app.css", "assets/css/fonts.css",
		"assets/fonts/inter/InterVariable.woff2", "assets/fonts/inter/LICENSE.txt",
		"assets/fonts/jetbrains-mono/JetBrainsMono-Regular.woff2", "assets/fonts/jetbrains-mono/LICENSE.txt",
		"lib/markdown-pages/markdown-pages.js", "lib/markdown-pages/LICENSE",
		"lib/markdown-pages/assets/vendor/showdown/showdown.min.js",
		"lib/markdown-pages/assets/vendor/dompurify/purify.min.js",
		"lib/markdown-pages/assets/vendor/showdown-forms/showdown-forms.js",
	}
	for _, name := range files {
		// Act
		_, err := fs.Stat(FS(), name)

		// Assert
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestWithHeaderNoteAddsTheNoteInsideTheHeader(t *testing.T) {
	t.Parallel()
	// Arrange
	note := `<span class="dh-header-note">note</span>`

	// Act
	ui, err := WithHeaderNote(FS(), note)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	header, err := fs.ReadFile(ui, "header.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.TrimSpace(string(header)), note+"\n</div>") {
		t.Errorf("header.md = %s", header)
	}
	original, _ := fs.ReadFile(FS(), "header.md")
	if strings.Contains(string(original), note) {
		t.Error("embedded header.md changed")
	}
}

func TestWithHeaderNoteServesOtherFilesUnchanged(t *testing.T) {
	t.Parallel()
	// Arrange
	ui, err := WithHeaderNote(FS(), "<span>note</span>")
	if err != nil {
		t.Fatal(err)
	}

	// Act
	got, errGot := fs.ReadFile(ui, "footer.md")
	want, errWant := fs.ReadFile(FS(), "footer.md")

	// Assert
	if errGot != nil || errWant != nil || !bytes.Equal(got, want) {
		t.Errorf("footer.md = %q, %v; want %q, %v", got, errGot, want, errWant)
	}
}

func TestWithHeaderNoteFileIsARegularSeekableFile(t *testing.T) {
	t.Parallel()
	// Arrange
	ui, err := WithHeaderNote(FS(), "<span>note</span>")
	if err != nil {
		t.Fatal(err)
	}

	// Act
	f, err := ui.Open("header.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()

	// Assert
	if err != nil || !info.Mode().IsRegular() || info.Name() != "header.md" || info.Size() == 0 {
		t.Fatalf("info = %v, err = %v", info, err)
	}
	if _, ok := f.(io.ReadSeeker); !ok {
		t.Error("header.md is not an io.ReadSeeker")
	}
}

func TestWithFooterAddsFreshLinesOnEveryOpen(t *testing.T) {
	t.Parallel()
	// Arrange
	line := "<p>one</p>"
	ui, err := WithFooter(FS(), func() string { return line })
	if err != nil {
		t.Fatal(err)
	}

	// Act
	first, err1 := fs.ReadFile(ui, "footer.md")
	line = "<p>two</p>"
	second, err2 := fs.ReadFile(ui, "footer.md")

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	if !strings.Contains(string(first), "<p>one</p>\n</div>") || !strings.Contains(string(second), "<p>two</p>\n</div>") {
		t.Fatalf("first = %s\nsecond = %s", first, second)
	}
	if !strings.Contains(string(second), "footer-note") {
		t.Fatalf("footer note lost: %s", second)
	}
}

func TestWithFooterAndHeaderNoteStack(t *testing.T) {
	t.Parallel()
	ui, err := WithHeaderNote(FS(), "<span>note</span>")
	if err == nil {
		ui, err = WithFooter(ui, func() string { return "<p>build</p>" })
	}
	if err != nil {
		t.Fatal(err)
	}
	header, _ := fs.ReadFile(ui, "header.md")
	footer, _ := fs.ReadFile(ui, "footer.md")
	if !strings.Contains(string(header), "<span>note</span>") || !strings.Contains(string(footer), "<p>build</p>") {
		t.Fatalf("header = %s\nfooter = %s", header, footer)
	}
}

func TestNotFoundPageLinksToTheOverviewAndTheDomainList(t *testing.T) {
	t.Parallel()
	page, err := fs.ReadFile(FS(), "404.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<a href=".">overview</a>`, `<a href="?page=domains">domain list</a>`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("404.md lacks %q:\n%s", want, page)
		}
	}
}

// Kein Skript blockiert das Rendern, und index.html lädt jede Datei unter
// assets/js/; eine neue Datei ohne Eintrag fiele sonst erst im Browser auf.
func TestIndexLoadsEveryScriptDeferred(t *testing.T) {
	t.Parallel()
	// Arrange
	index, err := fs.ReadFile(FS(), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	scripts, err := fs.Glob(FS(), "assets/js/*.js")
	if err != nil {
		t.Fatal(err)
	}
	tags := regexp.MustCompile(`<script[^>]*>`).FindAllString(string(index), -1)
	src := regexp.MustCompile(`src="([^"]+)"`)

	// Act
	loaded := map[string]bool{}
	for _, tag := range tags {
		if !strings.Contains(tag, " defer ") {
			t.Errorf("script without defer: %s", tag)
		}
		if m := src.FindStringSubmatch(tag); m != nil {
			loaded[m[1]] = true
		}
	}

	// Assert
	if strings.Contains(string(index), "<script>") {
		t.Error("inline script; the Content-Security-Policy allows none")
	}
	for _, name := range scripts {
		if !loaded[name] {
			t.Errorf("index.html does not load %s", name)
		}
	}
	if !loaded["lib/markdown-pages/markdown-pages.js"] {
		t.Error("index.html does not load markdown-pages.js")
	}
}
