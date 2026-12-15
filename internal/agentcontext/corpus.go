// Package agentcontext audits the prose an agent can be asked to read.
//
// It is deliberately small: the policy is a typed corpus, and everything that
// can be checked without judging the prose itself is checked here. The checker
// answers three questions: which files are allowed to occupy agent context,
// what is their measured size, and do the mechanical references inside them
// (routes, repository paths, injected variables, skill metadata, JSON examples)
// still agree with the code? Statements that require judgement stay prose; they
// are not converted into a second rule engine.
package agentcontext

// LoadClass describes when a text enters an agent's context. The distinction is
// the point of the audit: always-loaded prose must be small, skill prose is paid
// when the role loads it, and reference documents are read on demand.
type LoadClass string

const (
	Always    LoadClass = "always"    // every coding-agent turn in this repository
	Skill     LoadClass = "skill"     // loaded by a role when it runs
	Reference LoadClass = "reference" // read by an agent or operator on demand
)

// Text is one curated entry in the agent-facing corpus. BudgetBytes is a growth
// guard measured from the real file, not an estimate. Internal is meaningful for
// Skill entries: harness hides role-only skills from the executor-facing list.
type Text struct {
	Path        string
	Load        LoadClass
	Audience    string
	BudgetBytes int
	Internal    bool
}

// Corpus is the single allow-list of agent-facing text. Adding a Markdown file
// under docs/, a shipped skill, a cursor rule, or another AGENTS.md without
// classifying it here fails TestCorpusCoversAgentFacingText. That makes context
// growth a reviewable change instead of an invisible by-product of adding docs.
var Corpus = []Text{
	{
		Path:        "AGENTS.md",
		Load:        Always,
		Audience:    "coding agent working in this repository",
		BudgetBytes: 8_500,
	},
	{
		Path:        "internal/skills/assets/commander/SKILL.md",
		Load:        Skill,
		Audience:    "commander session",
		BudgetBytes: 43_008,
		Internal:    true,
	},
	{
		Path:        "internal/skills/assets/collaborate/SKILL.md",
		Load:        Skill,
		Audience:    "executor session",
		BudgetBytes: 36_864,
	},
	{
		Path:        "internal/skills/assets/saker-report/SKILL.md",
		Load:        Skill,
		Audience:    "report writer session",
		BudgetBytes: 4_096,
		Internal:    true,
	},
	{
		Path:        "docs/01-architecture.md",
		Load:        Reference,
		Audience:    "operator, commander and executor reference",
		BudgetBytes: 52_000,
	},
	{
		Path:        "docs/02-key-mechanisms.md",
		Load:        Reference,
		Audience:    "implementation reference",
		BudgetBytes: 25_000,
	},
	{
		Path:        "docs/04-harness-design.md",
		Load:        Reference,
		Audience:    "harness integration reference",
		BudgetBytes: 58_000,
	},
	{
		Path:        "docs/05-tool-contracts.md",
		Load:        Reference,
		Audience:    "read-contract experiment record",
		// On-demand reference, never loaded on every turn. The P5 real-model
		// record and the v2 implementation record live in this one file; after
		// the p5/read-contract merge and v2 it is ~105 KB. The budget was raised
		// from 82 KB deliberately on 2026-12-15, with docs/08 carrying the source
		// inventory and the current baseline. Growth beyond this needs the same
		// explicit review, not a silent edit.
		BudgetBytes: 108_000,
	},
	{
		Path:        "docs/06-reading-context.md",
		Load:        Reference,
		Audience:    "reading-context experiment record",
		BudgetBytes: 33_000,
	},
	{
		Path:        "docs/07-console-reliability.md",
		Load:        Reference,
		Audience:    "console reliability verification plan",
		BudgetBytes: 17_000,
	},
	{
		Path:        "docs/08-read-contract.md",
		Load:        Reference,
		Audience:    "read-contract source inventory and parity baseline",
		BudgetBytes: 45_000,
	},
	{
		Path:        "docs/09-development-priorities.md",
		Load:        Reference,
		Audience:    "maintainers planning verification and daily use",
		BudgetBytes: 6_144,
	},
}
