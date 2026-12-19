package reportbundle

import "testing"

const maxBytes = 1 << 20

func TestBundleIsWithinTheSizeCap(t *testing.T) {
	if n := len(Bundle()); n == 0 || n > maxBytes {
		t.Fatalf("the embedded bundle is %d bytes, want 1..%d", n, maxBytes)
	}
}
