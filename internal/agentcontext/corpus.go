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
//
// Budget policy (re-reviewed 2026-12-16 after the final audit; see docs/09,
// docs/05 §6.24.7 and docs/08 §7):
//
//   - Always: the standing guard, unchanged at 8,500 B (AGENTS.md is 8,174 B).
//   - Skill: loaded per role, so its ceiling is a real context-cost guardrail.
//     The old ceilings (43,008 / 36,864) were already exceeded before this
//     round (45,812 / 39,168). The 6.24 text was reviewed for duplicated
//     protocol/tool prose and trimmed, yet the remaining blocks are behavior
//     rules and test-pinned claims (pagination/trailer/fallback, honesty,
//     version, blocked/limits, eval/readiness/stop) and the refs contract had
//     to be documented; they cannot be cut without changing behavior or
//     dropping the checks those tests pin. The ceilings below are therefore set
//     from measured LF bytes plus a small headroom and frozen. They are a
//     guardrail, not a claim that the cost is small: v2/6.24 token cost is
//     still unmeasured (P2-1).
//   - Reference: read on demand, so each ceiling follows the document's role
//     and measured LF size. 09 is the concise decision record (capped at
//     10 KiB); 05 is the append-only validation/audit record (the detailed
//     6.24 audit moved here at the user's direction); 08 is the current source
//     inventory and single baseline; 01/02 are core architecture references.
//
// These are per-entry ceilings, not a uniform raise: 01/02/05/07/08 are set
// from measured LF sizes and their role, 09 is shortened, and 04/06 keep their
// existing guards. A future overrun needs the same explicit review; never
// delete verification history to satisfy a byte budget.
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
		// 44,368 B LF after the 6.24 dedup (gross cut ~1.9 KB incl. refs
		// wording); old 43,008 was already exceeded. Ceiling = measured + 688 B.
		BudgetBytes: 45_056,
		Internal:    true,
	},
	{
		Path:        "internal/skills/assets/collaborate/SKILL.md",
		Load:        Skill,
		Audience:    "executor session",
		// 39,708 B LF after the 6.24 review; old 36,864 was already exceeded.
		// Ceiling = measured + 1,270 B. The growth is pinned behavior + refs.
		BudgetBytes: 40_960,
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
		// 54,897 B LF measured 2026-12-16; core reference read in full, 56 KiB.
		BudgetBytes: 57_344,
	},
	{
		Path:        "docs/02-key-mechanisms.md",
		Load:        Reference,
		Audience:    "implementation reference",
		// 38,340 B LF measured 2026-12-16; mechanism reference, 40 KiB.
		BudgetBytes: 40_960,
	},
	{
		Path:        "docs/04-harness-design.md",
		Load:        Reference,
		Audience:    "harness integration reference",
		// 56,869 B LF; existing guard kept (under budget, not changed this round).
		BudgetBytes: 58_000,
	},
	{
		Path:        "docs/05-tool-contracts.md",
		Load:        Reference,
		Audience:    "read-contract experiment and final-audit record",
		// On-demand reference, never loaded on every turn. 199,630 B LF measured
		// 2026-12-16: the 6.24 final reverse audit (~45 KB) was moved here at the
		// user's direction so the decision record (09) can stay concise and the
		// detailed evidence lives in one research record. Ceiling 200 KiB; the
		// old 108 KB guard was for the pre-6.24 record. Growth beyond this needs
		// the same explicit review, and historical entries are not deleted to
		// make room.
		BudgetBytes: 204_800,
	},
	{
		Path:        "docs/06-reading-context.md",
		Load:        Reference,
		Audience:    "reading-context experiment record",
		// 30,410 B LF; existing guard kept (under budget, not changed this round).
		BudgetBytes: 33_000,
	},
	{
		Path:        "docs/07-console-reliability.md",
		Load:        Reference,
		Audience:    "console reliability verification plan and status",
		// 19,038 B LF after §1/§3 moved to implemented/verified on 2026-12-16;
		// the old 17,000 guard was for the shorter pre-round plan. Ceiling 20 KiB.
		BudgetBytes: 20_480,
	},
	{
		Path:        "docs/08-read-contract.md",
		Load:        Reference,
		Audience:    "read-contract source inventory and current baseline",
		// 78,918 B LF measured 2026-12-16 after the 6.24 refs contract and §7
		// baseline were recorded; 08 is the single source for current numbers.
		// Old 45,000 was for the smaller v2 inventory. Ceiling 80 KiB.
		BudgetBytes: 81_920,
	},
	{
		Path:        "docs/09-development-priorities.md",
		Load:        Reference,
		Audience:    "maintainers: final decisions, trial gate and open boundaries",
		// Decision record only; detailed audit/experiment evidence is in 05 §6.24,
		// 06 and 08. Old 6,144 guarded a short priority list; the 2026-12-16
		// rewrite keeps it concise (10 KiB cap) instead of the 38 KB audit draft.
		BudgetBytes: 10_240,
	},
}
