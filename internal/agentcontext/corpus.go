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
// Budget policy (re-reviewed 2026-12-16 after the final audit; see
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
//     and measured LF size. 09 is the state model guide (re-capped at
//     13 KiB on 2026-12-17 with explicit user approval); 05 is the append-only validation/audit record (the detailed
//     6.24 audit moved here at the user's direction); 08 is the current source
//     inventory and single baseline; 01/02 are core architecture references.
//
// These are per-entry ceilings, not a uniform raise: 01/02/05/07/08/09 are set
// from measured LF sizes and their role. 04/06 keep their existing guards.
// 2026-12-17: the user explicitly allowed appropriate increases. The commander
// Skill and docs/05 were at 4 B / 1 B headroom after the 6.25 API-read work;
// docs/09 (12,605 B) was already over its old 10 KiB guard. Current budgets
// below are the reviewed values; a future overrun still needs explicit review,
// and never delete verification history to satisfy a byte budget.
var Corpus = []Text{
	{
		Path:        "AGENTS.md",
		Load:        Always,
		Audience:    "coding agent working in this repository",
		BudgetBytes: 8_500,
	},
	{
		Path:     "internal/skills/assets/commander/SKILL.md",
		Load:     Skill,
		Audience: "commander session",
		// 45,052 B LF on 2026-12-17 after the 6.25 API-base/read wording.
		// The old 45,056 guard was 4 B away; user allowed 45 KiB (1,028 B
		// headroom). This is a reviewed guardrail, not an optimized cost claim.
		BudgetBytes: 46_080,
		Internal:    true,
	},
	{
		Path:     "internal/skills/assets/collaborate/SKILL.md",
		Load:     Skill,
		Audience: "executor session",
		// 39,708 B LF after the 6.24 review; old 36,864 was already exceeded.
		// Ceiling = measured + 1,252 B. The growth is pinned behavior + refs.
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
		Path:     "docs/01-architecture.md",
		Load:     Reference,
		Audience: "operator, commander and executor reference",
		// Core reference read in full, 56 KiB.
		BudgetBytes: 57_344,
	},
	{
		Path:     "docs/02-key-mechanisms.md",
		Load:     Reference,
		Audience: "implementation reference",
		// 40,273 B LF measured 2026-12-17; mechanism reference. User allowed
		// 41 KiB on 2026-12-17 to keep the current playbook/API wording.
		BudgetBytes: 41_984,
	},
	{
		Path:     "docs/04-harness-design.md",
		Load:     Reference,
		Audience: "harness integration reference",
		// 56,869 B LF; existing guard kept (under budget, not changed this round).
		BudgetBytes: 58_000,
	},
	{
		Path:     "docs/05-tool-contracts.md",
		Load:     Reference,
		Audience: "read-contract experiment and final-audit record",
		// On-demand reference, never loaded on every turn. 204,799 B LF on
		// 2026-12-17 after the 6.25 read-contract record; the earlier 200 KiB
		// ceiling left 1 B. User allowed 204 KiB (4,097 B headroom). The 6.24
		// audit was moved here so the decision record (09) stays concise.
		// Growth beyond this still needs explicit review; do not delete
		// verification history to make room.
		BudgetBytes: 208_896,
	},
	{
		Path:     "docs/06-reading-context.md",
		Load:     Reference,
		Audience: "reading-context experiment record",
		// 30,410 B LF; existing guard kept (under budget, not changed this round).
		BudgetBytes: 33_000,
	},
	{
		Path:     "docs/07-project-recovery.md",
		Load:     Reference,
		Audience: "operator: project settings, receipts and recovery",
		// A short operator guide replaces the implementation plan.
		BudgetBytes: 6_144,
	},
	{
		Path:     "docs/08-read-contract.md",
		Load:     Reference,
		Audience: "read-contract source inventory and current baseline",
		// 80,948 B LF before the 2026-12-17 budget note; 08 is the single
		// source for current numbers. User allowed 82 KiB to absorb the
		// current baseline/budget notes without forcing deletions.
		BudgetBytes: 83_968,
	},
	{
		Path:     "docs/09-state-models.md",
		Load:     Reference,
		Audience: "maintainers: state diagrams, invariants and verification bounds",
		// 12,605 B LF on 2026-12-17; it had exceeded the old 10 KiB limit.
		// The user allowed a reviewed 13 KiB ceiling; executable models live
		// in verification/.
		BudgetBytes: 13_312,
	},
}
