package reportbundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
)

const (
	webDir   = "../../../web"
	distPath = "report/dist/index.html"
	maxBytes = 1 << 20
)

func TestBundleIsTheBuiltDashboard(t *testing.T) {
	dist, err := os.ReadFile(webDir + "/" + distPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(Bundle(), dist) {
		t.Fatal("the embedded index.html differs from source/web/report/dist/index.html; run source/web/scripts/bundle-hash.sh --write")
	}
}

// The recorded dist digest is the hash of the listing bundle-hash.sh builds
// from the one file, not of the file itself.
func TestBundleMatchesTheRecordedDigest(t *testing.T) {
	record, err := os.ReadFile(webDir + "/bundle.sha256")
	if err != nil {
		t.Fatal(err)
	}
	var want string
	for _, line := range strings.Split(string(record), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "dist" {
			want = f[1]
		}
	}
	file := sha256.Sum256(Bundle())
	listing := fmt.Sprintf("%s  %s\n", hex.EncodeToString(file[:]), distPath)
	sum := sha256.Sum256([]byte(listing))
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("embedded bundle digest %s differs from the dist digest %q recorded in source/web/bundle.sha256", got, want)
	}
}

func TestBundleIsWithinTheSizeCap(t *testing.T) {
	if n := len(Bundle()); n == 0 || n > maxBytes {
		t.Fatalf("the embedded bundle is %d bytes, want 1..%d", n, maxBytes)
	}
}
