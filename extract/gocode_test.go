package extract_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/donseba/go-translator/v2/extract"
)

// described are the messages and warnings of catalog, one line each.
func described(catalog *extract.Catalog) []string {
	var lines []string

	for _, message := range catalog.Messages {
		lines = append(lines, message.String())
	}

	for _, warning := range catalog.Warnings {
		lines = append(lines, "warning "+warning.String())
	}

	return lines
}

func TestGoExtract(t *testing.T) {
	const file = `package web

import "fmt"

//line other.go:100
func page(tr Translator, loc Localizer, name string) {
	tr.Tl(loc, "Hello, %s", name)
	s.site.tr.Tn(loc, "%d file", "%d files", 2, 2)
	tr.Ctl(loc, "menu", ` + "`Open \"it\"`" + `)
	tr.Ctn(loc, "inbox", "%d message", "%d messages", 1, 1)
	tr.Tl(loc, "A long text " +
		("in " + "parts"))
	tr.Tl(loc, tr.Tl(loc, "inside"))
	fmt.Println("not this")
	(tr.Tl)(loc, "Hello, %s", name)
	tr.Tl(loc)
	tr.Tl(loc, 'x')
	tr.Tl(loc, "")
	func() { Tl(loc, "in a function") }()
}
`

	catalog, err := extract.GoExtractor{}.Extract(extract.Source{Name: "page.go", Text: file})
	if err != nil {
		t.Fatal(err)
	}

	const dynamic = " has a text that is not a literal string; add each possible text to the catalog, see Texts"

	want := []string{
		`"Hello, %s" (page.go:7)`,
		`"%d file" / "%d files" (page.go:8)`,
		`[menu] "Open \"it\"" (page.go:9)`,
		`[inbox] "%d message" / "%d messages" (page.go:10)`,
		`"A long text in parts" (page.go:11)`,
		`"inside" (page.go:13)`,
		`"in a function" (page.go:19)`,
		"warning page.go:13: Tl" + dynamic,
		"warning page.go:16: Tl has fewer arguments than its texts need",
		"warning page.go:17: Tl" + dynamic,
		"warning page.go:18: a text is empty and is left out",
	}

	if got := described(catalog); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	if got := catalog.Messages[0].References; !slices.Equal(got, []string{"page.go:7", "page.go:15"}) {
		t.Errorf("references %v", got)
	}
}

func TestGoExtractFunctionsAndTags(t *testing.T) {
	const file = `package web

type input struct {
	Name  string ` + "`form:\"input\" label:\"First \\\"name\\\"\" requiredMsg:\"Fill in a name\" placeholder:\"\"`" + `
	Other string ` + "`json:\"other\"`" + `
	Wrong string "label"
}

func check() error {
	l.T("Saved").Then("x").T("Again")
	return invalid("name", "Fill in a name")
}
`

	catalog, err := extract.GoExtractor{
		Functions: map[string]extract.Function{"T": {}, "invalid": {Skip: 1}},
		Tags:      []string{"label", "placeholder", "*Msg"},
	}.Extract(extract.Source{Name: "input.go", Text: file})
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		`"First \"name\"" (input.go:4)`, `"Fill in a name" (input.go:4)`, `"Saved" (input.go:10)`, `"Again" (input.go:10)`,
	}

	if got := described(catalog); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGoExtractErrors(t *testing.T) {
	if _, err := (extract.GoExtractor{}).Extract(extract.Source{Name: "bad.go", Text: "package"}); err == nil ||
		!strings.Contains(err.Error(), "bad.go") {
		t.Errorf("a file that does not parse: %v", err)
	}

	if _, err := (extract.GoExtractor{Tags: []string{"["}}).Extract(); err == nil {
		t.Error("a pattern that is none is fine")
	}
}

func TestGoFiles(t *testing.T) {
	code := &fstest.MapFile{Data: []byte("package x")}

	sources, err := extract.GoFiles(fstest.MapFS{
		"web/b.go": code, "a.go": code, "a_test.go": code, "vendor/v.go": code, "web/testdata/t.go": code,
		".git/g.go": code, "_old/o.go": code, "page.gohtml": code,
	})
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, source := range sources {
		names = append(names, source.Name)
	}

	if !slices.Equal(names, []string{"a.go", "web/b.go"}) {
		t.Errorf("files %v", names)
	}

	if sources, err := extract.GoFiles(nil); sources != nil || err != nil {
		t.Errorf("no file system: %v, %v", sources, err)
	}
}
