package referral

import "testing"

// A rename refers when a runner that collected the file does not collect it
// under its new name, whatever the language.
func TestARenameOutOfWhatARunnerCollectsIsATestRemoved(t *testing.T) {
	cases := []struct {
		from, to string
		want     bool
	}{
		// By name.
		{"tests/pay.test.ts", "tests/pay.ts", true},
		{"tests/pay.test.ts", "tests/pay.spec.ts", false},
		{"tests/pay.test.ts", "src/pay.test.ts", false},
		{"tests/pay.spec.jsx", "tests/pay.spec.jsx.bak", true},
		{"tests/test_pay.py", "pkg/pay_test.py", false},
		{"tests/pay_test.go", "pkg/pay_test.go", false},
		{"pkg/pay_test.go", "pkg/_pay_test.go", true},
		{"pkg/pay_test.go", "pkg/testdata/pay_test.go", true},
		// By name for one runner and by directory for another.
		{"__tests__/pay.test.ts", "__tests__/pay.ts", true},
		{"__tests__/pay.ts", "__tests__/payment.ts", false},
		{"__tests__/pay.ts", "src/pay.ts", true},
		// By directory.
		{"tests/pay.rs", "tests/payment.rs", false},
		{"tests/pay_test.rs", "tests/pay.rs", false},
		{"tests/pay.rs", "tests/pay.rs.txt", true},
		{"tests/pay_test.rs", "benches/pay_test.rs", true},
		// By source set.
		{"src/test/kotlin/PayTest.kt", "src/integrationTest/kotlin/PayTest.kt", false},
		// A test path no runner collects by default.
		{"src/pay_test.rs", "src/pay.rs", true},
		{"tests/pay.py", "tests/payment.py", false},
		{"tests/pay.py", "pkg/pay.py", true},
		{"tests/pay.py", "tests/pay.py.txt", true},
		{"src/test/java/PayTest.java", "src/main/java/PayTest.java", true},
		{"src/test/java/PayTest.java", "src/test/java/PaymentTest.java", false},
		// Not a test at all.
		{"src/pay.test.json", "src/pay.json", false},
		{"tests/pay.test.json", "tests/pay.json", false},
		{"src/pay.ts", "src/payment.ts", false},
	}
	for _, c := range cases {
		d := Disqualifications(Change{Renamed: []Rename{{From: c.from, To: c.to}}}, Disqualifiers{})
		if got := len(d) == 1 && d[0].Kind == "tests removed"; got != c.want || (!c.want && len(d) != 0) {
			t.Errorf("%s -> %s: got %+v, want removed %v", c.from, c.to, d, c.want)
		}
	}
}
