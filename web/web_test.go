package web

import (
	"bytes"
	"io"
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedUIContainsRequiredFiles(t *testing.T) {
	files := []string{
		"index.html", "header.md", "footer.md", "menu.json",
		"pages/overview.md", "pages/domains.md", "pages/registrars.md", "pages/deadlines.md", "pages/manual.md", "pages/stats.md",
		"assets/js/config.js", "assets/js/core.js", "assets/js/domain-list.js", "assets/js/archive.js", "assets/css/tokens.css", "assets/css/app.css", "assets/css/fonts.css",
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
