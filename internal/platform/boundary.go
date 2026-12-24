package platform

const (
	StatusUnsupportedBoundary = "unsupported_boundary"
)

type Boundary struct {
	ID         string `json:"id"`
	Capability string `json:"capability"`
	Status     string `json:"status"`
	Enforced   bool   `json:"enforced"`
	Detail     string `json:"detail"`
}

func IsolationBoundaries(goos string) []Boundary {
	family := "POSIX"
	if IsWindows(goos) {
		family = "Windows"
	}
	return []Boundary{
		{
			ID:         "process",
			Capability: "进程隔离",
			Status:     StatusUnsupportedBoundary,
			Enforced:   false,
			Detail:     "执行者工具与宿主子进程以操作员账户运行，" + family + " 上均不提供进程或文件系统沙箱；不能依靠平台阻止越权命令或 PTY 逃逸。",
		},
		{
			ID:         "network",
			Capability: "网络隔离",
			Status:     StatusUnsupportedBoundary,
			Enforced:   false,
			Detail:     "平台不拦截出网或入网，" + family + " 上均不提供网络强制隔离；授权范围是记录与提示，不是逐请求过滤器。",
		},
		{
			ID:         "filesystem",
			Capability: "文件系统边界",
			Status:     StatusUnsupportedBoundary,
			Enforced:   false,
			Detail:     "证据目录与项目工作区是同账户普通文件，" + family + " 上均不宣称 ACL/挂载级隔离；敏感数据需部署方自行限制账户与网络。",
		},
		{
			ID:         "credentials",
			Capability: "凭据隔离",
			Status:     StatusUnsupportedBoundary,
			Enforced:   false,
			Detail:     "控制台登录令牌具备本机执行权限；" + family + " 上均不提供凭据沙箱，应按主机凭据保护。",
		},
	}
}

func DocumentedLimitations(goos string) []string {
	family := "Linux"
	if IsWindows(goos) {
		family = "Windows"
	}
	return []string{
		family + " 与 Linux 同等支持：两端都可构建、运行并执行同一套本地检查。",
		"进程与网络隔离在 " + family + " 与 Linux 上均未实现，状态为 " + StatusUnsupportedBoundary + "。",
		"授权资产范围不是逐请求的强制过滤器，平台只记录与展示授权边界。",
		"控制台令牌与本机账户同权限，模型工具不受平台提供的文件系统沙箱保护。",
	}
}

type BoundaryReport struct {
	Schema      string     `json:"schema"`
	Platform    Descriptor `json:"platform"`
	Isolation   []Boundary `json:"isolation"`
	Limitations []string   `json:"documented_limitations"`
}

const BoundarySchema = "saker.platform-boundary.v1"

func Report(goos, goarch string) BoundaryReport {
	return BoundaryReport{
		Schema:      BoundarySchema,
		Platform:    Describe(goos, goarch),
		Isolation:   IsolationBoundaries(goos),
		Limitations: DocumentedLimitations(goos),
	}
}
