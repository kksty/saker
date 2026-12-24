package collab

type Role string

const (
	RoleCommander Role = "commander"
	RoleOperator  Role = "operator"
	RoleExecutor  Role = "executor"
	RoleUnknown   Role = "unknown"
)

func RoleOf(participant string) Role {
	switch participant {
	case CommanderID:
		return RoleCommander
	case OperatorID:
		return RoleOperator
	}
	if _, ok := IntentIDFromParticipant(participant); ok {
		return RoleExecutor
	}
	return RoleUnknown
}
