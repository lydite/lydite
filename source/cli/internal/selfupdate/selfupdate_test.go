package selfupdate

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.vipengele.org/update"
	"go.vipengele.org/update/updatetest"
)

const testTag = "v1.2.3"

// keypair is a minisign key pair the minisign binary generated for one test.
type keypair struct {
	minisign string
	pub      string // the minisign.pub file's contents
	secret   string // the secret key file's path
}

// newKeypair generates an unencrypted key pair with the minisign binary on PATH, and skips the
// test when there is none: the signatures under test are the real tool's, never a reimplementation.
func newKeypair(t *testing.T) keypair {
	t.Helper()
	bin, err := exec.LookPath("minisign")
	if err != nil {
		t.Skip("minisign is not on PATH; signed-release tests need the real tool")
	}
	dir := t.TempDir()
	pub := filepath.Join(dir, "minisign.pub")
	sec := filepath.Join(dir, "minisign.key")
	run(t, bin, "-G", "-W", "-p", pub, "-s", sec)
	data, err := os.ReadFile(pub) // #nosec G304 -- a path in the test's own temp dir
	if err != nil {
		t.Fatal(err)
	}
	return keypair{minisign: bin, pub: string(data), secret: sec}
}

// sign returns the minisign signature of msg under k.
func (k keypair) sign(t *testing.T, msg []byte) []byte {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, ChecksumsAsset)
	if err := os.WriteFile(file, msg, 0o600); err != nil {
		t.Fatal(err)
	}
	sig := file + ".minisig"
	run(t, k.minisign, "-S", "-s", k.secret, "-m", file, "-x", sig)
	data, err := os.ReadFile(sig) // #nosec G304 -- a path in the test's own temp dir
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput() // #nosec G204 -- the test's own minisign invocation
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
}

// release is a published release: each asset's name and bytes.
type release map[string][]byte

// binaryName is the raw binary asset a release publishes for the running platform.
func binaryName() string {
	return "lydite_" + strings.TrimPrefix(testTag, "v") + "_" + runtime.GOOS + "_" + runtime.GOARCH
}

// signedRelease publishes binary for the running platform, with checksums.txt listing its digest
// and checksums.txt.minisig signing that file under k.
func signedRelease(t *testing.T, k keypair, binary []byte) release {
	t.Helper()
	sums := updatetest.Checksums(map[string][]byte{binaryName(): binary})
	return release{
		binaryName():                binary,
		ChecksumsAsset:              sums,
		ChecksumsAsset + ".minisig": k.sign(t, sums),
	}
}

// source serves rel over HTTP and reports it, with every asset listed, as the latest release.
type source struct {
	rel release
	url string
}

func (s source) Latest(context.Context, update.Channel) (update.Release, error) {
	r := update.Release{Tag: testTag, Assets: []update.Asset{}}
	for name, body := range s.rel {
		r.Assets = append(r.Assets, update.Asset{Name: name, URL: s.url + "/" + name, Size: int64(len(body))})
	}
	return r, nil
}

func serve(t *testing.T, rel release) source {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := rel[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return source{rel: rel, url: srv.URL}
}

// testConfig is New for version, trusting keys, with every seam that would reach the user's own
// machine pointed into the test's temp dirs.
func testConfig(t *testing.T, src source, version string, keys ...string) update.Config {
	t.Helper()
	cfg := New(version, WithTrustedKeys(keys...))
	cfg.Source = src
	cfg.StateDir = t.TempDir()
	cfg.TempDir = t.TempDir()
	cfg.Getenv = func(string) string { return "" }
	cfg.InContainer = func() bool { return false }
	return cfg
}

// download selects the latest release from cfg's Source and downloads its binary.
func download(t *testing.T, cfg update.Config) ([]byte, error) {
	t.Helper()
	ctx := context.Background()
	rel, err := cfg.Source.Latest(ctx, cfg.Channel)
	if err != nil {
		t.Fatal(err)
	}
	sel, err := cfg.Select(rel)
	if err != nil {
		return nil, err
	}
	archive, err := cfg.Download(ctx, sel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = archive.Close() }()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(archive); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), nil
}

func TestNewTrustsOnlyTheEmbeddedReleaseKey(t *testing.T) {
	cfg := New("1.2.3")
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(cfg.TrustedKeys) != 1 || cfg.TrustedKeys[0] != ReleaseKey() {
		t.Errorf("TrustedKeys = %q, want only the embedded release key", cfg.TrustedKeys)
	}
	if !strings.Contains(ReleaseKey(), "minisign public key") {
		t.Errorf("ReleaseKey() = %q, want a minisign.pub file", ReleaseKey())
	}
	if cfg.AllowUnsigned {
		t.Error("AllowUnsigned is set; an unsigned release must be refused")
	}
}

func TestWithTrustedKeysReplacesTheReleaseKey(t *testing.T) {
	k := newKeypair(t)
	cfg := New("1.2.3", WithTrustedKeys(k.pub))
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(cfg.TrustedKeys) != 1 || cfg.TrustedKeys[0] != k.pub {
		t.Errorf("TrustedKeys = %q, want only the test key", cfg.TrustedKeys)
	}
}

func TestWithNoTrustedKeysIsInvalidRatherThanUnsigned(t *testing.T) {
	if err := New("1.2.3", WithTrustedKeys()).Validate(); err == nil {
		t.Fatal("a Config trusting no key validated; it must refuse rather than accept unsigned releases")
	}
}

func TestNewGivesABareReleaseVersionItsV(t *testing.T) {
	for in, want := range map[string]string{
		"1.2.3":  "v1.2.3",
		"0.1.0":  "v0.1.0",
		"9.9.9":  "v9.9.9",
		"v1.2.3": "v1.2.3",
		"dev":    "dev",
		"":       "",
		// '/' and ':' are the bytes either side of the digits, so they hold
		// the range's bounds where they are.
		"/x": "/x",
		":x": ":x",
	} {
		if got := New(in).Version; got != want {
			t.Errorf("New(%q).Version = %q, want %q", in, got, want)
		}
	}
}

func TestNewNeverSendsATokenFromTheEnvironment(t *testing.T) {
	cfg := New("1.2.3")
	cfg.Getenv = func(key string) string {
		if key == "GH_TOKEN" || key == "GITHUB_TOKEN" {
			return "secret"
		}
		return ""
	}
	r, err := cfg.Resolved()
	if err != nil {
		t.Fatal(err)
	}
	token, err := r.Token(context.Background())
	if err != nil || token != "" {
		t.Errorf("Token() = %q, %v; want no token", token, err)
	}
}

func TestStateLivesUnderTheXDGStateDirectory(t *testing.T) {
	state := t.TempDir()
	cfg := New("1.2.3")
	cfg.GOOS = "darwin"
	cfg.Getenv = func(key string) string {
		if key == "XDG_STATE_HOME" {
			return state
		}
		return ""
	}
	r, err := cfg.Resolved()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(state, "lydite"); r.StateDir != want {
		t.Errorf("StateDir = %q, want %q", r.StateDir, want)
	}
}

func TestSelectNamesTheRawBinaryAndChecksums(t *testing.T) {
	cfg := New("1.0.0")
	cfg.GOOS, cfg.GOARCH = "linux", "amd64"
	cfg.Getenv = func(string) string { return "" }
	cfg.StateDir = t.TempDir()
	rel := update.Release{Tag: testTag, Assets: []update.Asset{
		{Name: "lydite_1.2.3_linux_amd64", URL: "u/bin"},
		{Name: "checksums.txt", URL: "u/sums"},
		{Name: "checksums.txt.minisig", URL: "u/sig"},
	}}
	sel, err := cfg.Select(rel)
	if err != nil {
		t.Fatal(err)
	}
	if sel.Archive.Name != "lydite_1.2.3_linux_amd64" || sel.Checksums.Name != "checksums.txt" ||
		sel.Signature.Name != "checksums.txt.minisig" {
		t.Errorf("Select = %+v", sel)
	}
}

func TestASignedReleaseIsInstalled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the release binary is a POSIX shell script")
	}
	k := newKeypair(t)
	binary := updatetest.ReleaseBinary(testTag)
	cfg := testConfig(t, serve(t, signedRelease(t, k, binary)), "1.0.0", k.pub)

	exe := filepath.Join(t.TempDir(), "lydite")
	if err := os.WriteFile(exe, []byte("old"), 0o700); err != nil { // #nosec G306 -- an executable the test installs over
		t.Fatal(err)
	}
	cfg.Executable = func() (string, error) { return exe, nil }

	ctx := context.Background()
	rel, err := cfg.Source.Latest(ctx, cfg.Channel)
	if err != nil {
		t.Fatal(err)
	}
	sel, err := cfg.Select(rel)
	if err != nil {
		t.Fatal(err)
	}
	installed, err := cfg.Apply(ctx, sel)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if err := installed.Discard(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(exe) // #nosec G304 -- a path in the test's own temp dir
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, binary) {
		t.Error("the installed executable is not the release's binary")
	}
}

func TestASignedReleaseDownloads(t *testing.T) {
	k := newKeypair(t)
	binary := []byte("lydite binary")
	got, err := download(t, testConfig(t, serve(t, signedRelease(t, k, binary)), "1.0.0", k.pub))
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if !bytes.Equal(got, binary) {
		t.Errorf("downloaded %q, want %q", got, binary)
	}
}

func TestATamperedSignatureIsRefused(t *testing.T) {
	k := newKeypair(t)
	rel := signedRelease(t, k, []byte("lydite binary"))
	rel[ChecksumsAsset+".minisig"] = k.sign(t, []byte("some other checksums file\n"))

	_, err := download(t, testConfig(t, serve(t, rel), "1.0.0", k.pub))
	var mismatch *update.SignatureMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("download: %v, want a *update.SignatureMismatchError", err)
	}
}

func TestTamperedChecksumsAreRefused(t *testing.T) {
	k := newKeypair(t)
	rel := signedRelease(t, k, []byte("lydite binary"))
	evil := []byte("evil binary")
	rel[binaryName()] = evil
	rel[ChecksumsAsset] = updatetest.Checksums(map[string][]byte{binaryName(): evil})

	_, err := download(t, testConfig(t, serve(t, rel), "1.0.0", k.pub))
	var mismatch *update.SignatureMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("download: %v, want a *update.SignatureMismatchError", err)
	}
}

func TestAReleaseSignedByAnUntrustedKeyIsRefused(t *testing.T) {
	signer, trusted := newKeypair(t), newKeypair(t)
	rel := signedRelease(t, signer, []byte("lydite binary"))

	_, err := download(t, testConfig(t, serve(t, rel), "1.0.0", trusted.pub))
	var unknown *update.UnknownKeyError
	if !errors.As(err, &unknown) {
		t.Fatalf("download: %v, want a *update.UnknownKeyError", err)
	}
}

func TestTheReleaseKeyDoesNotTrustATestSignature(t *testing.T) {
	k := newKeypair(t)
	cfg := testConfig(t, serve(t, signedRelease(t, k, []byte("lydite binary"))), "1.0.0", ReleaseKey())

	_, err := download(t, cfg)
	var unknown *update.UnknownKeyError
	if !errors.As(err, &unknown) {
		t.Fatalf("download: %v, want a *update.UnknownKeyError", err)
	}
}

func TestAnUnsignedReleaseIsRefused(t *testing.T) {
	k := newKeypair(t)
	rel := signedRelease(t, k, []byte("lydite binary"))
	delete(rel, ChecksumsAsset+".minisig")

	_, err := download(t, testConfig(t, serve(t, rel), "1.0.0", k.pub))
	var missing *update.AssetNotFoundError
	if !errors.As(err, &missing) {
		t.Fatalf("download: %v, want a *update.AssetNotFoundError for the signature", err)
	}
	if !strings.Contains(err.Error(), ".minisig") {
		t.Errorf("download: %v, want it to name the missing signature", err)
	}
}
