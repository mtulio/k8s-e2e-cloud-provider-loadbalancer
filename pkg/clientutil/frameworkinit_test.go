package clientutil

import "testing"

func TestSpecDiscoveryOnly(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{"plain run", []string{"e2e.test"}, false},
		{"focused run", []string{"e2e.test", "-ginkgo.focus=drain 30s"}, false},

		{"dry-run bare", []string{"e2e.test", "-ginkgo.dry-run"}, true},
		{"dry-run double dash", []string{"e2e.test", "--ginkgo.dry-run"}, true},
		{"dry-run true", []string{"e2e.test", "-ginkgo.dry-run=true"}, true},
		{"dry-run false", []string{"e2e.test", "-ginkgo.dry-run=false"}, false},
		{"dry-run among others", []string{"e2e.test", "-ginkgo.v", "--ginkgo.dry-run", "-ginkgo.no-color"}, true},

		{"ext list", []string{"lb-e2e-tests-ext", "list"}, true},
		{"ext info", []string{"lb-e2e-tests-ext", "info"}, true},
		{"ext run-suite", []string{"lb-e2e-tests-ext", "run-suite", "lb/health/primary"}, false},
		{"ext run-test", []string{"lb-e2e-tests-ext", "run-test", "some spec"}, false},

		// A subcommand name must be in argv[1] to count; the same word as a
		// value elsewhere must not turn a real run into discovery.
		{"list as a value", []string{"lb-e2e-tests-ext", "run-test", "list"}, false},

		{"no args", []string{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SpecDiscoveryOnly(tc.args); got != tc.want {
				t.Errorf("SpecDiscoveryOnly(%q) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}
