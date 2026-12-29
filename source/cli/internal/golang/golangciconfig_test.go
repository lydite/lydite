package golang

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// golangciTree is a scan root holding a component, a template, a .git/config
// and links, beside a secret outside it. OUT in a config is the directory
// holding both.
func golangciTree(t *testing.T) (outer, root, dir string) {
	t.Helper()
	outer = t.TempDir()
	root = filepath.Join(outer, "root")
	dir = filepath.Join(root, "app")
	for path, text := range map[string]string{
		"secret.txt":                "TOKEN=hunter2",
		"root/header.txt":           "Copyright",
		"root/app/header.txt":       "Copyright",
		"root/.git/config":          "TOKEN=hunter2",
		"root/sub/.GIT/config":      "TOKEN=hunter2",
		"root/deep/er/app/main.go":  "package app",
		"root/shared/golangci.yml":  "",
		"root/shared/onlyshared.md": "Copyright",
	} {
		path = filepath.Join(outer, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"root/app/out.txt":    "../../secret.txt",
		"root/app/in.txt":     "../header.txt",
		"root/app/gitcfg.txt": "../.git/config",
		"root/app/deep":       "../deep/er",
		"root/linked":         "deep/er/app",
	} {
		if err := os.Symlink(target, filepath.Join(outer, link)); err != nil {
			t.Fatal(err)
		}
	}
	return outer, root, dir
}

func TestGolangciRefusesATemplateOutsideTheTree(t *testing.T) {
	const goheader = "linters:\n  settings:\n    goheader:\n      "
	for name, tc := range map[string]struct {
		file, config string
		refused      bool
	}{
		"absolute outside":          {".golangci.yml", goheader + "template-path: OUT/secret.txt", true},
		"process environment":       {".golangci.yml", goheader + "template-path: /proc/self/environ", true},
		"relative outside":          {".golangci.yml", goheader + "template-path: ../../secret.txt", true},
		"git config":                {".golangci.yml", goheader + "template-path: ../.git/config", true},
		"git config, other case":    {".golangci.yml", goheader + "template-path: ../sub/.GIT/config", true},
		"symlink outside":           {".golangci.yml", goheader + "template-path: out.txt", true},
		"symlink to git config":     {".golangci.yml", goheader + "template-path: gitcfg.txt", true},
		"dot-dot after a symlink":   {".golangci.yml", goheader + "template-path: deep/../header.txt", true},
		"directory":                 {".golangci.yml", goheader + "template-path: ../sub", true},
		"missing":                   {".golangci.yml", goheader + "template-path: none.txt", true},
		"mixed-case key":            {".golangci.yml", goheader + "Template-PATH: OUT/secret.txt", true},
		"dotted key":                {".golangci.yml", "linters.settings.goheader.template-path: OUT/secret.txt", true},
		"dotted key, nested":        {".golangci.yml", "linters:\n  Settings.GoHeader.Template-Path: OUT/secret.txt", true},
		"one bad of two spellings":  {".golangci.yml", goheader + "template-path: header.txt\n      Template-Path: OUT/secret.txt", true},
		"merge key":                 {".golangci.yml", "x: &a\n  template-path: header.txt\n  <<: {}\ny: &p OUT/secret.txt\nlinters: {settings: {goheader: {<<: {template-path: *p}}}}", true},
		"beside a non-string key":   {".golangci.yml", "linters:\n  1: x\n  settings: {goheader: {template-path: OUT/secret.txt}}", true},
		"in a list":                 {".golangci.yml", "linters: {settings: {goheader: [{template-path: OUT/secret.txt}]}}", true},
		"not a string":              {".golangci.yml", goheader + "template-path: [header.txt]", true},
		"control character":         {".golangci.yml", goheader + `template-path: "header.txt\n"`, true},
		"config placeholder out":    {".golangci.yml", goheader + "template-path: ${config-path}/../../secret.txt", true},
		"base placeholder, gomod":   {".golangci.yml", "run: {relative-path-mode: gomod}\n" + goheader + "template-path: ${base-path}/header.txt", true},
		"base placeholder, dotted":  {".golangci.yml", "Run.Relative-Path-Mode: gitroot\n" + goheader + "template-path: ${base-path}/header.txt", true},
		"placeholder not leading":   {".golangci.yml", goheader + "template-path: x${config-path}/header.txt", true},
		"placeholder twice":         {".golangci.yml", goheader + "template-path: ${config-path}/${base-path}", true},
		"placeholder without slash": {".golangci.yml", goheader + "template-path: ${config-path}x", true},
		"toml":                      {".golangci.toml", "[linters.settings.goheader]\ntemplate-path = 'OUT/secret.txt'", true},
		"toml array of tables":      {".golangci.toml", "[[linters.settings.goheader]]\ntemplate-path = 'OUT/secret.txt'", true},
		"json":                      {".golangci.json", `{"linters": {"settings": {"goheader": {"template-path": "OUT/secret.txt"}}}}`, true},
		"undecodable yaml":          {".golangci.yml", "TOKEN=hunter2", true},
		"undecodable toml":          {".golangci.toml", "TOKEN=hunter2", true},
		"undecodable json":          {".golangci.json", "TOKEN=hunter2", true},

		"relative":            {".golangci.yml", goheader + "template-path: header.txt", false},
		"absolute":            {".golangci.yml", goheader + "template-path: OUT/root/header.txt", false},
		"symlink inside":      {".golangci.yml", goheader + "template-path: in.txt", false},
		"config placeholder":  {".golangci.yml", goheader + "template-path: ${config-path}/../header.txt", false},
		"base placeholder":    {".golangci.yml", goheader + "template-path: ${base-path}/header.txt", false},
		"base, explicit mode": {".golangci.yml", "run: {relative-path-mode: cfg}\n" + goheader + "template-path: ${base-path}/header.txt", false},
		"empty":               {".golangci.yml", goheader + "template-path: ''", false},
		"no value":            {".golangci.yml", goheader + "template-path:", false},
		"inline template":     {".golangci.yml", goheader + "template: Copyright", false},
		"toml inside":         {".golangci.toml", "[linters.settings.goheader]\ntemplate-path = 'header.txt'", false},
		"json inside":         {".golangci.json", `{"linters": {"settings": {"goheader": {"template-path": "header.txt"}}}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			outer, root, dir := golangciTree(t)
			config := filepath.Join(dir, tc.file)
			if err := os.WriteFile(config, []byte(strings.ReplaceAll(tc.config, "OUT", outer)), 0o600); err != nil {
				t.Fatal(err)
			}
			r, refused := golangciRefusal(config, dir, root)
			if refused != tc.refused {
				t.Fatalf("refused = %v (%s), want %v", refused, r.Detail, tc.refused)
			}
			if !refused {
				return
			}
			if r.Ok() || !r.Crashed || r.Name != GateGolangciLint {
				t.Errorf("got %+v, want a failing, crashed golangci-lint result", r)
			}
			if strings.Contains(r.Detail, "hunter2") {
				t.Errorf("detail %q quotes a file", r.Detail)
			}
			if !strings.HasPrefix(name, "undecodable") && !strings.Contains(r.Detail, "template-path") {
				t.Errorf("detail %q does not name the key", r.Detail)
			}
		})
	}
}

func TestGolangciWithoutAConfigIsNotRefused(t *testing.T) {
	if r, refused := golangciRefusal("", t.TempDir(), t.TempDir()); refused {
		t.Errorf("refused: %s", r.Detail)
	}
}

// golangci-lint takes a symlinked config to be in its target's directory.
func TestGolangciConfigPlaceholderFollowsASymlinkedConfig(t *testing.T) {
	_, root, dir := golangciTree(t)
	target := filepath.Join(root, "shared", "golangci.yml")
	config := filepath.Join(dir, ".golangci.yml")
	if err := os.Symlink(target, config); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"onlyshared.md": false, "header.txt": true} {
		text := "linters: {settings: {goheader: {template-path: '${config-path}/" + name + "'}}}"
		if err := os.WriteFile(target, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if r, refused := golangciRefusal(config, dir, root); refused != want {
			t.Errorf("%s: refused = %v (%s), want %v", name, refused, r.Detail, want)
		}
	}
}

// From a component reached through a symlink, golangci-lint can place the
// config's directory outside the tree while the config is inside it.
func TestGolangciConfigPlaceholderIsRefusedWhereASymlinkedComponentMovesIt(t *testing.T) {
	_, root, _ := golangciTree(t)
	config := filepath.Join(root, ".golangci.yml")
	if err := os.WriteFile(config, []byte("linters: {settings: {goheader: {template-path: '${config-path}/header.txt'}}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, refused := golangciRefusal(config, filepath.Join(root, "linked"), root); !refused {
		t.Error("not refused")
	}
	if r, refused := golangciRefusal(config, filepath.Join(root, "app"), root); refused {
		t.Errorf("refused from a component that is not a symlink: %s", r.Detail)
	}
}
