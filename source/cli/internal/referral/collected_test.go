package referral

import (
	"strings"
	"testing"
)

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
		{"pkg/test_pay.py", "lib/pay_test.py", false},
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
		checkRename(t, c.from, c.to, c.want)
	}
}

// checkRename checks whether a change that only renames from to to is referred for
// a removed test, and for nothing else.
func checkRename(t *testing.T, from, to string, want bool) {
	t.Helper()
	d := Disqualifications(Change{Renamed: []Rename{{From: from, To: to}}}, Disqualifiers{})
	if got := len(d) == 1 && d[0].Kind == "tests removed"; got != want || (!want && len(d) != 0) {
		t.Errorf("%s -> %s: got %+v, want removed %v", from, to, d, want)
	}
}

func TestARenameIntoADirectoryPytestDoesNotRecurseIntoIsATestRemoved(t *testing.T) {
	for _, dir := range []string{".tox", "pay.egg", "_darcs", "build", "CVS", "dist", "node_modules", "venv", "{arch}"} {
		checkRename(t, "pkg/test_pay.py", "pkg/"+dir+"/test_pay.py", true)
		checkRename(t, "pkg/test_pay.py", dir+"/sub/test_pay.py", true)
	}
	checkRename(t, "pkg/test_pay.py", "pkg/builder/test_pay.py", false)
	checkRename(t, "pkg/test_pay.py", "pkg/test_build.py", false)
	checkRename(t, "build/test_pay.py", "dist/test_pay.py", false)
}

func TestAPytestFileThatLeavesTheTestDirectoryIsATestRemoved(t *testing.T) {
	checkRename(t, "tests/test_pay.py", "pkg/test_pay.py", true)
	checkRename(t, "pkg/test/pay_test.py", "pkg/pay_test.py", true)
	checkRename(t, "tests/test_pay.py", "tests/unit/test_pay.py", false)
	checkRename(t, "tests/test_pay.py", "test/test_pay.py", false)
	checkRename(t, "pkg/test_pay.py", "tests/test_pay.py", false)
}

func TestARenameIntoNodeModulesIsATestRemoved(t *testing.T) {
	checkRename(t, "src/pay.test.ts", "node_modules/pay/pay.test.ts", true)
	checkRename(t, "src/__tests__/pay.ts", "node_modules/pay/__tests__/pay.ts", true)
	checkRename(t, "src/pay.test.ts", "src/node_modules.test.ts", false)
}

func TestAGoTestNamedForAnotherPlatformIsATestRemoved(t *testing.T) {
	for _, platform := range []string{
		"linux", "darwin", "windows", "amd64", "arm64", "linux_amd64", "windows_arm64", "plan9", "wasm",
	} {
		checkRename(t, "pkg/pay_test.go", "pkg/pay_"+platform+"_test.go", true)
		checkRename(t, "pkg/pay_"+platform+"_test.go", "pkg/pay_test.go", false)
		checkRename(t, "pkg/pay_"+platform+"_test.go", "pkg/pay_"+platform+".go", true)
	}
	checkRename(t, "pkg/pay_linux_test.go", "pkg/pay_windows_test.go", true)
	checkRename(t, "pkg/pay_linux_test.go", "pkg/pay_linux_amd64_test.go", true)
	// A name is a constraint only after an underscore.
	checkRename(t, "pkg/pay_test.go", "pkg/linux_test.go", false)
	checkRename(t, "pkg/pay_test.go", "windows/pay_test.go", false)
}

func TestARustFileCargoDoesNotDiscoverIsATestRemoved(t *testing.T) {
	checkRename(t, "tests/pay.rs", "tests/common/pay.rs", true)
	checkRename(t, "tests/pay.rs", "tests/.pay.rs", true)
	checkRename(t, "crate/tests/pay/main.rs", "crate/tests/pay/mod.rs", true)
	checkRename(t, "tests/pay/main.rs", "tests/pay/sub/main.rs", true)
	checkRename(t, "tests/pay.rs", "tests/pay/main.rs", false)
	checkRename(t, "tests/pay.rs", "tests/main.rs", false)
}

func TestARustModuleThatLeavesTheTestDirectoryIsATestRemoved(t *testing.T) {
	checkRename(t, "tests/common/mod.rs", "src/common.rs", true)
	checkRename(t, "tests/common/pay_test.rs", "src/pay_test.rs", true)
	checkRename(t, "tests/common/mod.rs", "tests/shared/mod.rs", false)
}

func TestAFileInALanguageLyditeDoesNotKnowCanBeATest(t *testing.T) {
	checkRename(t, "src/pay.test.vue", "src/pay.vue", true)
	checkRename(t, "src/pay.spec.rb", "src/pay.rb", true)
	checkRename(t, "tests/pay.rb", "lib/pay.rb", true)
	checkRename(t, "tests/pay.rb", "tests/pay.rb.off", true)
	checkRename(t, "tests/pay.rb", "tests/pay.txt", true)
	checkRename(t, "src/pay.spec.rb", "src/payment.spec.rb", false)
	checkRename(t, "tests/pay.rb", "tests/payment.rb", false)
}

func TestADataFileNamedLikeATestIsNotOne(t *testing.T) {
	for _, ext := range []string{".json", ".yaml", ".yml", ".toml", ".xml", ".csv", ".txt", ".md", ".snap", ".JSON"} {
		checkRename(t, "src/pay.test"+ext, "src/pay"+ext, false)
		checkRename(t, "tests/pay.test"+ext, "tests/pay"+ext, false)
		checkRename(t, "tests/pay"+ext, "src/pay"+ext, true)
	}
}

// Leaving every test path refers, whether or not the directory the file goes to is
// one a runner skips, and whether or not a runner collected it.
func TestATestPathMovedIntoASkippedDirectoryIsATestRemoved(t *testing.T) {
	for _, from := range []string{
		"tests/pay.py", "tests/test_pay.py", "build/tests/pay.py", "tests/pay.ts", "__tests__/pay.ts",
		"node_modules/pay.test.ts", "tests/pay.go", "testdata/pay_test.go", "pkg/pay_plan9_test.go",
		"tests/pay.rs", "tests/common/mod.rs", "src/pay_test.rs", "src/test/kotlin/Pay.kt",
		"tests/pay.rb", "tests/pay.json", "tests/pay.test.json",
	} {
		for _, dir := range []string{"build", "node_modules", "testdata", ".hidden", "src"} {
			to := dir + "/pay" + from[strings.LastIndex(from, "."):]
			if !IsTestPath(from) || IsTestPath(to) {
				t.Fatalf("%s -> %s does not leave every test path", from, to)
			}
			checkRename(t, from, to, true)
		}
	}
}
