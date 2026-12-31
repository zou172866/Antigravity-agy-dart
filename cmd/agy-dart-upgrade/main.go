// One-time dashboard for Go installations whose bundled updater still reads
// the Node manifest. Nothing is copied into the installation before approval.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"agy-dart/internal/buildinfo"
	"agy-dart/internal/config"
	"agy-dart/internal/installer"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/sidecar"
)

func main() {
	project := flag.Bool("project", false, "update only the Antigravity plugin in the current project")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	env := config.OSEnv()
	var opts installer.Options
	if *project {
		opts.Project = pathutil.Abs(".")
	}
	layout, err := installer.ResolveLayout(env, opts)
	if err == nil {
		buildinfo.Version, err = installer.PanelVersion(layout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("agy-dart", buildinfo.Version, layout.PluginRoot)
	os.Setenv("PORT", "0")
	os.Exit(sidecar.Main(context.Background(), proc.Std(), env, sidecar.Options{
		Installer: func(_ string, payload []byte) error {
			return installer.ApplyPanelUpdate(string(layout.PluginBin), payload)
		},
	}))
}
