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
		BudgetBytes: 23_552,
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
		BudgetBytes: 9_216,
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
		BudgetBytes: 69_632,
	},
	{
		Path:        "docs/02-key-mechanisms.md",
		Load:        Reference,
		Audience:    "implementation reference",
		BudgetBytes: 49_152,
	},
	{
		Path:        "docs/07-project-recovery.md",
		Load:        Reference,
		Audience:    "operator: project settings, receipts and recovery",
		BudgetBytes: 6_144,
	},
	{
		Path:        "docs/README.md",
		Load:        Reference,
		Audience:    "operators and maintainers: documentation index",
		BudgetBytes: 4_096,
	},
}
