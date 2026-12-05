package ruleset

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"lydite/lydite/internal/contract"
)

type input struct {
	config     any
	components any
	pins       map[string]string
}

func digest(t *testing.T, in input) string {
	t.Helper()
	got, err := Digest(in.config, in.components, in.pins)
	if err != nil {
		t.Fatalf("Digest: %v", err)
	}
	return got
}

func base() input {
	return input{
		config:     map[string]any{"coverage": map[string]any{"floor": 80}, "scan": true},
		components: []map[string]any{{"name": "cli", "path": "source/cli", "env": map[string]string{"A": "1"}}},
		pins:       map[string]string{"gosec": "2.22.0", "biome": "2.1.0"},
	}
}

func TestDigestIsStableForIdenticalInputs(t *testing.T) {
	a, b := digest(t, base()), digest(t, base())
	if a != b {
		t.Fatalf("identical inputs digest differently: %s vs %s", a, b)
	}
	if !strings.HasPrefix(a, "sha256:") || len(a) != len("sha256:")+64 {
		t.Fatalf("digest %q is not sha256:<64 hex>", a)
	}
}

func TestDigestMovesWithEveryInput(t *testing.T) {
	want := digest(t, base())
	cases := map[string]func(*input){
		"config value": func(in *input) {
			in.config = map[string]any{"coverage": map[string]any{"floor": 81}, "scan": true}
		},
		"config key": func(in *input) {
			in.config = map[string]any{"coverage": map[string]any{"floor": 80}, "scans": true}
		},
		"components": func(in *input) {
			in.components = []map[string]any{{"name": "cli", "path": "source/cli", "env": map[string]string{"A": "2"}}}
		},
		"no components": func(in *input) { in.components = nil },
		"pin version": func(in *input) {
			in.pins = map[string]string{"gosec": "2.22.1", "biome": "2.1.0"}
		},
		"pin name": func(in *input) {
			in.pins = map[string]string{"gosec2": "2.22.0", "biome": "2.1.0"}
		},
		"pin added": func(in *input) {
			in.pins = map[string]string{"gosec": "2.22.0", "biome": "2.1.0", "semgrep": "1.0.0"}
		},
		"pin removed": func(in *input) { in.pins = map[string]string{"gosec": "2.22.0"} },
		"no pins":     func(in *input) { in.pins = nil },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			in := base()
			change(&in)
			if got := digest(t, in); got == want {
				t.Fatalf("changing the %s left the digest at %s", name, got)
			}
		})
	}
}

func TestDigestFramesEverySection(t *testing.T) {
	cases := map[string]struct{ a, b input }{
		"bytes moved from config into components": {
			a: input{config: json.RawMessage(`12`), components: json.RawMessage(`3`)},
			b: input{config: json.RawMessage(`1`), components: json.RawMessage(`23`)},
		},
		"an equals sign moved from a pin's value into its key": {
			a: input{pins: map[string]string{"a": "b=c"}},
			b: input{pins: map[string]string{"a=b": "c"}},
		},
		"a newline inside a pin's value forging a second pin": {
			a: input{pins: map[string]string{"a": "b\nc=d"}},
			b: input{pins: map[string]string{"a": "b", "c": "d"}},
		},
		"bytes moved from one pin's value into the next pin's key": {
			a: input{pins: map[string]string{"a": "1x", "b": "2"}},
			b: input{pins: map[string]string{"a": "1", "xb": "2"}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if a, b := digest(t, tc.a), digest(t, tc.b); a == b {
				t.Fatalf("both inputs digest to %s", a)
			}
		})
	}
}

func TestDigestIgnoresMapInsertionOrder(t *testing.T) {
	keys := []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot"}
	forward := input{config: map[string]any{}, pins: map[string]string{}}
	backward := input{config: map[string]any{}, pins: map[string]string{}}
	for i, k := range keys {
		forward.config.(map[string]any)[k] = i
		forward.pins[k] = k + "-v"
	}
	for i := len(keys) - 1; i >= 0; i-- {
		k := keys[i]
		backward.config.(map[string]any)[k] = i
		backward.pins[k] = k + "-v"
	}
	if a, b := digest(t, forward), digest(t, backward); a != b {
		t.Fatalf("insertion order moved the digest: %s vs %s", a, b)
	}
}

func TestDigestErrorCarriesNoContent(t *testing.T) {
	const secret = "ghp_s3cretTokenValue"
	unmarshallable := map[string]any{
		"env":  map[string]string{"GITHUB_TOKEN": secret},
		"bad":  make(chan int),
		"also": func() {},
	}
	cases := map[string]struct {
		config, components any
		names              string
	}{
		"config":     {config: unmarshallable, components: nil, names: "config"},
		"components": {config: nil, components: unmarshallable, names: "components"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Digest(tc.config, tc.components, map[string]string{"pin": secret})
			if err == nil {
				t.Fatal("Digest marshalled a channel and a func")
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "GITHUB_TOKEN") {
				t.Fatalf("error carries marshalled content: %q", err)
			}
			if !strings.Contains(err.Error(), tc.names) {
				t.Fatalf("error %q does not name the %s input", err, tc.names)
			}
		})
	}
}

func TestAgree(t *testing.T) {
	a := &contract.Identity{Version: "v1.2.0", Hash: "sha256:aa"}
	cases := map[string]struct {
		ids  []*contract.Identity
		want *contract.Identity
	}{
		"none":            {ids: nil, want: nil},
		"one":             {ids: []*contract.Identity{a}, want: a},
		"all equal":       {ids: []*contract.Identity{a, {Version: "v1.2.0", Hash: "sha256:aa"}, a}, want: a},
		"one nil":         {ids: []*contract.Identity{a, nil, a}, want: nil},
		"only nil":        {ids: []*contract.Identity{nil}, want: nil},
		"version differs": {ids: []*contract.Identity{a, {Version: "v1.2.1", Hash: "sha256:aa"}}, want: nil},
		"hash differs":    {ids: []*contract.Identity{a, {Version: "v1.2.0", Hash: "sha256:bb"}}, want: nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := Agree(tc.ids...)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("Agree = %+v, want nil", *got)
				}
				return
			}
			if got == nil {
				t.Fatalf("Agree = nil, want %+v", *tc.want)
			}
			if *got != *tc.want {
				t.Fatalf("Agree = %+v, want %+v", *got, *tc.want)
			}
			for _, id := range tc.ids {
				if got == id {
					t.Fatal("Agree returns one of its arguments rather than a copy")
				}
			}
		})
	}
}

func TestDigestErrorReturnsNoDigest(t *testing.T) {
	bad := make(chan int)
	cases := map[string]struct{ config, components any }{
		"config":     {config: bad},
		"components": {components: bad},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Digest(tc.config, tc.components, nil)
			if err == nil {
				t.Fatal("Digest marshalled a channel")
			}
			if got != "" {
				t.Fatalf("a failed Digest returned %q, want the empty string", got)
			}
		})
	}
}

func TestDigestIsTheTaggedFramedSHA256OfItsSections(t *testing.T) {
	in := base()
	h := sha256.New()
	section := func(b []byte) { _, _ = fmt.Fprintf(h, "%d:%s", len(b), b) }
	section([]byte("lydite-ruleset-v1"))
	configJSON, err := json.Marshal(in.config)
	if err != nil {
		t.Fatal(err)
	}
	componentsJSON, err := json.Marshal(in.components)
	if err != nil {
		t.Fatal(err)
	}
	section(configJSON)
	section(componentsJSON)
	var pins []byte
	for _, k := range []string{"biome", "gosec"} {
		pins = fmt.Appendf(pins, "%d:%s%d:%s", len(k), k, len(in.pins[k]), in.pins[k])
	}
	section(pins)
	want := "sha256:" + hex.EncodeToString(h.Sum(nil))

	if got := digest(t, in); got != want {
		t.Fatalf("digest = %s, want %s", got, want)
	}
	const golden = "sha256:18e24a5a525e3e3c53b6bbb3868bb0f35d92b756048651b2eb5497e48e74dec0"
	if got := digest(t, in); got != golden {
		t.Fatalf("digest = %s, want the pinned %s", got, golden)
	}
}
