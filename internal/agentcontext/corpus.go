package agentcontext

type LoadClass string

const (
	Always    LoadClass = "always"
	Skill     LoadClass = "skill"
	Reference LoadClass = "reference"
)

type Text struct {
	Path        string
	Load        LoadClass
	Audience    string
	BudgetBytes int
	Internal    bool
}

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
		BudgetBytes: 8_192,
		Internal:    true,
	},
	{
		Path:        "internal/skills/assets/commander/reference.md",
		Load:        Reference,
		Audience:    "commander session on-demand API reference",
		BudgetBytes: 16_384,
		Internal:    true,
	},
	{
		Path:        "internal/skills/assets/collaborate/SKILL.md",
		Load:        Skill,
		Audience:    "executor session",
		BudgetBytes: 16_384,
	},
	{
		Path:        "internal/skills/assets/collaborate/references/facts.md",
		Load:        Reference,
		Audience:    "executor session on-demand facts and evidence manual",
		BudgetBytes: 22_528,
	},
	{
		Path:        "internal/skills/assets/collaborate/references/operations.md",
		Load:        Reference,
		Audience:    "executor session on-demand field operations manual",
		BudgetBytes: 16_384,
	},
	{
		Path:        "internal/skills/assets/collaborate/references/communication.md",
		Load:        Reference,
		Audience:    "executor session on-demand communication manual",
		BudgetBytes: 8_192,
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
		BudgetBytes: 65_536,
	},
	{
		Path:        "docs/02-key-mechanisms.md",
		Load:        Reference,
		Audience:    "implementation reference",
		BudgetBytes: 45_056,
	},
	{
		Path:        "docs/04-harness-design.md",
		Load:        Reference,
		Audience:    "harness integration reference",
		BudgetBytes: 60_000,
	},
	{
		Path:        "docs/05-tool-contracts.md",
		Load:        Reference,
		Audience:    "read-contract experiment and final-audit record",
		BudgetBytes: 212_992,
	},
	{
		Path:        "docs/06-reading-context.md",
		Load:        Reference,
		Audience:    "reading-context experiment record",
		BudgetBytes: 33_000,
	},
	{
		Path:        "docs/07-project-recovery.md",
		Load:        Reference,
		Audience:    "operator: project settings, receipts and recovery",
		BudgetBytes: 6_144,
	},
	{
		Path:        "docs/08-read-contract.md",
		Load:        Reference,
		Audience:    "read-contract source inventory and current baseline",
		BudgetBytes: 83_968,
	},
	{
		Path:        "docs/09-state-models.md",
		Load:        Reference,
		Audience:    "maintainers: state diagrams, invariants and verification bounds",
		BudgetBytes: 26_624,
	},
	{
		Path:        "docs/10-module-map.md",
		Load:        Reference,
		Audience:    "maintainers and operators: module map, bug triage routes and anti-regression rules",
		BudgetBytes: 32_768,
	},
	{
		Path:        "docs/11-collaboration-evidence-delivery.md",
		Load:        Reference,
		Audience:    "operators, participants and maintainers: material uses, zero-finding reports, history, explicit premises and the reading trial",
		BudgetBytes: 16_384,
	},
}
