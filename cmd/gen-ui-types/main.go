package main

import (
	"fmt"
	"os"
	"path/filepath"

	"agy-dart/internal/sidecar"
)

func main() {
	content, err := sidecar.GenerateAPIContract(
		sidecar.EndpointRegistry(),
		sidecar.ActionOverloadRegistry(),
		sidecar.EnumValues(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen-ui-types: %v\n", err)
		os.Exit(1)
	}

	outPath := filepath.Join("web", "src", "generated", "api-contract.d.ts")
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "gen-ui-types: mkdir: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(outPath, []byte(content), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "gen-ui-types: write %s: %v\n", outPath, err)
		os.Exit(1)
	}
}
