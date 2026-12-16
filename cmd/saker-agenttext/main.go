// Command saker-agenttext measures and validates the prose an agent can be
// asked to read. It is the executable form of the audit: the same checks run
// as go tests, and this command makes the context cost and failures visible
// without opening any of the documents.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/kksty/saker/internal/agentcontext"
)

func main() {
	root := flag.String("root", ".", "repository root to audit")
	asJSON := flag.Bool("json", false, "emit the full inventory and findings as JSON")
	flag.Parse()

	report, err := agentcontext.Check(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	} else {
		printReport(report)
	}
	if len(report.Findings) > 0 {
		os.Exit(1)
	}
}

func printReport(report *agentcontext.Report) {
	totalBytes, totalTokens := 0, 0
	byLoad := map[agentcontext.LoadClass]int{}
	fmt.Printf("agent-facing text: %d files\n", len(report.Files))
	for _, file := range report.Files {
		totalBytes += file.Bytes
		totalTokens += file.EstimatedTokens
		byLoad[file.Load] += file.Bytes
		fmt.Printf("  %-58s %-9s %6d bytes ~%5d tokens (budget %d)\n", file.Path, file.Load, file.Bytes, file.EstimatedTokens, file.BudgetBytes)
	}
	fmt.Printf("total: %d bytes, ~%d tokens; always=%d bytes skill=%d bytes reference=%d bytes\n",
		totalBytes, totalTokens, byLoad[agentcontext.Always], byLoad[agentcontext.Skill], byLoad[agentcontext.Reference])
	fmt.Printf("checked: %d route references, %d repository paths, %d injected variables, %d JSON examples (%d template blocks skipped)\n",
		report.Counts.RouteRefs, report.Counts.FilePathRefs, report.Counts.EnvRefs, report.Counts.JSONExamples, report.Counts.JSONSkipped)
	fmt.Printf("digest: %s\n", report.Digest())
	if len(report.Findings) == 0 {
		fmt.Println("contracts: OK")
		return
	}
	fmt.Printf("contracts: %d finding(s)\n", len(report.Findings))
	for _, finding := range report.Findings {
		fmt.Printf("  %s: %s: %s\n", finding.File, finding.Rule, finding.Message)
	}
}
