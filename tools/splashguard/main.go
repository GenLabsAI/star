// Command splashguard verifies and re-pins the splash contract.
//
// Run it with no arguments to check the tree. After a deliberate change to the
// splash or the launcher/core handoff, re-pin with a reason (see
// launcher/SPLASH_REGRESSIONS.md):
//
//	go run ./tools/splashguard
//	go run ./tools/splashguard -update -reason "why the change is safe"
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/charmbracelet/crush/internal/splashguard"
)

func main() {
	var (
		update = flag.Bool("update", false, "re-pin the splash contract after a deliberate change")
		reason = flag.String("reason", "", "what changed and why it cannot bring a splash bug back (required with -update)")
		root   = flag.String("root", ".", "repository root")
	)
	flag.Parse()

	if *reason != "" && !*update {
		fail(fmt.Errorf("-reason is only used with -update"))
	}

	if !*update {
		if err := splashguard.Verify(*root); err != nil {
			fail(err)
		}
		fmt.Println("splash contract: ok")
		return
	}

	changed, err := splashguard.Update(*root, *reason)
	if err != nil {
		fail(err)
	}
	if len(changed) == 0 {
		fmt.Println("splash contract: no file changed; the new reason is recorded")
	} else {
		fmt.Printf("re-pinned %d file(s) in %s:\n", len(changed), splashguard.ManifestRel)
		for _, file := range changed {
			fmt.Printf("  %s\n", file)
		}
	}
	fmt.Println("Add a section to launcher/SPLASH_REGRESSIONS.md if this fixes a bug, and commit the manifest with the change.")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
