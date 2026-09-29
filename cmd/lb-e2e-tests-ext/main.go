// Command lb-e2e-tests-ext is the openshift-tests-extension entry point for the
// load-balancer health-transition suite. It exposes the same specs that
// `go test ./test/e2e` runs, so results from the two paths are comparable.
package main

import (
	"fmt"
	"os"

	"github.com/openshift-eng/openshift-tests-extension/pkg/cmd"
	e "github.com/openshift-eng/openshift-tests-extension/pkg/extension"
	"github.com/openshift-eng/openshift-tests-extension/pkg/extension/extensiontests"
	g "github.com/openshift-eng/openshift-tests-extension/pkg/ginkgo"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/pkg/clientutil"

	// Registers the Ginkgo specs.
	_ "github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/test/e2e"
)

// specPrefix must match healthTransitionTestPrefix in test/e2e/suite.go.
const specPrefix = "[cloud-provider-lb-e2e] health-transition"

func main() {
	registry := e.NewRegistry()
	ext := e.NewExtension("openshift", "payload", "cloud-provider-lb")

	// primary: the scenarios under active investigation.
	ext.AddSuite(e.Suite{
		Name:       "lb/health/primary",
		Qualifiers: []string{`!labels.exists(l, l == "legacy")`},
	})
	// legacy: the historical scenarios, kept runnable but out of the default run.
	ext.AddSuite(e.Suite{
		Name:       "lb/health/legacy",
		Qualifiers: []string{`labels.exists(l, l == "legacy")`},
	})

	// `list`, `info` and friends only enumerate specs, so they initialise the
	// framework offline and work with no cluster and no kubeconfig.
	if clientutil.SpecDiscoveryOnly(os.Args) {
		clientutil.InitFrameworkOffline()
	} else if err := clientutil.InitFramework(); err != nil {
		panic(fmt.Errorf("failed to initialize test framework: %w", err))
	}

	specs, err := g.BuildExtensionTestSpecsFromOpenShiftGinkgoSuite()
	if err != nil {
		panic(fmt.Errorf("failed to build extension test specs: %w", err))
	}

	specs, err = specs.MustSelectAny([]extensiontests.SelectFunction{
		extensiontests.NameContains(specPrefix),
	})
	if err != nil {
		panic(fmt.Errorf("failed to select specs: %w", err))
	}

	specs.AddBeforeAll(func() {
		if err := clientutil.InitFrameworkForRun(); err != nil {
			panic(fmt.Errorf("failed to initialize test run: %w", err))
		}
	})

	ext.AddSpecs(specs)
	registry.Register(ext)

	root := &cobra.Command{
		Long: "Cloud load-balancer health-transition e2e tests extension",
	}
	root.AddCommand(cmd.DefaultExtensionCommands(registry)...)
	if err := root.Execute(); err != nil {
		log.Errorf("Failed to execute root command: %v", err)
		os.Exit(1)
	}
}
