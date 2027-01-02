package coverage

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"lydite/lydite/internal/annotation"
	"lydite/lydite/internal/gitdiff"
	"lydite/lydite/internal/runner"
	"lydite/lydite/internal/treesitter"
)

// Gaps is the source a component's reports leave unmeasured while the rest of
// the component is measured. None of it is in Lines, Hits or Executed.
type Gaps struct {
	// Unreadable names each Kotlin file a report covers and the grammar could
	// not parse, relative to the scan root.
	Unreadable []string
	// Unattributed says, for each source file a report names that is not
	// exactly one file of the component, what was found instead.
	Unattributed []string
	// Modules names each module directory holding Kotlin or Java sources that
	// no report mentions, relative to the scan root.
	Modules []string
	// Silent is the source files of Modules, relative to the scan root. Each
	// file belongs to its nearest module, so a file under a directory in
	// Modules may be in a nested module that was reported, and is not here.
	Silent []string
}

// Hold reports whether a gap is why the reports list no line of file, given
// relative to the scan root. An unattributed source is known by its file name
// alone, so every file of that name counts as in the gap, unless elsewhere says
// it is another's or excluded.
//
// It answers for a file the data lacks. One the data holds may share its name
// with an unattributed source.
func (g Gaps) Hold(file string, elsewhere func(string) bool) bool {
	return slices.Contains(g.Silent, file) || slices.Contains(g.Unreadable, file) ||
		!elsewhere(file) && slices.ContainsFunc(g.Unattributed, func(entry string) bool {
			source, _, _ := strings.Cut(entry, ": ")
			return path.Base(source) == path.Base(file)
		})
}

// koverSource is one <sourcefile>: a file name with no directory, and the
// lines that hold instructions.
type koverSource struct {
	Name  string `xml:"name,attr"`
	Lines []struct {
		Nr int `xml:"nr,attr"`
		Ci int `xml:"ci,attr"`
	} `xml:"line"`
}

// lines is the numbers of the lines src lists.
func (src koverSource) lines() map[int]bool {
	out := make(map[int]bool, len(src.Lines))
	for _, line := range src.Lines {
		out[line.Nr] = true
	}
	return out
}

// koverPackage is one <package>, its name spelled with slashes.
type koverPackage struct {
	Name    string        `xml:"name,attr"`
	Sources []koverSource `xml:"sourcefile"`
}

// MeasureKover reads the Kover XML reports, given relative to the component's
// directory, as one measurement.
//
// A line several reports list is one line, covered when any of them covers it,
// so a merged report beside the reports it merges adds nothing. A report that
// cannot be read fails the whole, since the rest would be taken for everything
// the run measured.
//
// elsewhere, when not nil, says which files, relative to the scan root, the
// component's reports are not expected to cover. They are left out of the
// modules no report mentions. A report naming one is still credited, unless
// another file the entry can be is the component's own.
func MeasureKover(ctx context.Context, root, dir string, reports []string, elsewhere func(string) bool) (Report, error) {
	unitDir := filepath.Join(root, filepath.FromSlash(dir))
	tracked, err := gitdiff.Tracked(ctx, unitDir)
	if err != nil {
		return Report{}, fmt.Errorf("listing the source files the Kover reports name: %w", err)
	}
	k := newKoverReader(unitDir, relDir(dir), tracked, elsewhere)
	for _, report := range reports {
		if err := k.read(report); err != nil {
			// The build names its reports and the change's author the source
			// files, and an os error repeats either name.
			return Report{}, errors.New(gitdiff.Reportable(fmt.Sprintf("reading the coverage report at %s: %v", path.Join(k.prefix, report), err)))
		}
	}
	k.settle()
	return k.report(), nil
}

// koverReader folds reports into out. Paths are relative to the component's
// directory, except the keys of out and unreadable, which carry prefix.
type koverReader struct {
	unitDir, prefix string
	// elsewhere is MeasureKover's, nil when no file is another's.
	elsewhere func(string) bool
	out       Report
	// byName is the component's files that are not test code, by base name.
	// Kover leaves test source sets out of a report, so a test file of the
	// same name and package is never the one meant.
	byName map[string][]string
	// buildDirs is the directories holding a Gradle build script, which is
	// what makes a directory a module.
	buildDirs map[string]bool
	// packages caches the package each file declares, and declared what each
	// file a line was attributed to declares about coverage.
	packages map[string]string
	declared map[string]exclusions
	// unreadable, unmatched and ambiguous are keyed by the file they are
	// about, so a second report naming it adds nothing.
	unreadable, unmatched map[string]bool
	ambiguous             map[string][]string
	// mismatched is the reason each entry settle refused was refused for.
	mismatched map[string]bool
	// seen is each module a report names a file of.
	seen map[string]bool
	// own is the lines each report of a file's own module lists for it, and
	// held the entries of other modules' reports, which settle compares.
	own  map[string][]map[int]bool
	held []heldEntry
}

// heldEntry is an entry whose only candidate is file, outside module, the
// module whose report lists it.
type heldEntry struct {
	module, entry, file string
	src                 koverSource
}

func newKoverReader(unitDir, prefix string, tracked []string, elsewhere func(string) bool) *koverReader {
	k := &koverReader{unitDir: unitDir, prefix: prefix, elsewhere: elsewhere,
		out:    Report{Hits: LineHits{}, Executed: LineHits{}},
		byName: map[string][]string{}, buildDirs: map[string]bool{},
		packages: map[string]string{}, declared: map[string]exclusions{},
		unreadable: map[string]bool{}, unmatched: map[string]bool{},
		ambiguous: map[string][]string{}, mismatched: map[string]bool{},
		seen: map[string]bool{}, own: map[string][]map[int]bool{}}
	for _, file := range tracked {
		dir, base := path.Split(file)
		dir = path.Clean(dir)
		// Beside the default name, a build may name each script after its
		// module's directory.
		if stem, ok := strings.CutSuffix(strings.TrimSuffix(base, ".kts"), ".gradle"); ok && (stem == "build" || stem == path.Base(dir)) {
			k.buildDirs[dir] = true
		}
		if !treesitter.Kotlin.TestFile(file) {
			k.byName[base] = append(k.byName[base], file)
		}
	}
	return k
}

// module is the nearest directory above file holding a build script, or the
// component's own directory when none does.
func (k *koverReader) module(file string) string {
	dir := path.Dir(file)
	for dir != "." && !k.buildDirs[dir] {
		dir = path.Dir(dir)
	}
	return dir
}

// read folds one report in. encoding/xml expands no entity a document
// declares and fetches nothing it names, and a document cut short is an error.
func (k *koverReader) read(report string) error {
	f, err := os.Open(filepath.Join(k.unitDir, filepath.FromSlash(report))) // #nosec G304 -- a report runner.FindReports found under the component's own directory
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	module := k.module(report)
	dec, rooted := xml.NewDecoder(f), false
	for {
		tok, err := dec.Token()
		if err == io.EOF && rooted {
			return nil
		}
		if err != nil {
			return err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if !rooted && start.Name.Local != "report" {
			return fmt.Errorf("its root element is %q, not the \"report\" Kover writes", start.Name.Local)
		}
		rooted = true
		if start.Name.Local != "package" {
			continue
		}
		var pkg koverPackage
		if err := dec.DecodeElement(&pkg, &start); err != nil {
			return err
		}
		for _, src := range pkg.Sources {
			if err := k.attribute(module, pkg.Name, src); err != nil {
				return err
			}
		}
	}
}

// attribute credits one source file's lines to the one file of the component
// it can be, and records why when there is not exactly one.
func (k *koverReader) attribute(module, pkg string, src koverSource) error {
	entry := path.Join(pkg, src.Name)
	files, err := k.candidates(module, strings.ReplaceAll(pkg, "/", "."), src.Name)
	if err != nil {
		return err
	}
	for _, file := range files {
		k.seen[k.module(file)] = true
	}
	own := len(files) == 1 && k.module(files[0]) == module
	if own {
		k.own[files[0]] = append(k.own[files[0]], src.lines())
	}
	switch {
	case len(src.Lines) == 0:
		return nil
	case len(files) == 0:
		k.unmatched[entry] = true
		return nil
	case len(files) > 1:
		all := slices.Sorted(slices.Values(slices.Concat(k.ambiguous[entry], files)))
		k.ambiguous[entry] = slices.Compact(all)
		return nil
	}
	if _, ok, err := k.exclusions(files[0], path.Join(k.prefix, files[0])); err != nil || !ok {
		return err
	}
	if !own {
		k.held = append(k.held, heldEntry{module, entry, files[0], src})
		return nil
	}
	k.credit(files[0], src)
	return nil
}

// settle credits each held entry, unless the file's own module reports other
// lines for it. A module writes a report per variant, and another module's may
// aggregate one variant or all, so the lines are compared with each report's
// and with their union. A module that compiles a generated file git does not list has
// an entry whose only candidate is another module's file of that name and
// package, and its lines are not that file's. A file its own module's report
// does not name has nothing to compare, and is credited.
func (k *koverReader) settle() {
	for _, h := range k.held {
		lines, own, union := h.src.lines(), k.own[h.file], map[int]bool{}
		for _, listed := range own {
			maps.Copy(union, listed)
		}
		same := func(listed map[int]bool) bool { return maps.Equal(listed, lines) }
		if len(own) > 0 && !same(union) && !slices.ContainsFunc(own, same) {
			k.mismatched[fmt.Sprintf("%s: the report of module %s lists other lines than the module holding %s does", h.entry, h.module, h.file)] = true
			continue
		}
		k.credit(h.file, h.src)
	}
}

// credit folds src's lines into file, whose exclusions are already read.
func (k *koverReader) credit(file string, src koverSource) {
	key, excluded := path.Join(k.prefix, file), k.declared[file]
	if k.out.Executed[key] == nil {
		k.out.Hits[key], k.out.Executed[key] = map[int]int{}, map[int]int{}
	}
	for _, line := range src.Lines {
		k.out.Executed[key][line.Nr] = max(k.out.Executed[key][line.Nr], line.Ci)
		if !excluded.Lines[line.Nr] {
			k.out.Hits[key][line.Nr] = max(k.out.Hits[key][line.Nr], line.Ci)
		}
	}
}

// candidates is the files name can be, declared in package pkg: those of the
// report's own module, or of the whole component when that module has none.
//
// A module's directory includes the modules nested in it, because the report
// of a module above others may be the merged one, and a file of the same name
// in each is then the same entry. Of several files, those elsewhere claims are
// left out while another remains.
func (k *koverReader) candidates(module, pkg, name string) ([]string, error) {
	var own, all []string
	for _, file := range k.byName[name] {
		in, err := k.packageOf(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue // in git's index and deleted from the working tree
		}
		if err != nil {
			return nil, err
		}
		if in != pkg {
			continue
		}
		all = append(all, file)
		if module == "." || strings.HasPrefix(file, module+"/") {
			own = append(own, file)
		}
	}
	files := all
	if len(own) > 0 {
		files = own
	}
	if k.elsewhere != nil {
		kept := slices.DeleteFunc(slices.Clone(files), func(file string) bool { return k.elsewhere(path.Join(k.prefix, file)) })
		if len(kept) > 0 {
			return kept, nil
		}
	}
	return files, nil
}

// packageSegment is one name of a dotted package.
const packageSegment = "(?:`[^`\n]+`|[\\p{L}_][\\p{L}\\p{N}_]*)"

// packageHeader is the `package` keyword of a Kotlin or Java file and the name
// after it. The other alternatives consume the comments, literals and quoted
// names that could hold the word; in code it is a keyword and appears nowhere
// else.
var packageHeader = regexp.MustCompile(`(?s)//[^\n]*|/\*.*?\*/|""".*?"""|"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)+'|` +
	"`[^`\n]*`|\\bpackage\\s+(" + packageSegment + `(?:\s*\.\s*` + packageSegment + `)*)`)

// packageOf is the package a file declares, empty for the default one. It is
// read from the text, because a file the grammar cannot parse still has to be
// found for its lines to be reported as unreadable.
func (k *koverReader) packageOf(file string) (string, error) {
	if pkg, ok := k.packages[file]; ok {
		return pkg, nil
	}
	src, err := os.ReadFile(filepath.Join(k.unitDir, filepath.FromSlash(file))) // #nosec G304 -- a file git lists under the component's own directory
	if err != nil {
		return "", err
	}
	pkg := ""
	for _, m := range packageHeader.FindAllSubmatch(src, -1) {
		if len(m[1]) > 0 {
			pkg = strings.ReplaceAll(strings.Join(strings.Fields(string(m[1])), ""), "`", "")
			break
		}
	}
	k.packages[file] = pkg
	return pkg, nil
}

// exclusions is what file declares about coverage, and false when the grammar
// cannot read it: a declaration in it would go unseen, so none of its lines
// are measured. A file lydite holds no grammar for, a Java one beside the
// Kotlin, is measured and declares nothing.
func (k *koverReader) exclusions(file, key string) (exclusions, bool, error) {
	if ex, ok := k.declared[file]; ok || k.unreadable[key] {
		return ex, ok, nil
	}
	var ex exclusions
	if _, ok := treesitter.GrammarFor(runner.Kotlin, file); ok {
		src, err := os.ReadFile(filepath.Join(k.unitDir, filepath.FromSlash(file))) // #nosec G304 -- a file git lists under the component's own directory
		if err != nil {
			return exclusions{}, false, err
		}
		declared, err := treesitter.DeclaredExclusions(runner.Kotlin, key, src, annotation.Coverage)
		var unparsed treesitter.ErrUnparsed
		if errors.As(err, &unparsed) {
			k.unreadable[key] = true
			return exclusions{}, false, nil
		}
		if err != nil {
			return exclusions{}, false, err
		}
		ex.Lines = declared.Lines()
		k.out.Unused = append(k.out.Unused, named(key, declared.Unused)...)
	}
	k.declared[file] = ex
	return ex, true, nil
}

// report counts what was folded, and names what was not.
func (k *koverReader) report() Report {
	for _, lines := range k.out.Hits {
		for _, ci := range lines {
			k.out.Lines.Total++
			if ci > 0 {
				k.out.Lines.Covered++
			}
		}
	}
	gaps := &k.out.Gaps
	gaps.Unreadable = slices.Sorted(maps.Keys(k.unreadable))
	for _, entry := range slices.Sorted(maps.Keys(k.unmatched)) {
		gaps.Unattributed = append(gaps.Unattributed, entry+": no file git lists in the component has that name and package")
	}
	for _, entry := range slices.Sorted(maps.Keys(k.ambiguous)) {
		// A merged report names a file two modules share once, and the
		// modules' own reports tell the two apart. Nothing is lost when every
		// candidate was settled there.
		files := k.ambiguous[entry]
		if slices.ContainsFunc(files, func(file string) bool {
			key := path.Join(k.prefix, file)
			return k.out.Executed[key] == nil && !k.unreadable[key]
		}) {
			gaps.Unattributed = append(gaps.Unattributed,
				fmt.Sprintf("%s: %d files have that name and package: %s", entry, len(files), strings.Join(files, ", ")))
		}
	}
	gaps.Unattributed = append(gaps.Unattributed, slices.Sorted(maps.Keys(k.mismatched))...)
	silent := map[string]bool{}
	for name, files := range k.byName {
		if !slices.Contains(runner.ReportExtsFor(runner.Kotlin), path.Ext(name)) {
			continue
		}
		for _, file := range files {
			key, module := path.Join(k.prefix, file), k.module(file)
			if k.seen[module] || (k.elsewhere != nil && k.elsewhere(key)) {
				continue
			}
			silent[path.Join(k.prefix, module)] = true
			gaps.Silent = append(gaps.Silent, key)
		}
	}
	slices.Sort(gaps.Silent)
	gaps.Modules = slices.Sorted(maps.Keys(silent))
	return k.out
}
