package golang

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"
	"gopkg.in/yaml.v3"

	"lydite/lydite/internal/executil"
)

const (
	// golangciTemplateKey names a file goheader reads and quotes in its
	// message, which is published.
	golangciTemplateKey = "template-path"
	// golangciPathModeKey picks the directory ${base-path} stands for.
	golangciPathModeKey = "relative-path-mode"
)

// golangciRefusal is the failing result for a config golangci-lint must not be
// run under, and false for one it may be.
//
// No flag overrides a template path, so the config is read before the run. The
// detail never quotes the config, a decoder's error or the file a path names:
// each can hold text from outside the tree.
func golangciRefusal(config, dir, root string) (executil.Result, bool) {
	if config == "" {
		return executil.Result{}, false
	}
	err := checkGolangciTemplates(config, dir, root)
	if err == nil {
		return executil.Result{}, false
	}
	err = fmt.Errorf("golangci-lint was not run: %s: %w", filepath.Base(config), err)
	return executil.Result{Name: GateGolangciLint, Err: err, Detail: err.Error(), Crashed: true}, true
}

// checkGolangciTemplates refuses a config that does not decode, or that names
// a template which is not a regular file of the tree under root.
func checkGolangciTemplates(config, dir, root string) error {
	tree, err := decodeGolangciConfig(config)
	if err != nil {
		return err
	}
	modes := golangciValues(tree, golangciPathModeKey)
	for _, value := range golangciValues(tree, golangciTemplateKey) {
		if value == nil || value == "" {
			continue
		}
		path, ok := value.(string)
		// The TOML decoder here is not the one golangci-lint uses, and two
		// decoders can disagree about a line ending inside a string.
		if !ok || strings.ContainsFunc(path, unicode.IsControl) {
			return fmt.Errorf("%s is not a plain string", golangciTemplateKey)
		}
		path, err := golangciTemplatePath(path, modes, config, dir)
		if err != nil {
			return err
		}
		if !regularFileInTree(path, root) {
			return fmt.Errorf("%s does not name a regular file inside the scanned tree and outside .git", golangciTemplateKey)
		}
	}
	return nil
}

// decodeGolangciConfig reads config in the format its extension names, as
// golangci-lint does. YAML anchors and merge keys are expanded by the decoder.
func decodeGolangciConfig(config string) (map[string]any, error) {
	data, err := os.ReadFile(config) // #nosec G304 -- golangciConfig's own pick, which golangci-lint reads too
	if err != nil {
		return nil, errors.New("the config could not be read")
	}
	var tree map[string]any
	switch filepath.Ext(config) {
	case ".json":
		err = json.Unmarshal(data, &tree)
	case ".toml":
		err = toml.Unmarshal(data, &tree)
	case ".yaml", ".yml":
		err = yaml.Unmarshal(data, &tree)
	default:
		return nil, errors.New("the config is in no format lydite reads")
	}
	if err != nil {
		return nil, errors.New("the config does not decode")
	}
	return tree, nil
}

// golangciValues is every value in node held under key, at any depth.
//
// golangci-lint ignores a key's case, and reads a dotted key as the path it
// spells, so a key matches on its last dot-separated segment.
func golangciValues(node any, key string) []any {
	var out []any
	visit := func(k string, v any) {
		if strings.EqualFold(k[strings.LastIndex(k, ".")+1:], key) {
			out = append(out, v)
		}
		out = append(out, golangciValues(v, key)...)
	}
	switch n := node.(type) {
	case map[string]any:
		for k, v := range n {
			visit(k, v)
		}
	case map[any]any: // a YAML mapping with a key that is not a string
		for k, v := range n {
			visit(fmt.Sprint(k), v)
		}
	case []any:
		for _, v := range n {
			out = append(out, golangciValues(v, key)...)
		}
	case []map[string]any: // a TOML array of tables
		for _, v := range n {
			out = append(out, golangciValues(v, key)...)
		}
	}
	return out
}

// golangciTemplatePath is the file golangci-lint opens for value: relative to
// the component's directory it runs in, with a leading placeholder replaced.
//
// The parts are joined as text. filepath.Join would drop "link/.." where the
// kernel follows the link first.
func golangciTemplatePath(value string, modes []any, config, dir string) (string, error) {
	const configPath, basePath = "${config-path}", "${base-path}"
	unresolved := fmt.Errorf("%s uses a placeholder lydite cannot resolve; start it with %s/", golangciTemplateKey, configPath)

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", unresolved
	}
	if !strings.Contains(value, configPath) && !strings.Contains(value, basePath) {
		if filepath.IsAbs(value) {
			return value, nil
		}
		return absDir + string(filepath.Separator) + value, nil
	}

	placeholder, rest, _ := strings.Cut(value, "/")
	if strings.Contains(rest, configPath) || strings.Contains(rest, basePath) {
		return "", unresolved
	}
	// ${base-path} is the config's directory unless relative-path-mode says
	// otherwise. The other modes ask go or git, whose answers are not read here.
	if placeholder == basePath && !slices.ContainsFunc(modes, func(m any) bool { return m != nil && m != "" && m != "cfg" }) {
		placeholder = configPath
	}
	if placeholder != configPath {
		return "", unresolved
	}
	base, ok := golangciConfigDir(config, absDir)
	if !ok {
		return "", unresolved
	}
	return base + string(filepath.Separator) + rest, nil
}

// golangciConfigDir is the directory golangci-lint takes config to be in: that
// of the file a symlinked config points at.
//
// golangci-lint measures that directory from its resolved working directory
// and then applies the answer to the unresolved one. Where absDir goes through
// a symlink the two can name different directories, and there is no answer.
func golangciConfigDir(config, absDir string) (string, bool) {
	realConfig, err := filepath.EvalSymlinks(config)
	if err != nil {
		return "", false
	}
	realDir, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return "", false
	}
	base := filepath.Dir(realConfig)
	rel, err := filepath.Rel(realDir, base)
	if err != nil {
		return "", false
	}
	applied, err := filepath.EvalSymlinks(filepath.Join(absDir, rel))
	return base, err == nil && applied == base
}

// regularFileInTree reports whether path, with every symlink followed, is a
// regular file under root and not in a .git, which can hold a credential.
func regularFileInTree(path, root string) bool {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return false
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(realRoot, realPath)
	if err != nil || escapes(rel) {
		return false
	}
	if slices.ContainsFunc(strings.Split(rel, string(filepath.Separator)), func(s string) bool { return strings.EqualFold(s, ".git") }) {
		return false
	}
	info, err := os.Lstat(realPath)
	return err == nil && info.Mode().IsRegular()
}
