package extract

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"text/template/parse"
)

// DefaultGoFunctions returns the methods of a Translator that translate, which
// each take a localizer before their texts: Tl, Tn, Ctl and Ctn.
//
// The map is new on every call, so it can be changed before it is given to a
// GoExtractor.
func DefaultGoFunctions() map[string]Function {
	return map[string]Function{
		"Tl":  {Skip: 1},
		"Tn":  {Skip: 1, Plural: true},
		"Ctl": {Skip: 1, Context: true},
		"Ctn": {Skip: 1, Context: true, Plural: true},
	}
}

// GoExtractor finds the texts that Go code translates: those of the calls of
// Functions and those of the struct tags in Tags. The zero value looks for
// DefaultGoFunctions.
//
// The code is parsed and not compiled, so a function is known by its name
// alone: "Tl" is any function or method called Tl, of any package or type.
type GoExtractor struct {
	// Functions are the functions and methods to look for, by name without
	// package or receiver. The texts may be anywhere among the arguments:
	// Skip counts those before them, so invalid(field, "Fill in a name")
	// is Function{Skip: 1}. Nil means DefaultGoFunctions.
	Functions map[string]Function

	// Tags are the keys of struct tags whose value is a text, such as
	// "label" for `label:"First name"`. A * stands for any characters:
	// "*Msg" is every key that ends in Msg. An empty value is left out.
	Tags []string
}

// Extract finds the texts in sources, Go files, and returns them as a catalog,
// as Extractor.Extract does for templates. Add its messages to that catalog
// for one of the whole application:
//
//	catalog.Add(code.Messages...)
//
// A text is a literal string, or several joined with +. A call with another
// text, such as a variable, gives a warning. In Go that is often as it should
// be: the text then comes from a list, which the application adds with Texts.
//
// A file that does not parse is an error naming its source.
func (x GoExtractor) Extract(sources ...Source) (*Catalog, error) {
	functions := x.Functions
	if functions == nil {
		functions = DefaultGoFunctions()
	}

	for _, pattern := range x.Tags {
		if _, err := path.Match(pattern, ""); err != nil {
			return nil, fmt.Errorf("extract tag %q: %w", pattern, err)
		}
	}

	scan := goScanner{scanner: scanner{functions: functions}, tags: x.Tags}

	for index, source := range sources {
		if err := scan.file(index, source); err != nil {
			return nil, err
		}
	}

	return scan.catalog(len(sources)), nil
}

// GoFiles returns the Go files in fsys as sources, named by their path in
// fsys, in lexical order. Like the go command it leaves out the directories
// vendor and testdata and those that start with a point or an underscore. It
// leaves out tests too. A nil fsys has no sources.
func GoFiles(fsys fs.FS) ([]Source, error) {
	if fsys == nil {
		return nil, nil
	}

	var sources []Source

	err := fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		base := entry.Name()

		if entry.IsDir() {
			if name != "." && (base == "vendor" || base == "testdata" || strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_")) {
				return fs.SkipDir
			}

			return nil
		}

		if !strings.HasSuffix(base, ".go") || strings.HasSuffix(base, "_test.go") {
			return nil
		}

		text, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}

		sources = append(sources, Source{Name: name, Text: string(text)})

		return nil
	})
	if err != nil {
		return nil, err
	}

	return sources, nil
}

// goScanner collects the texts of Go files.
type goScanner struct {
	scanner

	tags []string
}

// place is where in the sources something is found.
type place struct {
	source int
	pos    parse.Pos
	ref    string
}

// file collects the texts of one file.
func (s *goScanner) file(index int, source Source) error {
	files := token.NewFileSet()

	file, err := parser.ParseFile(files, source.Name, source.Text, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("extract %s: %w", source.Name, err)
	}

	at := func(node ast.Node) place {
		// The real line, also in a file with //line comments.
		position := files.PositionFor(node.Pos(), false)

		return place{index, parse.Pos(position.Offset), fmt.Sprintf("%s:%d", source.Name, position.Line)}
	}

	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.CallExpr:
			// A chain of calls starts at one place; its names do not.
			if name := called(node); name != nil {
				s.call(at(name), name.Name, node.Args)
			}

		case *ast.Field:
			if node.Tag != nil {
				s.tag(at(node.Tag), node.Tag.Value)
			}
		}

		return true
	})

	return nil
}

// called is the name of the function or method call calls, or nil for one
// without a name.
func called(call *ast.CallExpr) *ast.Ident {
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		return function
	case *ast.SelectorExpr:
		return function.Sel
	default:
		return nil
	}
}

// call records a call of name with args when it is one of the functions.
func (s *goScanner) call(at place, name string, args []ast.Expr) {
	function, ok := s.functions[name]
	if !ok {
		return
	}

	count := function.texts()

	if len(args) < function.Skip+count {
		s.warn(at, name+" has fewer arguments than its texts need")

		return
	}

	texts := make([]string, count)

	for i, arg := range args[function.Skip : function.Skip+count] {
		text, ok := literal(arg)
		if !ok {
			s.warn(at, name+" has a text that is not a literal string; add each possible text to the catalog, see Texts")

			return
		}

		texts[i] = text
	}

	message := Message{References: []string{at.ref}}

	if function.Context {
		message.Context, texts = texts[0], texts[1:]
	}

	message.ID = texts[0]

	if function.Plural {
		message.Plural = texts[1]
	}

	s.add(at, message)
}

// literal is the text of a literal string, or of several joined with +.
func literal(expression ast.Expr) (string, bool) {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.BasicLit:
		if expression.Kind != token.STRING {
			return "", false
		}

		text, err := strconv.Unquote(expression.Value)

		return text, err == nil

	case *ast.BinaryExpr:
		if expression.Op != token.ADD {
			return "", false
		}

		left, okLeft := literal(expression.X)
		right, okRight := literal(expression.Y)

		return left + right, okLeft && okRight

	default:
		return "", false
	}
}

// tag records the texts of a struct tag, in the form reflect.StructTag reads.
func (s *goScanner) tag(at place, quoted string) {
	tag, err := strconv.Unquote(quoted)
	if err != nil {
		return
	}

	for {
		key, rest, ok := strings.Cut(strings.TrimLeft(tag, " "), ":")
		if !ok {
			return
		}

		value, err := strconv.QuotedPrefix(rest)
		if err != nil {
			return
		}

		tag = rest[len(value):]

		if text, err := strconv.Unquote(value); err == nil && text != "" && s.isText(key) {
			s.add(at, Message{ID: text, References: []string{at.ref}})
		}
	}
}

// isText reports whether the values of key are texts.
func (s *goScanner) isText(key string) bool {
	return slices.ContainsFunc(s.tags, func(pattern string) bool {
		ok, _ := path.Match(pattern, key)

		return ok
	})
}

// add records a message.
func (s *goScanner) add(at place, message Message) {
	s.found = append(s.found, found{source: at.source, pos: at.pos, message: message})
}

// warn records a call whose texts cannot be extracted.
func (s *goScanner) warn(at place, problem string) {
	s.found = append(s.found, found{
		source: at.source, pos: at.pos, warning: &Warning{Reference: at.ref, Problem: problem},
	})
}
